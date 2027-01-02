package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func historicalDatabase(t *testing.T, version int, rows ...string) string {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for v := 1; v <= version; v++ {
		files, err := fs.Glob(migrations, fmt.Sprintf("migrations/%04d_*.sql", v))
		if err != nil || len(files) != 1 {
			t.Fatalf("migration %d: files %v, error %v", v, files, err)
		}
		body, err := migrations.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", files[0], err)
		}
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		t.Fatal(err)
	}
	for _, q := range rows {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

func assertLatestVersion(t *testing.T, s *Store) {
	t.Helper()
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	latest, got := len(files), 0
	if err := s.DB.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != latest {
		t.Fatalf("user_version %d, want %d: %v", got, latest, err)
	}
}

// 0004 rebuilds meetings without losing a row of it or of the tables that
// refer to it, and fills the snapshots from the sessions as they are.
func TestMigrationRetentionKeepsMeetingsAndBackfills(t *testing.T) {
	dir := historicalDatabase(t, 3,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, title, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'idle', 't', 't', 'Work', 'box', 'wsl', 0, '', 'Ubuntu')`,
		`INSERT INTO meetings (id, topic, status, active_order, initiator, participants, created_at, closed_at, end_reason)
			VALUES ('m1', 'Topic', 'closed', 1, 'claude:1', '[]', 't', 't', 'consensus')`,
		`INSERT INTO meeting_messages (meeting_id, seq, sender, text, timestamp) VALUES ('m1', 1, 'claude:1', 'hi', 't'), ('m1', 2, 'mcp-x', 'yo', 't')`,
		`INSERT INTO meeting_members (meeting_id, member_id, identity_kind, mode, approver, joined_at) VALUES ('m1', 'claude:1', 'session', 'active', 'required', 't')`,
		`INSERT INTO meeting_approvers (meeting_id, member_id) VALUES ('m1', 'claude:1')`,
		`INSERT INTO meeting_stances (meeting_id, message_id, member_id, identity_kind, stance, at) VALUES ('m1', 1, 'claude:1', 'session', 'endorse', 't')`,
		`INSERT INTO decisions (meeting_id, content, timestamp) VALUES ('m1', 'd', 't')`,
		`INSERT INTO tasks (id, status, source_meeting_id, created_at, updated_at) VALUES ('t1', 'pending', 'm1', 't', 't')`,
		`INSERT INTO global_messages (sender, text, timestamp) VALUES ('claude:1', 'g', 't')`,
	)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	count := func(q string) int {
		t.Helper()
		var n int
		if err := s.DB.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM meetings WHERE id = 'm1' AND end_reason = 'consensus' AND reopened_at IS NULL`: 1,
		`SELECT COUNT(*) FROM meeting_messages WHERE meeting_id = 'm1'`:                                      2,
		`SELECT COUNT(*) FROM meeting_approvers`:                                                             1,
		`SELECT COUNT(*) FROM meeting_stances`:                                                               1,
		`SELECT COUNT(*) FROM decisions`:                                                                     1,
		`SELECT COUNT(*) FROM tasks WHERE source_meeting_id = 'm1' AND project = '' AND creator_id = ''`:     1,
		`SELECT COUNT(*) FROM meeting_messages WHERE sender_name = 'claude@p#1' AND sender_machine = 'box · WSL Ubuntu' AND snapshot_backfilled = 1`:     1,
		`SELECT COUNT(*) FROM meeting_messages WHERE sender = 'mcp-x' AND sender_name IS NULL AND snapshot_backfilled = 0`:                               1,
		`SELECT COUNT(*) FROM meeting_members WHERE name = 'claude@p#1' AND title = 'Work' AND machine = 'box · WSL Ubuntu' AND snapshot_backfilled = 1`: 1,
		`SELECT COUNT(*) FROM global_messages WHERE sender_name = 'claude@p#1' AND snapshot_backfilled = 1`:                                              1,
	} {
		if got := count(q); got != want {
			t.Errorf("%s: %d, want %d", q, got, want)
		}
	}
	// Foreign keys are on again: deleting the meeting still cascades.
	if _, err := s.DB.Exec(`DELETE FROM meetings WHERE id = 'm1'`); err != nil {
		t.Fatal(err)
	}
	if got := count(`SELECT COUNT(*) FROM meeting_messages`) + count(`SELECT COUNT(*) FROM tasks WHERE source_meeting_id IS NOT NULL`); got != 0 {
		t.Fatalf("%d rows left", got)
	}
}

