package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// A client that goes away in the middle of a statement must not cost the
// host's only connection: its temporary tables hold who is online.
func TestCancelledStatementKeepsTheRuntimeTables(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const slow = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000) SELECT count(*) FROM n`
	var n int
	for name, run := range map[string]func(ctx context.Context){
		"query": func(ctx context.Context) { _ = s.DB.QueryRowContext(ctx, slow).Scan(&n) },
		"exec":  func(ctx context.Context) { _, _ = s.DB.ExecContext(ctx, `CREATE TEMP TABLE copy AS `+slow) },
		"prepared": func(ctx context.Context) {
			stmt, err := s.DB.PrepareContext(ctx, slow)
			if err != nil {
				return
			}
			defer stmt.Close()
			_ = stmt.QueryRowContext(ctx).Scan(&n)
		},
		"transaction": func(ctx context.Context) {
			_ = s.Tx(ctx, func(tx *sql.Tx) error { return tx.QueryRowContext(ctx, slow).Scan(&n) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := s.DB.Exec(`INSERT OR REPLACE INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('m', 1, 'pi:a', '')`); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(5*time.Millisecond, cancel)
			run(ctx)
			if ctx.Err() == nil {
				t.Fatal("the statement ended before the request was cancelled")
			}
			if err := s.DB.QueryRow(`SELECT count(*) FROM pi_client_pids`).Scan(&n); err != nil || n != 1 {
				t.Fatalf("%d runtime rows left, %v", n, err)
			}
		})
	}
}

// An aborted request still takes its transaction back.
func TestCancelledTransactionRollsBack(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('m', 1, 'pi:a', '')`); err != nil {
			t.Fatal(err)
		}
		cancel()
		return nil
	})
	if err == nil {
		t.Fatal("a cancelled transaction was committed")
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM pi_client_pids`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows left, %v", n, err)
	}
}
