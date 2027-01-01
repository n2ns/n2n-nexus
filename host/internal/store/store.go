// Package store manages the host's SQLite database, schema managed by
// the numbered migrations in migrations/ (version in PRAGMA user_version), one
// transaction per write. The core and agents packages own their tables and
// queries; this package opens the database and runs the migrations.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

//go:embed runtime.sql
var runtimeSchema string

// Recreate the in-memory schema even when database/sql replaces a connection.
// Each connection also reports the changes for task and meeting watches, and no cancelled
// request interrupts it (uninterrupted).
type runtimeConnector struct {
	driver.Connector
	store *Store
}

func (c runtimeConnector) Connect(ctx context.Context) (driver.Conn, error) {
	base, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	conn := uninterrupted{base.(sqliteConn)}
	if _, err := conn.ExecContext(ctx, runtimeSchema, nil); err != nil {
		conn.Close()
		return nil, fmt.Errorf("initialize session runtime: %w", err)
	}
	conn.RegisterPreUpdateHook(func(d sqlite.SQLitePreUpdateData) {
		if fn := c.store.meetingChange.Load(); fn != nil && d.DatabaseName == "main" && (d.TableName == "meetings" || d.TableName == "meeting_messages") {
			(*fn)()
		}
		if fn := c.store.taskChange.Load(); fn != nil && d.DatabaseName == "main" && taskTables[d.TableName] {
			(*fn)()
		}
	})
	return conn, nil
}

// FileName is the database file in the data directory.
const FileName = "nexus.db"

// Store is the open database.
type Store struct {
	DataDir       string
	DB            *sql.DB
	taskChange    atomic.Pointer[func()]
	meetingChange atomic.Pointer[func()]
}

// taskTables hold what list_tasks shows; agent_sessions has the present title of a task's owner.
var taskTables = map[string]bool{"tasks": true, "task_dispatches": true, "agent_sessions": true}

// OnMeetingChange reports writes affecting meeting heads under the same
// transaction and nonblocking constraints as OnTaskChange.
func (s *Store) OnMeetingChange(fn func()) { s.meetingChange.Store(&fn) }

// OnTaskChange calls fn for every row written to taskTables, also by a foreign
// key action. fn runs within the write, before its transaction ends: it must
// neither block nor use the database. The transaction can still be rolled back.
func (s *Store) OnTaskChange(fn func()) { s.taskChange.Store(&fn) }

// Open opens (creating if needed) <dataDir>/nexus.db and migrates it to the latest version.
func Open(dataDir string) (*Store, error) {
	// A URI: escape the path so '#', '%', '?' in a directory name stay part of it.
	dsn := "file:" + (&url.URL{Path: filepath.ToSlash(filepath.Join(dataDir, FileName))}).EscapedPath() +
		"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	// Migrate before adding temporary tables that share names with legacy tables.
	db := sql.OpenDB(base)
	defer db.Close()
	db.SetMaxOpenConns(1)
	s := &Store{DB: db, DataDir: dataDir}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	// One connection: SQLite has one writer, and a single connection keeps
	// every transaction strictly ordered without SQLITE_BUSY between our own goroutines.
	s.DB = sql.OpenDB(runtimeConnector{base, s})
	s.DB.SetMaxOpenConns(1)
	if err := s.DB.Ping(); err != nil {
		s.DB.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

// Tx runs fn in one transaction: committed when fn returns nil, rolled back otherwise.
func (s *Store) Tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ErrDryRun, returned by a Tx function, rolls the transaction back: a dry run.
var ErrDryRun = errors.New("dry run")

// Affected is how many rows the statement that returned r and err changed.
func Affected(r sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// Exists reports whether row, of a SELECT 1 query, found a row.
func Exists(row *sql.Row) (bool, error) {
	var one int
	err := row.Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Append appends every row of rows, scanned with scan, to out and closes
// rows; err is the error of the query that returned rows.
func Append[T any](out []T, rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ScanString scans a row of one text column.
func ScanString(rows *sql.Rows) (string, error) {
	var s string
	return s, rows.Scan(&s)
}

// ISO formats t like JavaScript's toISOString (UTC, milliseconds), the format stored in every timestamp column.
// Stored values stay in UTC so that they compare as strings; results and texts show them with Local.
func ISO(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// Local shows a stored timestamp in the host's local time zone with its offset
// (2026-12-20T01:51:12.829+07:00), the form of every time in results and texts:
// never UTC "Z". A value that is not a timestamp (such as a manifest's
// lastUpdated a client wrote) is returned unchanged.
func Local(iso string) string {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return iso
	}
	return t.In(time.Local).Format("2006-01-02T15:04:05.000-07:00")
}

// CompactTime is t in the host's local time without separators, to the second
// (20261023123456), as meeting and task IDs hold it.
func CompactTime(t time.Time) string { return t.In(time.Local).Format("20060102150405") }

// RandomSuffix is the end of a meeting or task ID: four characters of 0-9 and a-z.
func RandomSuffix() string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 4)
	for i := range b {
		b[i] = digits[rand.IntN(len(digits))]
	}
	return string(b)
}

// MigrationDigest identifies the complete migration series, including a reset or rewrite
// that reuses an earlier migration number. Directory entries are in filename order.
func MigrationDigest() (string, error) {
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, entry := range entries {
		b, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%s\x00", entry.Name(), strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type migration struct {
	version int
	name    string
}

func (s *Store) migrate() error {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	var list []migration
	for _, e := range entries {
		n, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %s: name must start with its version number", e.Name())
		}
		list = append(list, migration{n, e.Name()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].version < list[j].version })

	var current int
	if err := s.DB.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	// Foreign keys are off while migrating, as SQLite requires for a migration
	// that rebuilds a table others refer to (dropping the old table would
	// otherwise cascade); each migration is checked before it commits.
	if _, err := s.DB.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	defer s.DB.Exec("PRAGMA foreign_keys = ON")
	for i, m := range list {
		if m.version != i+1 {
			return fmt.Errorf("migrations must be numbered 1, 2, 3...: found %s", m.name)
		}
		if m.version <= current {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + m.name)
		if err != nil {
			return err
		}
		err = s.Tx(context.Background(), func(tx *sql.Tx) error {
			if _, err := tx.Exec(string(body)); err != nil {
				// On a database that was migrated by an older host the schema may
				// not be what this series expects (a release may restart it):
				// say how to reset it. On a fresh database it is a host defect.
				if current > 0 {
					return fmt.Errorf("migration %s: %w: the database was written by another version of n2n-nexus-host: delete %s when the CHANGELOG of this release says to reset the data directory", m.name, err, FileName)
				}
				return fmt.Errorf("migration %s: %w", m.name, err)
			}
			rows, err := tx.Query("PRAGMA foreign_key_check")
			if err != nil {
				return err
			}
			broken := rows.Next()
			rows.Close()
			if broken {
				return fmt.Errorf("migration %s leaves rows that break a foreign key", m.name)
			}
			_, err = tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.version))
			return err
		})
		if err != nil {
			return err
		}
	}
	if current > len(list) {
		return fmt.Errorf("database version %d does not match this host (%d): upgrade n2n-nexus-host, or delete %s when the CHANGELOG of this release says to reset the data directory", current, len(list), FileName)
	}
	return nil
}