// A database of an older host whose migration series was restarted (its
// user_version is within range but its schema is not the one the migrations
// expect) fails inside a migration: the error says how to reset it.
func TestMigrationFailureOnMigratedDatabaseSaysToReset(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName)))
	if err != nil {
		t.Fatal(err)
	}
	// The 0.9.0 schema, as far as 0003 and 0004 touch it: agent_sessions without
	// label, meetings without current_proposal_id, at user_version 2.
	for _, q := range []string{
		`CREATE TABLE agent_sessions (
			id TEXT PRIMARY KEY,
			client TEXT NOT NULL CHECK(client IN ('claude', 'codex')),
			name TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL,
			status TEXT NOT NULL CHECK(status IN ('working', 'idle', 'listening', 'offline')),
			listening INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			last_active_at TEXT NOT NULL
		)`,
		`CREATE TABLE meetings (
			id TEXT PRIMARY KEY,
			topic TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('active', 'closed', 'archived')),
			is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
			active_order INTEGER NOT NULL,
			initiator TEXT NOT NULL,
			participants TEXT NOT NULL,
			created_at TEXT NOT NULL,
			closed_at TEXT,
			summary TEXT,
			CHECK (is_default = 0 OR status = 'active')
		)`,
		`PRAGMA user_version = 2`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	_, err = Open(dir)
	if err == nil {
		t.Fatal("opened")
	}
	for _, want := range []string{"migration 0004_retention.sql", "no such column: current_proposal_id", "delete " + FileName, "reset the data directory"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

// 0008 drops agent_messages.wake and keeps every direct message: in the
// inbox each one may wake its recipient, whatever wake it was sent with, and a
// broadcast delivery keeps its own wake.
func TestMigrationMessageWake(t *testing.T) {
	dir := historicalDatabase(t, 7,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, title, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'idle', 't', 't', '', 'box', 'wsl', 0, '', 'Ubuntu'),
			       ('codex:2', 'codex', 'codex@p#2', '/p', 'idle', 't', 't', '', 'box', 'wsl', 0, '', 'Ubuntu')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply, wake)
			VALUES ('a', 'claude:1', 'codex:2', 'quiet', 'unread', 't', 't', 0, 0), ('b', 'codex:2', 'claude:1', 'loud', 'read', 't', 't', 1, 1)`,
		`INSERT INTO broadcasts (id, from_id, text, expects_reply, created_at, expires_at) VALUES ('c', 'claude:1', 'all', 0, 't', 't')`,
		`INSERT INTO broadcast_deliveries (broadcast_id, to_id, status, wake) VALUES ('c', 'codex:2', 'unread', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, reply_to_broadcast, status, created_at, expires_at, expects_reply, wake)
			VALUES ('d', 'codex:2', 'claude:1', 'answer', 'c', 'unread', 't', 't', 0, 0)`,
	)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.DB.Query(`SELECT kind, id, to_id, text, reply_to, reply_kind, status, expects_reply, wake FROM agent_inbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var kind, id, to, text, status string
		var replyTo, replyKind sql.NullString
		var expects, wake int
		if err := rows.Scan(&kind, &id, &to, &text, &replyTo, &replyKind, &status, &expects, &wake); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join([]string{kind, id, to, text, replyTo.String, replyKind.String, status, string(rune('0' + expects)), string(rune('0' + wake))}, "|"))
	}
	want := []string{
		"direct|a|codex:2|quiet|||unread|0|1",
		"direct|b|claude:1|loud|||read|1|1",
		"broadcast|c|codex:2|all|||unread|0|0",
		"direct|d|claude:1|answer|c|broadcast|unread|0|1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("inbox:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The column is gone: a new message is written without it.
	if _, err := s.DB.Exec(`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('e', 'claude:1', 'codex:2', 'x', 'unread', 't', 't', 1)`); err != nil {
		t.Fatal(err)
	}
}

