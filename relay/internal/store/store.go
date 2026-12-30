// Package store is the only storage of the relay: one SQLite file with the devices,
// the calls and answers it keeps, and the login of the admin page. The commands
// open it while the relay runs, so every change is one transaction.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

const schemaVersion = 2

// Store is the open database.
type Store struct{ db *sql.DB }

// Open opens the database, or creates it readable for this user only.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// SQLite gives its other files the mode of this one.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	file.Close()
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// synchronous(FULL): a device forgets what the relay has said it keeps.
	dsn := "file:" + (&url.URL{Path: filepath.ToSlash(absolute)}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	err = s.tx(func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version > schemaVersion {
			return fmt.Errorf("the database has version %d, this program knows only %d", version, schemaVersion)
		}
		if version == 1 {
			// Old registrations were for a desktop proxy. Only the admin login survives.
			if _, err := tx.Exec("DROP TABLE calls; DROP TABLE answers; DROP TABLE devices;"); err != nil {
				return err
			}
		}
		_, err := tx.Exec(schema)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Check fails if the database cannot be read.
func (s *Store) Check() error {
	var count int
	return s.db.QueryRow("SELECT count(*) FROM devices").Scan(&count)
}

func (s *Store) tx(do func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := do(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// The kinds of devices.
const (
	Host  = "host"
	Phone = "phone"
)

// LongestName is how many letters the name of a device may have.
const LongestName = 40

var (
	// ErrName refuses a name that is empty, too long or not printable.
	ErrName = fmt.Errorf("the name must have 1 to %d letters", LongestName)
	// ErrTaken refuses the name of another device.
	ErrTaken = errors.New("another device has this name")
	// ErrNoDevice says that the device is not registered, or not any more.
	ErrNoDevice = errors.New("there is no such device, or it is revoked")
)

// Device is a registered device. The times are Unix seconds.
type Device struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	CreatedAt  int64  `json:"created_at"`
	RevokedAt  *int64 `json:"revoked_at"`
	LastSeenAt *int64 `json:"last_seen_at"`
}

const deviceColumns = "id, name, kind, created_at, revoked_at, last_seen_at"

func (d *Device) fields() []any {
	return []any{&d.ID, &d.Name, &d.Kind, &d.CreatedAt, &d.RevokedAt, &d.LastSeenAt}
}

func goodName(name string) bool {
	return name != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= LongestName && !strings.ContainsFunc(name, unicode.IsControl)
}

// isTaken says whether a device that is not revoked has the name. SQLite knows upper
// and lower case only for ASCII.
func isTaken(tx *sql.Tx, name string) (bool, error) {
	names, err := column[string](tx, "SELECT name FROM devices WHERE revoked_at IS NULL")
	return slices.ContainsFunc(names, func(other string) bool { return strings.EqualFold(other, name) }), err
}

// AddDevice registers a device and returns its token, which nobody can get a second
// time: the database has only its digest.
func (s *Store) AddDevice(name, kind string) (Device, string, error) {
	name = strings.TrimSpace(name)
	if !goodName(name) {
		return Device{}, "", ErrName
	}
	token := newToken()
	device := Device{Name: name, Kind: kind, CreatedAt: time.Now().Unix()}
	err := s.tx(func(tx *sql.Tx) error {
		if taken, err := isTaken(tx, name); err != nil {
			return err
		} else if taken {
			return ErrTaken
		}
		return tx.QueryRow("INSERT INTO devices (name, kind, token_hash, created_at) VALUES (?, ?, ?, ?) RETURNING id",
			name, kind, digest(token), device.CreatedAt).Scan(&device.ID)
	})
	return device, token, err
}

// Devices are all devices, the revoked ones too, by their numbers.
func (s *Store) Devices() ([]Device, error) {
	rows, err := s.db.Query("SELECT " + deviceColumns + " FROM devices ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(d.fields()...); err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

// Active are the numbers of the devices that are not revoked.
func (s *Store) Active() (map[int64]bool, error) {
	ids, err := column[int64](s.db, "SELECT id FROM devices WHERE revoked_at IS NULL")
	active := map[int64]bool{}
	for _, id := range ids {
		active[id] = true
	}
	return active, err
}

// DeviceOf is the device with this token, which may be revoked, or ErrNoDevice.
func (s *Store) DeviceOf(token string) (Device, error) {
	var d Device
	err := s.db.QueryRow("SELECT "+deviceColumns+" FROM devices WHERE token_hash = ?", digest(token)).Scan(d.fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNoDevice
	}
	return d, err
}

// Seen notes that the device is connected now.
func (s *Store) Seen(device int64) error {
	_, err := s.db.Exec("UPDATE devices SET last_seen_at = ? WHERE id = ?", time.Now().Unix(), device)
	return err
}

// Revoke ends a device for good, with everything kept for it.
func (s *Store) Revoke(device int64) error {
	return s.tx(func(tx *sql.Tx) error { return revoke(tx, device, time.Now().Unix()) })
}

func revoke(tx *sql.Tx, device, at int64) error {
	n, err := affected(tx.Exec("UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", at, device))
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNoDevice
	}
	if _, err := tx.Exec("DELETE FROM hosts WHERE device = ?", device); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM calls WHERE device = ?", device); err != nil {
		return err
	}
	_, err = tx.Exec("DELETE FROM answers WHERE device = ?", device)
	return err
}

func column[T any](db interface {
	Query(query string, args ...any) (*sql.Rows, error)
}, query string) ([]T, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var value T
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func affected(result sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// newToken has 256 random bits, so its digest needs no salt and no slow function.
func newToken() string {
	bytes := make([]byte, 32)
	_, _ = rand.Read(bytes) // never fails
	return hex.EncodeToString(bytes)
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
