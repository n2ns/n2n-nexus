package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// 0004 rebuilds meetings without losing a row of it or of the tables that
// refer to it, and fills the snapshots from the sessions as they are.
func TestMigrationRetentionKeepsMeetingsAndBackfills(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"0001_core.sql", "0002_agents.sql", "0003_session_environment.sql"} {
		body, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 3`,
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
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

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
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"0001_core.sql", "0002_agents.sql", "0003_session_environment.sql", "0004_retention.sql", "0005_unread_check.sql", "0006_meeting_seat.sql", "0007_broadcast.sql"} {
		body, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 7`,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, title, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'idle', 't', 't', '', 'box', 'wsl', 0, '', 'Ubuntu'),
			       ('codex:2', 'codex', 'codex@p#2', '/p', 'idle', 't', 't', '', 'box', 'wsl', 0, '', 'Ubuntu')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply, wake)
			VALUES ('a', 'claude:1', 'codex:2', 'quiet', 'unread', 't', 't', 0, 0), ('b', 'codex:2', 'claude:1', 'loud', 'read', 't', 't', 1, 1)`,
		`INSERT INTO broadcasts (id, from_id, text, expects_reply, created_at, expires_at) VALUES ('c', 'claude:1', 'all', 0, 't', 't')`,
		`INSERT INTO broadcast_deliveries (broadcast_id, to_id, status, wake) VALUES ('c', 'codex:2', 'unread', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, reply_to_broadcast, status, created_at, expires_at, expects_reply, wake)
			VALUES ('d', 'codex:2', 'claude:1', 'answer', 'c', 'unread', 't', 't', 0, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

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
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() >= "0009" {
			break
		}
		body, err := migrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 8`,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, title, hostname, platform, utc_offset, label, environment)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'idle', 't', 't', 'Work', 'box', 'wsl', 60, 'lab', 'Ubuntu'),
			       ('codex:2', 'codex', 'codex@p#2', '/p', 'offline', 't', 't', '', 'box', 'linux', 0, '', '')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m1', 'claude:1', 'codex:2', 'hi', 'unread', 't', 't', 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM agent_sessions WHERE (id = 'claude:1' AND title = 'Work' AND utc_offset = 60 AND label = 'lab' AND environment = 'Ubuntu') OR (id = 'codex:2' AND status = 'offline')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("sessions kept: %d %v", n, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
		VALUES ('pi:3', 'pi', 'pi@p#3', '/p', 'idle', 't', 't', 'box', 'linux', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('box', 42, 'pi:3', 't')`); err != nil {
		t.Fatal(err)
	}
	// Foreign keys hold against the rebuilt table: a message to an unknown session is refused.
	if _, err := s.DB.Exec(`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m2', 'claude:1', 'nobody', 'x', 'unread', 't', 't', 0)`); err == nil {
		t.Fatal("a message to an unknown session was stored")
	}
	if !strings.Contains(sessionsSQL(t, s), "'pi'") {
		t.Fatal("client check does not allow pi")
	}
}

func sessionsSQL(t *testing.T, s *Store) string {
	t.Helper()
	var text string
	if err := s.DB.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'agent_sessions'`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	return text
}

func TestMigrationSessionExpiryKeepsActivityAndReferences(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0010" {
			break
		}
		body, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 9`,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES ('codex:a', 'codex', 'a', '/p', 'idle', 'created', 'active-a', 'box', 'linux', 0),
			       ('pi:b', 'pi', 'b', '/p', 'offline', 'created', 'active-b', 'box', 'linux', 0)`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply)
			VALUES ('m', 'codex:a', 'pi:b', 'retained', 'unread', 'created', 'expires', 1)`,
		`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('box', 42, 'pi:b', 'active-b')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for q, want := range map[string]int{
		`PRAGMA user_version`:                           13,
		`PRAGMA foreign_keys`:                           1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`: 0,
		`SELECT COUNT(*) FROM agent_sessions WHERE stale_from = '' AND ((id = 'codex:a' AND status = 'idle' AND last_active_at = 'active-a') OR (id = 'pi:b' AND status = 'offline' AND last_active_at = 'active-b'))`: 2,
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm' AND from_id = 'codex:a' AND to_id = 'pi:b' AND text = 'retained'`:                                                                                          1,
		`SELECT COUNT(*) FROM pi_client_pids WHERE session_id = 'pi:b' AND client_pid = 42`:                                                                                                                            1,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
		}
	}
}