// 0009 rebuilds agent_sessions for the pi client without losing a session or
// the messages that refer to it, and pi sessions can then be stored.
func TestMigrationPiClientKeepsSessions(t *testing.T) {
	dir := historicalDatabase(t, 8,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, title, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'idle', 't', 't', 'Work', 'box', 'wsl', 60, 'lab', 'Ubuntu'),
			       ('codex:2', 'codex', 'codex@p#2', '/p', 'offline', 't', 't', '', 'box', 'linux', 0, '', '')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m1', 'claude:1', 'codex:2', 'hi', 'unread', 't', 't', 1)`,
	)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM session_states WHERE (id = 'claude:1' AND title = 'Work' AND utc_offset = 60 AND label = 'lab' AND environment = 'Ubuntu') OR (id = 'codex:2' AND status = 'offline')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("sessions kept: %d %v", n, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
		VALUES ('pi:3', 'pi', 'pi@p#3', '/p', 't', 't', 'box', 'linux', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('box', 42, 'pi:3', 't')`); err != nil {
		t.Fatal(err)
	}
	// Foreign keys hold against the rebuilt table: a message to an unknown session is refused.
	if _, err := s.DB.Exec(`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m2', 'claude:1', 'nobody', 'x', 'unread', 't', 't', 0)`); err == nil {
		t.Fatal("a message to an unknown session was stored")
	}
}

func TestMigrationSessionExpiryKeepsActivityAndReferences(t *testing.T) {
	dir := historicalDatabase(t, 9,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES ('codex:a', 'codex', 'a', '/p', 'idle', 'created', 'active-a', 'box', 'linux', 0),
			       ('pi:b', 'pi', 'b', '/p', 'offline', 'created', 'active-b', 'box', 'linux', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply)
			VALUES ('m', 'codex:a', 'pi:b', 'retained', 'unread', 'created', 'expires', 1)`,
		`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('box', 42, 'pi:b', 'active-b')`,
	)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	for q, want := range map[string]int{
		`PRAGMA foreign_keys`:                           1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`: 0,
		`SELECT COUNT(*) FROM session_states WHERE stale_from = '' AND ((id = 'codex:a' AND status = 'offline' AND last_active_at = 'active-a') OR (id = 'pi:b' AND status = 'offline' AND last_active_at = 'active-b'))`: 2,
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm' AND from_id = 'codex:a' AND to_id = 'pi:b' AND text = 'retained'`:                                                                                             1,
		`SELECT COUNT(*) FROM pi_client_pids WHERE session_id = 'pi:b' AND client_pid = 42`:                                                                                                                               0,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
		}
	}
}

// 0011 rebuilds agent_sessions for the Antigravity client without losing a
// session column or a row that refers to a session, and Antigravity sessions
// can then be stored.
func TestMigrationAntigravityClientKeepsSessions(t *testing.T) {
	dir := historicalDatabase(t, 10,
		`INSERT INTO agent_sessions (id, client, name, note, cwd, status, listening, created_at, last_active_at, title, title_source, hostname, platform, utc_offset, label, environment, stale_from)
			VALUES ('claude:1', 'claude', 'claude@p#1', 'note-1', '/p', 'listening', 1, 'created-1', 'active-1', 'Work', 'self', 'box', 'wsl', 60, 'lab', 'Ubuntu', ''),
			       ('codex:2', 'codex', 'codex@p#2', '', '/q', 'offline', 0, 'created-2', 'active-2', 'T', 'client', 'box', 'linux', 0, '', '', 'idle'),
			       ('pi:3', 'pi', 'pi@p#3', '', '/r', 'idle', 0, 'created-3', 'active-3', '', '', 'mac', 'darwin', -300, '', '', '')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m1', 'claude:1', 'codex:2', 'hi', 'unread', 't', 't', 1)`,
		`INSERT INTO broadcasts (id, from_id, text, created_at, expires_at, expects_reply) VALUES ('b1', 'pi:3', 'all', 't', 't', 0)`,
		`INSERT INTO broadcast_deliveries (broadcast_id, to_id, status, wake) VALUES ('b1', 'claude:1', 'unread', 0)`,
		`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('mac', 42, 'pi:3', 't')`,
	)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	assertLatestVersion(t, s)
	for q, want := range map[string]int{
		`PRAGMA foreign_keys`:                           1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`: 0,
		`SELECT COUNT(*) FROM session_states WHERE id = 'claude:1' AND client = 'claude' AND name = 'claude@p#1' AND note = 'note-1' AND cwd = '/p' AND status = 'offline' AND created_at = 'created-1' AND last_active_at = 'active-1' AND title = 'Work' AND title_source = 'self' AND hostname = 'box' AND platform = 'wsl' AND utc_offset = 60 AND label = 'lab' AND environment = 'Ubuntu' AND stale_from = ''`: 1,
		`SELECT COUNT(*) FROM session_states WHERE id = 'codex:2' AND status = 'offline' AND title_source = 'client' AND stale_from = ''`: 1,
		`SELECT COUNT(*) FROM agent_sessions WHERE id = 'pi:3' AND platform = 'darwin' AND utc_offset = -300`:                             1,
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm1' AND from_id = 'claude:1' AND to_id = 'codex:2'`:                              1,
		`SELECT COUNT(*) FROM broadcast_deliveries WHERE broadcast_id = 'b1' AND to_id = 'claude:1'`:                                      1,
		`SELECT COUNT(*) FROM pi_client_pids WHERE session_id = 'pi:3' AND client_pid = 42`:                                               0,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_agent_sessions_name'`:                                    1,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
		VALUES ('antigravity:4', 'antigravity', 'antigravity@p#4', '/p', 't', 't', 'box', 'linux', 0)`); err != nil {
		t.Fatal(err)
	}
	// Foreign keys hold against the rebuilt table.
	if _, err := s.DB.Exec(`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m2', 'antigravity:4', 'nobody', 'x', 'unread', 't', 't', 0)`); err == nil {
		t.Fatal("a message to an unknown session was stored")
	}
	s.Close()

	// Reopening does not apply the migration again.
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM agent_sessions`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("sessions after reopening: %d %v", n, err)
	}
}

// A fresh database runs every migration and accepts every client.
func TestMigrationFreshDatabaseAcceptsAntigravity(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, client := range []string{"claude", "codex", "pi", "antigravity"} {
		if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
			VALUES (?, ?, ?, '/p', 't', 't', 'box', 'linux', 0)`, client+":1", client, client+"@p#1"); err != nil {
			t.Fatalf("%s: %v", client, err)
		}
	}
	assertLatestVersion(t, s)
}

func TestMigrationToolUseAgentDiscardsLegacyBindings(t *testing.T) {
	dir := historicalDatabase(t, 11,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'working', 't', 't', 'box', 'linux', 0)`,
		`INSERT INTO tool_use_bindings (tool_use_id, session_id, created_at) VALUES ('toolu_1', 'claude:1', 't')`,
	)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tool_use_bindings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("bindings after migration: %d %v", n, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO tool_use_bindings (tool_use_id, session_id, agent_id, created_at) VALUES ('toolu_2', 'claude:1', 'agent-1', 't')`); err != nil {
		t.Fatal(err)
	}
	assertLatestVersion(t, s)
}