// 0011 rebuilds agent_sessions for the Antigravity client without losing a
// session column or a row that refers to a session, and Antigravity sessions
// can then be stored; an unknown client is still refused.
func TestMigrationAntigravityClientKeepsSessions(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0011" {
			break
		}
		body, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 10`,
		`INSERT INTO agent_sessions (id, client, name, note, cwd, status, listening, created_at, last_active_at, title, title_source, hostname, platform, utc_offset, label, environment, stale_from)
			VALUES ('claude:1', 'claude', 'claude@p#1', 'note-1', '/p', 'listening', 1, 'created-1', 'active-1', 'Work', 'self', 'box', 'wsl', 60, 'lab', 'Ubuntu', ''),
			       ('codex:2', 'codex', 'codex@p#2', '', '/q', 'offline', 0, 'created-2', 'active-2', 'T', 'client', 'box', 'linux', 0, '', '', 'idle'),
			       ('pi:3', 'pi', 'pi@p#3', '', '/r', 'idle', 0, 'created-3', 'active-3', '', '', 'mac', 'darwin', -300, '', '', '')`,
		`INSERT INTO agent_messages (id, from_id, to_id, text, status, created_at, expires_at, expects_reply) VALUES ('m1', 'claude:1', 'codex:2', 'hi', 'unread', 't', 't', 1)`,
		`INSERT INTO broadcasts (id, from_id, text, created_at, expires_at, expects_reply) VALUES ('b1', 'pi:3', 'all', 't', 't', 0)`,
		`INSERT INTO broadcast_deliveries (broadcast_id, to_id, status, wake) VALUES ('b1', 'claude:1', 'unread', 0)`,
		`INSERT INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES ('mac', 42, 'pi:3', 't')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		`PRAGMA user_version`:                           13,
		`PRAGMA foreign_keys`:                           1,
		`SELECT COUNT(*) FROM pragma_foreign_key_check`: 0,
		`SELECT COUNT(*) FROM agent_sessions WHERE id = 'claude:1' AND client = 'claude' AND name = 'claude@p#1' AND note = 'note-1' AND cwd = '/p' AND status = 'listening' AND listening = 1 AND created_at = 'created-1' AND last_active_at = 'active-1' AND title = 'Work' AND title_source = 'self' AND hostname = 'box' AND platform = 'wsl' AND utc_offset = 60 AND label = 'lab' AND environment = 'Ubuntu' AND stale_from = ''`: 1,
		`SELECT COUNT(*) FROM agent_sessions WHERE id = 'codex:2' AND status = 'offline' AND title_source = 'client' AND stale_from = 'idle'`: 1,
		`SELECT COUNT(*) FROM agent_sessions WHERE id = 'pi:3' AND platform = 'darwin' AND utc_offset = -300`:                                 1,
		`SELECT COUNT(*) FROM agent_messages WHERE id = 'm1' AND from_id = 'claude:1' AND to_id = 'codex:2'`:                                  1,
		`SELECT COUNT(*) FROM broadcast_deliveries WHERE broadcast_id = 'b1' AND to_id = 'claude:1'`:                                          1,
		`SELECT COUNT(*) FROM pi_client_pids WHERE session_id = 'pi:3' AND client_pid = 42`:                                                   1,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_agent_sessions_name'`:                                        1,
	} {
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
		VALUES ('antigravity:4', 'antigravity', 'antigravity@p#4', '/p', 'idle', 't', 't', 'box', 'linux', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
		VALUES ('other:5', 'other', 'other@p#5', '/p', 'idle', 't', 't', 'box', 'linux', 0)`); err == nil {
		t.Fatal("a session of an unknown client was stored")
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
		if _, err := s.DB.Exec(`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES (?, ?, ?, '/p', 'idle', 't', 't', 'box', 'linux', 0)`, client+":1", client, client+"@p#1"); err != nil {
			t.Fatalf("%s: %v", client, err)
		}
	}
	var v int
	if err := s.DB.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != 13 {
		t.Fatalf("user_version %d %v", v, err)
	}
}

// 0012 adds the calling agent to the tool-use bindings: the ones bound before
// it are the conversation's own.
func TestMigrationToolUseAgentKeepsBindings(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0012" {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 11`,
		`INSERT INTO agent_sessions (id, client, name, cwd, status, created_at, last_active_at, hostname, platform, utc_offset)
			VALUES ('claude:1', 'claude', 'claude@p#1', '/p', 'working', 't', 't', 'box', 'linux', 0)`,
		`INSERT INTO tool_use_bindings (tool_use_id, session_id, created_at) VALUES ('toolu_1', 'claude:1', 't')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var session, agent string
	if err := s.DB.QueryRow(`SELECT session_id, agent_id FROM tool_use_bindings WHERE tool_use_id = 'toolu_1'`).Scan(&session, &agent); err != nil || session != "claude:1" || agent != "" {
		t.Fatalf("binding after 0012: %q %q %v", session, agent, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO tool_use_bindings (tool_use_id, session_id, agent_id, created_at) VALUES ('toolu_2', 'claude:1', 'agent-1', 't')`); err != nil {
		t.Fatal(err)
	}
	var v int
	if err := s.DB.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != 13 {
		t.Fatalf("user_version %d %v", v, err)
	}
}