func TestMigrationTaskNoticesKeepMessagesWaking(t *testing.T) {
	dir := historicalDatabase(t, 13,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES ('codex:a', 'codex', 'a', '/p', 'idle', 'created', 'active', 'box', 'linux', 0),
			       ('codex:b', 'codex', 'b', '/p', 'idle', 'created', 'active', 'box', 'linux', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply)
			VALUES ('m', 'codex:a', 'codex:b', 'kept', 'unread', 'created', 'expires', 0)`,
		`INSERT INTO tasks (id, status, progress, created_at, updated_at) VALUES ('t', 'pending', 0, 'created', 'updated')`,
		`INSERT INTO task_dispatches (id, task_id, owner_id, assignee_id, assignee_name, brief, message_id, updated_at)
			VALUES ('d', 't', 'codex:a', 'codex:b', 'b', 'work', 'm', 'updated')`,
	)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm' AND wake = 1 AND text = 'kept'`:                       1,
		`SELECT COUNT(*) FROM agent_inbox WHERE id = 'm' AND kind = 'direct' AND wake = 1`:                        1,
		`SELECT COUNT(*) FROM task_dispatches WHERE id = 'd' AND accept_reminded = 0 AND assignee_status IS NULL`: 1,
		`SELECT COUNT(*) FROM task_dispatches WHERE id = 'd' AND owner_name = 'a'`:                                1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`:                                                           0,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %d, want %d: %v", q, got, want, err)
		}
	}
}

func TestSessionRuntimeIsConnectionLocal(t *testing.T) {
	dir := historicalDatabase(t, 14,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, listening, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES ('pi:1', 'pi', 'profile', '/p', 'listening', 1, 'start', 'recent', 'box', 'linux', 0)`,
		`INSERT INTO pi_client_pids VALUES ('box', 42, 'pi:1', 'recent')`,
		`INSERT INTO tool_use_bindings VALUES ('legacy', 'pi:1', 'recent', '')`,
	)
	check := func(s *Store) {
		t.Helper()
		for q, want := range map[string]int{
			`PRAGMA temp_store`: 2,
			`SELECT count(*) FROM main.sqlite_master WHERE name IN ('session_runtime','session_states','tool_use_bindings','pi_client_pids')`: 0,
			`SELECT count(*) FROM pragma_table_info('agent_sessions') WHERE name IN ('status','listening','last_active_at','stale_from')`:     0,
			`SELECT count(*) FROM session_states WHERE name='profile' AND retained_at='recent' AND status='offline' AND NOT has_runtime`:      1,
			`SELECT count(*) FROM session_runtime`:   0,
			`SELECT count(*) FROM tool_use_bindings`: 0,
			`SELECT count(*) FROM pi_client_pids`:    0,
		} {
			var got int
			if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
				t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
			}
		}
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check(s)
	seed := func() {
		t.Helper()
		if _, err := s.DB.Exec(`INSERT INTO session_runtime (id, status, last_active_at) VALUES ('pi:1','working','now');
			INSERT INTO pi_client_pids VALUES ('box',42,'pi:1','now');
			INSERT INTO tool_use_bindings VALUES ('call','pi:1','now','');`); err != nil {
			t.Fatal(err)
		}
	}
	seed()
	s.DB.SetMaxIdleConns(0)
	s.DB.SetMaxIdleConns(1)
	check(s)
	seed()
	s.Close()
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	check(reopened)
}

// 0018 drops the listen preference; a session that had it on keeps its
// profile, the messages that refer to it and the view over it.
func TestMigrationDropsListening(t *testing.T) {
	dir := historicalDatabase(t, 17,
		`INSERT INTO agent_sessions (id, client, name, note, cwd, listening, created_at, retained_at, hostname, platform, utc_offset)
			VALUES ('claude:on', 'claude', 'lead', 'n', '/p', 1, 'created', 'recent', 'box', 'wsl', 420),
			       ('codex:off', 'codex', 'worker', '', '/p', 0, 'created', 'recent', 'box', 'linux', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply)
			VALUES ('m', 'codex:off', 'claude:on', 'kept', 'unread', 't', 't', 1)`,
	)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM pragma_table_info('agent_sessions') WHERE name = 'listening'`:                                                                                  0,
		`SELECT COUNT(*) FROM session_states WHERE id = 'claude:on' AND name = 'lead' AND note = 'n' AND retained_at = 'recent' AND utc_offset = 420 AND status = 'offline'`: 1,
		`SELECT COUNT(*) FROM agent_sessions`: 2,
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm' AND to_id = 'claude:on' AND status = 'unread'`: 1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`:                                                    0,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %d, want %d: %v", q, got, want, err)
		}
	}
}

// Since 0026 agent_sessions holds any client. The rebuilds of the table since 0019 keep the sessions and what refers to them.
func TestMigrationOpensTheClients(t *testing.T) {
	dir := historicalDatabase(t, 18,
		`INSERT INTO agent_sessions (id, client, name, note, cwd, created_at, retained_at, title, title_source, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'lead', 'n', '/p', 'created', 'recent', 'Work', 'self', 'box', 'wsl', 420, 'lab', 'Ubuntu'),
			       ('codex:2', 'codex', 'worker', '', '/p', 'created', 'recent', '', '', 'box', 'linux', 0, '', '')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply)
			VALUES ('m', 'codex:2', 'claude:1', 'kept', 'unread', 't', 't', 1)`,
	)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
		VALUES ('acme-bot:1', 'acme-bot', 'acme-bot@session#1', '', 't', 't', 'box', 'win32', 0)`); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM agent_sessions WHERE id = 'claude:1' AND name = 'lead' AND note = 'n' AND cwd = '/p' AND created_at = 'created' AND retained_at = 'recent' AND title = 'Work' AND title_source = 'self' AND platform = 'wsl' AND utc_offset = 420 AND label = 'lab' AND environment = 'Ubuntu'`: 1,
		`SELECT COUNT(*) FROM agent_sessions`:                                       3,
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm' AND to_id = 'claude:1'`: 1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`:                             0,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %d, want %d: %v", q, got, want, err)
		}
	}
}

// 0027 keeps what a report message says as data, also for the reports that wait during the upgrade.
func TestMigrationKeepsWaitingReportsAsData(t *testing.T) {
	dir := historicalDatabase(t, 26,
		`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
			VALUES ('sixer:a', 'sixer', 'a', '', 't', 't', 'box', 'linux', 0), ('ai-worker:worker', 'ai-worker', 'w', '', 't', 't', 'box', 'linux', 0)`,
		`INSERT INTO tasks (id, status, created_at, updated_at) VALUES ('t', 'completed', 't', 't')`,
		`INSERT INTO task_dispatches (id, task_id, owner_id, assignee_id, assignee_name, brief, message_id, status, report, result_uri, updated_at)
			VALUES ('d', 't', 'sixer:a', 'ai-worker:worker', 'w', 'b', 'x', 'completed', 'It''s "done".', '/r', 't')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES
			('last', 'ai-worker:worker', 'sixer:a', 'Task t, dispatch d: completed.'||char(10, 10)||'It''s "done".'||char(10, 10)||'Evidence: /r', 'unread', 't', 't', 0),
			('before', 'ai-worker:worker', 'sixer:a', 'Task t, dispatch d: blocked.'||char(10, 10)||'Which one?', 'unread', 't', 't', 0)`,
	)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var report string
	if err := s.DB.QueryRow(`SELECT report FROM agent_inbox WHERE id = 'last' AND (SELECT report FROM agent_inbox WHERE id = 'before') IS NULL`).Scan(&report); err != nil {
		t.Fatal(err)
	}
	if want := `{"taskId":"t","dispatchId":"d","status":"completed","text":"It's \"done\".","resultUri":"/r"}`; report != want {
		t.Fatalf("report %s, want %s", report, want)
	}
}

// 0022 adds the requestId of a task; the tasks from before have none and may share a creator.
func TestMigrationAddsTaskRequests(t *testing.T) {
	dir := historicalDatabase(t, 21,
		`INSERT INTO tasks (id, status, created_at, updated_at, creator_id) VALUES ('t1', 'pending', 't', 't', 'codex:1'), ('t2', 'completed', 't', 't', 'codex:1')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var n int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM tasks WHERE request_id = '' AND creator_id = 'codex:1'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d tasks kept, want 2: %v", n, err)
	}
	insert := func(id, creator string) error {
		_, err := s.DB.Exec(`INSERT INTO tasks (id, status, created_at, updated_at, creator_id, request_id) VALUES (?, 'pending', 't', 't', ?, 'r')`, id, creator)
		return err
	}
	if err := errors.Join(insert("t3", "codex:1"), insert("t4", "codex:2")); err != nil {
		t.Fatal(err)
	}
	if insert("t5", "codex:1") == nil {
		t.Fatal("two tasks of one conversation share a requestId")
	}
}

// 0023 adds the requestId of a message; the messages from before have none and may share a sender.
func TestMigrationAddsMessageRequests(t *testing.T) {
	dir := historicalDatabase(t, 22,
		`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
			VALUES ('codex:1', 'codex', 'a', '/p', 't', 't', 'box', 'wsl', 0), ('codex:2', 'codex', 'b', '/p', 't', 't', 'box', 'wsl', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES
			('m1', 'codex:1', 'codex:2', 'one', 'unread', 't', 't', 1), ('m2', 'codex:1', 'codex:2', 'two', 'read', 't', 't', 1)`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var n int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM agent_inbox i JOIN agent_messages m ON m.id = i.id WHERE m.request_id = '' AND i.text IN ('one', 'two')").Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d messages kept, want 2: %v", n, err)
	}
	insert := func(id, from, to string) error {
		_, err := s.DB.Exec(`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply, request_id)
			VALUES (?, ?, ?, 'x', 'unread', 't', 't', 1, 'r')`, id, from, to)
		return err
	}
	if err := errors.Join(insert("m3", "codex:1", "codex:2"), insert("m4", "codex:2", "codex:1")); err != nil {
		t.Fatal(err)
	}
	if insert("m5", "codex:1", "codex:2") == nil {
		t.Fatal("two messages of one conversation share a requestId")
	}
}

// 0028 drops the files of upload_project_asset and two indexes that no query used, and keeps the projects.
func TestMigrationDropsUnused(t *testing.T) {
	dir := historicalDatabase(t, 26,
		`INSERT INTO projects (id, position, name, description, tech_stack, repository_url, local_path, endpoints, api_spec, last_updated, last_active)
			VALUES ('web_a', 1, 'A', '', '[]', '', '', '[]', '[]', 't', 't')`,
		`INSERT INTO project_relations (project_id, position, target_id, type) VALUES ('web_a', 0, 'web_b', 'related')`,
		`INSERT INTO project_assets (project_id, file_name, data, updated_at) VALUES ('web_a', 'a.txt', x'00', 't')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM sqlite_schema WHERE name IN ('project_assets', 'idx_events_action', 'idx_tasks_project')`: 0,
		`SELECT COUNT(*) FROM projects`:          1,
		`SELECT COUNT(*) FROM project_relations`: 1,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %d, want %d: %v", q, got, want, err)
		}
	}
}

// 0030 adds request_id on broadcasts and task_report_requests for report_task retries.
func TestMigrationAddsRequestIDs(t *testing.T) {
	dir := historicalDatabase(t, 29,
		`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset)
			VALUES ('codex:1', 'codex', 'a', '/p', 't', 't', 'box', 'wsl', 0), ('codex:2', 'codex', 'b', '/p', 't', 't', 'box', 'wsl', 0)`,
		`INSERT INTO broadcasts (id, from_id, text, expects_reply, created_at, expires_at) VALUES
			('b1', 'codex:1', 'one', 0, 't', 't'), ('b2', 'codex:1', 'two', 0, 't', 't')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var n int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM broadcasts WHERE request_id = '' AND from_id = 'codex:1'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d broadcasts kept, want 2: %v", n, err)
	}
	insert := func(id, from string) error {
		_, err := s.DB.Exec(`INSERT INTO broadcasts (id, from_id, text, expects_reply, created_at, expires_at, request_id) VALUES (?, ?, 'x', 0, 't', 't', 'r')`, id, from)
		return err
	}
	if err := errors.Join(insert("b3", "codex:1"), insert("b4", "codex:2")); err != nil {
		t.Fatal(err)
	}
	if insert("b5", "codex:1") == nil {
		t.Fatal("two broadcasts of one conversation share a requestId")
	}
	if _, err := s.DB.Exec(`INSERT INTO tasks (id, status, created_at, updated_at, creator_id) VALUES ('t1', 'pending', 't', 't', 'codex:1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO task_report_requests (session_id, request_id, task_id, dispatch_id, status, revision, applied, created_at)
		VALUES ('codex:2', 'req1', 't1', 'd1', 'completed', 1, 1, 't')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO task_report_requests (session_id, request_id, task_id, dispatch_id, status, revision, applied, created_at)
		VALUES ('codex:2', 'req1', 't1', 'd1', 'completed', 1, 1, 't')`); err == nil {
		t.Fatal("duplicate task_report_requests key accepted")
	}
	if _, err := s.DB.Exec(`DELETE FROM tasks WHERE id = 't1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM task_report_requests").Scan(&n); err != nil || n != 0 {
		t.Fatalf("task_report_requests did not cascade on task delete: %d (%v)", n, err)
	}
}

func TestMigrationKeepsOrdinaryTurns(t *testing.T) {
	dir := historicalDatabase(t, 34,
		`INSERT INTO session_turns (session_id, started_at, turn_id, text) VALUES ('codex:1','start','t1','Keep it?')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var text string
	if err := s.DB.QueryRow(`SELECT text FROM session_turns
		WHERE session_id='codex:1' AND turn_id='t1' AND meeting_role='' AND prior_turn IS NULL`).Scan(&text); err != nil || text != "Keep it?" {
		t.Fatalf("ordinary turn after migration: %q, %v", text, err)
	}
}

func TestMigrationKeepsPendingDraft(t *testing.T) {
	dir := historicalDatabase(t, 36,
		`INSERT INTO meetings (id,topic,status,active_order,initiator,participants,created_at,current_proposal_id)
   VALUES ('m','topic','active',1,'a','[]','now',42)`,
		`INSERT INTO meeting_messages(id,meeting_id,seq,sender,text,category,timestamp)
   VALUES (41,'m',1,'a','idea','PROPOSAL','t'), (42,'m',2,'a','Title'||char(10)||'Body','PROPOSAL','t')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM meeting_agenda WHERE meeting_id='m' AND id=2 AND draft_id=2 AND title='Title' AND outcome IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("pending draft: %d, %v", n, err)
	}
}

func TestMigrationChatHistory(t *testing.T) {
	dir := historicalDatabase(t, 37, `INSERT INTO session_turns(session_id,started_at,turn_id,text,sent) VALUES ('codex:1','start','t1','old','["sent"]')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var text string
	if err := s.DB.QueryRow(`SELECT text FROM session_turns WHERE session_id='codex:1' AND turn_id='t1' AND sent='["sent"]'
 AND pending_sent='[]' AND origins='{"sources":["unknown"],"received":[]}'`).Scan(&text); err != nil || text != "old" {
		t.Fatalf("legacy turn after migration: %q, %v", text, err)
	}
}

func TestMigrationCalls(t *testing.T) {
	dir := historicalDatabase(t, 38,
		`INSERT INTO tasks(id,status,created_at,updated_at) VALUES ('parent','running','t','t'),('child','running','t','t')`,
		`INSERT INTO task_dispatches(id,task_id,owner_id,assignee_id,assignee_name,brief,message_id,updated_at) VALUES ('d1','parent','codex:1','codex:2','b','work','m1','t'),('d2','child','codex:2','codex:3','c','part','m2','t')`)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var n int
	if err := s.DB.QueryRow("SELECT count(*) FROM call_work WHERE (task_id='parent' AND work_id='task:parent') OR (task_id='child' AND work_id='')").Scan(&n); err != nil || n != 2 {
		t.Fatalf("existing assignment routing: %d %v", n, err)
	}
}

// 0047 keeps what the user has still to decide and drops what is over, and 0050 makes events of it.
func TestMigrationOpenQuestions(t *testing.T) {
	item := func(id, task, state string, asked int) string {
		return fmt.Sprintf("INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state,asked) VALUES('%s','claude:1','%s','','blocked','?',1,1,'%s',%d)", id, task, state, asked)
	}
	dir := historicalDatabase(t, 46,
		`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, title, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 't', 't', '', 'box', 'wsl', 0, '', '')`,
		`INSERT INTO tasks (id, status, created_at, updated_at) VALUES ('going', 'running', 't', 't'), ('over', 'completed', 't', 't')`,
		item("ask:missed", "", "missed", 1), item("ask:seen", "", "seen", 1), item("ask:answered", "", "seen", 0),
		item("task:going", "going", "missed", 0), item("task:over", "over", "missed", 0))
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	assertLatestVersion(t, s)
	var got string
	if err := s.DB.QueryRow("SELECT group_concat(id||' '||type||' '||rung, ', ') FROM (SELECT id,type,rung FROM user_events WHERE gone='' ORDER BY id)").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "ask:missed question 1, task:going task 1"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
