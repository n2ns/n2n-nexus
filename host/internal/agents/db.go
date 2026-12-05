package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/n2ns/n2n-nexus/host/internal/api"
	"github.com/n2ns/n2n-nexus/host/internal/protocol"
	"github.com/n2ns/n2n-nexus/host/internal/store"
)

// Queries on the agent tables. Every caller holds Agents.mu, so a read
// followed by a write sees no other agent request in between; statements that
// must commit together run in one transaction. The store has one connection:
// inside a transaction every query goes through the tx.

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// bg: database work is not tied to the request (a client going away must not
// undo a status change it caused).
var bg = context.Background()

type session struct {
	ID, Client, Name, Note, Cwd, Status string
	// Title is the conversation's title, for display only; TitleSource is
	// "client" (from the hooks), "self" (set_profile) or "" (none).
	Title, TitleSource string
	machine
	// Label is a short machine name the session set itself, shown in place of Hostname.
	Label                   string
	Listening               bool
	CreatedAt, LastActiveAt string
	// StaleFrom is the status before expiry, or "" if not expired. Only an
	// expired idle session may resume through BackgroundWait; SessionEnd clears it.
	StaleFrom string
}

// machine is where a conversation runs, as its hooks report it: Platform is
// darwin, linux, wsl or win32; Environment tells environments that share the
// host name apart (the WSL distribution), "" when there is no such thing;
// UTCOffset is local time minus UTC in minutes.
type machine struct {
	Hostname, Platform, Environment string
	UTCOffset                       int
}

// machineName is how a session's machine is shown: "<label or hostname> · <platform>[ <environment>]".
func (s *session) machineName() string {
	name := s.Label
	if name == "" {
		name = s.Hostname
	}
	shown := name + " · " + api.Platforms[s.Platform]
	if s.Environment != "" {
		shown += " " + s.Environment
	}
	return shown
}

// knownPlatform: a platform value the hooks may report.
func knownPlatform(platform string) bool {
	_, ok := api.Platforms[platform]
	return ok
}

// message is an item of a session's inbox (the agent_inbox view): a direct
// message, or a broadcast's delivery, whose ID is the broadcast's.
type message struct {
	// Kind is "direct" or "broadcast".
	Kind                                                     string
	ID, FromID, FromName, FromTitle, FromMachine, ToID, Text string
	// ReplyTo is the direct message or broadcast this one answers, ReplyKind
	// says which ("direct" or "broadcast"); both nil when it answers nothing.
	ReplyTo, ReplyKind *string
	// Scope is the working directory a broadcast was limited to, nil for every
	// online session and for a direct message.
	Scope                        *string
	Status, CreatedAt, ExpiresAt string
	NotifiedAt, ReadAt           *string
	// ExpectsReply: the sender wants an answer; Wake: the item may wake the
	// recipient (every direct message; a broadcast delivered while it was listening).
	ExpectsReply, Wake bool
}

type notice struct {
	ID   int64
	Text string
	// MeetingID is the meeting the notice comes from, "" for none.
	MeetingID string
	// Wakes: the notice may wake the session (not from a meeting it left or takes part in asynchronously).
	Wakes bool
}

const sessionColumns = "id, client, name, note, cwd, status, listening, created_at, last_active_at, title, title_source, hostname, platform, environment, utc_offset, label, stale_from"

func scanSession(row interface{ Scan(...any) error }) (*session, error) {
	var s session
	var listening int
	if err := row.Scan(&s.ID, &s.Client, &s.Name, &s.Note, &s.Cwd, &s.Status, &listening, &s.CreatedAt, &s.LastActiveAt, &s.Title, &s.TitleSource, &s.Hostname, &s.Platform, &s.Environment, &s.UTCOffset, &s.Label, &s.StaleFrom); err != nil {
		return nil, err
	}
	s.Listening = listening == 1
	return &s, nil
}

func querySessions(q querier, query string, args ...any) ([]*session, error) {
	rows, err := q.QueryContext(bg, query, args...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (*session, error) { return scanSession(rows) })
}

// getSession returns the session, or nil when there is none.
func getSession(q querier, id string) (*session, error) {
	s, err := scanSession(q.QueryRowContext(bg, "SELECT "+sessionColumns+" FROM agent_sessions WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

func (a *Agents) tx(fn func(tx *sql.Tx) error) error { return a.o.Store.Tx(bg, fn) }

func (a *Agents) db() *sql.DB { return a.o.Store.DB }

func (a *Agents) iso(t time.Time) string { return store.ISO(t) }

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }

// nameTaken: whether a session other than exceptID that is not offline uses name.
func nameTaken(q querier, name, exceptID string) (bool, error) {
	return store.Exists(q.QueryRowContext(bg, "SELECT 1 FROM agent_sessions WHERE name = ? AND id != ? AND status != 'offline' LIMIT 1", name, exceptID))
}

// autoName is a session's own name, <client>@<cwd basename>#<the end of its
// client session id>: the last 4 letters and digits of the id, more when
// another session in the database (of any status) has that name, so a name
// never stands for two sessions while both are recorded.
func autoName(q querier, id, client, cwd string) (string, error) {
	base := baseName(cwd)
	if base == "" {
		base = "session"
	}
	var tail []rune
	for _, r := range strings.TrimPrefix(id, client+":") {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			tail = append(tail, unicode.ToLower(r))
		}
	}
	for n := min(4, len(tail)); ; n++ {
		name := client + "@" + base + "#" + string(tail[len(tail)-n:])
		taken, err := nameUsed(q, name, id)
		if err != nil || !taken || n == len(tail) {
			return name, err
		}
	}
}

// nameUsed: another session in the database, of any status, has the name.
func nameUsed(q querier, name, exceptID string) (bool, error) {
	return store.Exists(q.QueryRowContext(bg, "SELECT 1 FROM agent_sessions WHERE name = ? AND id != ? LIMIT 1", name, exceptID))
}

// baseName is the last element of a client's working directory (either
// separator: the client may run on another system than the host), or "".
func baseName(cwd string) string {
	trimmed := strings.TrimRight(cwd, `/\`)
	if i := strings.LastIndexAny(trimmed, `/\`); i >= 0 {
		return trimmed[i+1:]
	}
	return trimmed
}

// touch creates the session if it does not exist (named by autoName)
// and refreshes its last activity time and where it runs; m is nil only for an
// event the client sends on its behalf (BackgroundWait), which never creates a session.
func (a *Agents) touch(id, client, cwd string, m *machine, now time.Time) error {
	return a.tx(func(tx *sql.Tx) error {
		at := a.iso(now)
		existing, err := getSession(tx, id)
		if err != nil {
			return err
		}
		if existing != nil {
			if m == nil {
				_, err = tx.ExecContext(bg, "UPDATE agent_sessions SET last_active_at = ? WHERE id = ?", at, id)
			} else {
				_, err = tx.ExecContext(bg, "UPDATE agent_sessions SET last_active_at = ?, hostname = ?, platform = ?, environment = ?, utc_offset = ? WHERE id = ?", at, m.Hostname, m.Platform, m.Environment, m.UTCOffset, id)
			}
			return err
		}
		name, err := autoName(tx, id, client, cwd)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(bg,
			"INSERT INTO agent_sessions (id, client, name, note, cwd, status, listening, created_at, last_active_at, hostname, platform, environment, utc_offset) VALUES (?, ?, ?, '', ?, 'idle', 0, ?, ?, ?, ?, ?, ?)",
			id, client, name, cwd, at, at, m.Hostname, m.Platform, m.Environment, m.UTCOffset)
		return err
	})
}

// refresh sets the last activity time of an existing session.
func (a *Agents) refresh(id string, now time.Time) error {
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET last_active_at = ? WHERE id = ?", a.iso(now), id)
	return err
}

// setStatus sets the status. A session coming back from offline whose name
// another non-offline session took meanwhile (with set_profile) gets its own name again.
func (a *Agents) setStatus(id, status string) error {
	return a.tx(func(tx *sql.Tx) error {
		current, err := getSession(tx, id)
		if err != nil || current == nil {
			return err
		}
		if current.Status == "offline" && status != "offline" {
			taken, err := nameTaken(tx, current.Name, id)
			if err != nil {
				return err
			}
			if taken {
				name, err := autoName(tx, id, current.Client, current.Cwd)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET name = ? WHERE id = ?", name, id); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(bg, "UPDATE agent_sessions SET status = ?, stale_from = '' WHERE id = ?", status, id)
		return err
	})
}

// setStatusIf sets the status only while it is still expected.
func (a *Agents) setStatusIf(id, expected, status string) error {
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET status = ? WHERE id = ? AND status = ?", status, id, expected)
	return err
}

func (a *Agents) setListening(id string, on bool) error {
	v := 0
	if on {
		v = 1
	}
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET listening = ? WHERE id = ?", v, id)
	return err
}

// oneLine collapses each run of control characters (line breaks included) and
// Unicode line and paragraph separators in a stored display text to one space:
// notifications frame such texts on single lines.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) }), " ")
}

// setClientTitle stores the title the client's hook reported, cut to
// maxTitleChars characters (code points, as the client and set_profile's
// schema count), unless the session set its own with set_profile; an
// unchanged title is not written.
func (a *Agents) setClientTitle(id, title string) error {
	title = oneLine(title)
	if r := []rune(title); len(r) > a.o.Contract.Hook.Limits.MaxTitleChars {
		title = string(r[:a.o.Contract.Hook.Limits.MaxTitleChars])
	}
	if title == "" {
		return nil
	}
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET title = ?, title_source = 'client' WHERE id = ? AND title_source != 'self' AND title != ?", title, id, title)
	return err
}

// setClientTitleOnce stores the client's title, cut as setClientTitle does, only
// while the session has none: neither an earlier one from the client nor its own.
func (a *Agents) setClientTitleOnce(id, title string) error {
	title = oneLine(title)
	if r := []rune(title); len(r) > a.o.Contract.Hook.Limits.MaxTitleChars {
		title = string(r[:a.o.Contract.Hook.Limits.MaxTitleChars])
	}
	if title == "" {
		return nil
	}
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET title = ?, title_source = 'client' WHERE id = ? AND title_source = ''", title, id)
	return err
}

// updateProfile sets name, note, title and/or label; a name another non-offline session uses is the caller's error.
// A non-empty title is the session's own (the client's no longer replaces it); "" clears it and lets the client's apply again.
func (a *Agents) updateProfile(id string, name, note, title, label *string) (*session, error) {
	var out *session
	err := a.tx(func(tx *sql.Tx) error {
		if name != nil {
			taken, err := nameTaken(tx, *name, id)
			if err != nil {
				return err
			}
			if taken {
				return api.Errorf("Name '%s' is already used by another session.", *name)
			}
			if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET name = ? WHERE id = ?", *name, id); err != nil {
				return err
			}
		}
		if note != nil {
			if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET note = ? WHERE id = ?", oneLine(*note), id); err != nil {
				return err
			}
		}
		if title != nil {
			t := oneLine(*title)
			source := "self"
			if t == "" {
				source = ""
			}
			if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET title = ?, title_source = ? WHERE id = ?", t, source, id); err != nil {
				return err
			}
		}
		if label != nil {
			if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET label = ? WHERE id = ?", oneLine(*label), id); err != nil {
				return err
			}
		}
		var err error
		out, err = getSession(tx, id)
		return err
	})
	return out, err
}

// findRecipient: a session by exact id (any status), else a non-offline session by name.
func (a *Agents) findRecipient(to string) (*session, error) {
	s, err := getSession(a.db(), to)
	if err != nil || s != nil {
		return s, err
	}
	list, err := querySessions(a.db(), "SELECT "+sessionColumns+" FROM agent_sessions WHERE name = ? AND status != 'offline' ORDER BY last_active_at DESC LIMIT 1", to)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// expireStale sets idle and working sessions without activity since before
// offline; it returns them.
func (a *Agents) expireStale(before time.Time) ([]string, error) {
	var ids []string
	err := a.tx(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(bg, "SELECT id FROM agent_sessions WHERE status IN ('idle', 'working') AND last_active_at < ?", a.iso(before))
		if ids, err = store.Append(ids, rows, err, store.ScanString); err != nil {
			return err
		}
		_, err = tx.ExecContext(bg, "UPDATE agent_sessions SET stale_from = status, status = 'offline' WHERE status IN ('idle', 'working') AND last_active_at < ?", a.iso(before))
		return err
	})
	return ids, err
}

// listPeers: other sessions that are not offline, most recent first.
func (a *Agents) listPeers(selfID string) ([]*session, error) {
	return querySessions(a.db(), "SELECT "+sessionColumns+" FROM agent_sessions WHERE id != ? AND status != 'offline' ORDER BY last_active_at DESC", selfID)
}

// addMessage adds an unread direct message and returns its id; replyTo is
// the inbox item it answers, nil for none.
func (a *Agents) addMessage(fromID, toID, text string, replyTo *message, expectsReply bool, now time.Time) (string, error) {
	return a.insertMessage(a.db(), fromID, toID, text, replyTo, expectsReply, now, a.messageDeadline(now))
}

func (a *Agents) messageDeadline(now time.Time) time.Time {
	return now.Add(ms(a.o.Contract.Hook.Timing.MessageTtlMs))
}

func (a *Agents) insertMessage(q querier, fromID, toID, text string, replyTo *message, expectsReply bool, now, expiresAt time.Time) (string, error) {
	var direct, broadcast *string
	if replyTo != nil {
		if replyTo.Kind == "broadcast" {
			broadcast = &replyTo.ID
		} else {
			direct = &replyTo.ID
		}
	}
	id := uuid.NewString()
	_, err := q.ExecContext(bg,
		"INSERT INTO agent_messages (id, from_id, to_id, text, reply_to, reply_to_broadcast, status, created_at, expires_at, expects_reply) VALUES (?, ?, ?, ?, ?, ?, 'unread', ?, ?, ?)",
		id, fromID, toID, text, direct, broadcast, a.iso(now), a.iso(expiresAt), expectsReply)
	return id, err
}

// updateItem runs "UPDATE <table> SET set WHERE <item> AND cond" on the inbox
// item id of session toID, whichever kind it is; args fill set, then cond.
func updateItem(q querier, toID, id, set, cond string, args ...any) error {
	args = append(args, id, toID)
	if _, err := q.ExecContext(bg, "UPDATE agent_messages SET "+set+" WHERE "+cond+" AND id = ? AND to_id = ?", args...); err != nil {
		return err
	}
	_, err := q.ExecContext(bg, "UPDATE broadcast_deliveries SET "+set+" WHERE "+cond+" AND broadcast_id = ? AND to_id = ?", args...)
	return err
}

// onlineSessions: the sessions other than selfID that are not offline, most recent first.
func (a *Agents) onlineSessions(selfID string) ([]*session, error) {
	return querySessions(a.db(), "SELECT "+sessionColumns+" FROM agent_sessions WHERE id != ? AND status != 'offline' ORDER BY last_active_at DESC", selfID)
}

// addBroadcast writes a broadcast and its delivery to each recipient in one
// transaction and returns its id. A delivery may wake its recipient only when
// that one is listening now.
func (a *Agents) addBroadcast(fromID string, to []*session, text string, project *string, expectsReply bool, now time.Time) (string, error) {
	id := uuid.NewString()
	err := a.tx(func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(bg, "INSERT INTO broadcasts (id, from_id, text, project, expects_reply, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			id, fromID, text, project, expectsReply, a.iso(now), a.iso(now.Add(ms(a.o.Contract.Hook.Timing.MessageTtlMs)))); err != nil {
			return err
		}
		for _, s := range to {
			if _, err := tx.ExecContext(bg, "INSERT INTO broadcast_deliveries (broadcast_id, to_id, status, wake) VALUES (?, ?, 'unread', ?)", id, s.ID, s.Status == "listening"); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

const messageSelect = `
    SELECT m.kind, m.id, m.from_id, s.name AS from_name, s.title AS from_title, s.hostname, s.platform, s.environment, s.label, m.to_id, m.text,
           m.reply_to, m.reply_kind, m.scope, m.status, m.created_at, m.expires_at, m.notified_at, m.read_at, m.expects_reply, m.wake
    FROM agent_inbox m JOIN agent_sessions s ON s.id = m.from_id`

func queryMessages(q querier, query string, args ...any) ([]*message, error) {
	rows, err := q.QueryContext(bg, query, args...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (*message, error) {
		var m message
		var from session
		err := rows.Scan(&m.Kind, &m.ID, &m.FromID, &m.FromName, &m.FromTitle, &from.Hostname, &from.Platform, &from.Environment, &from.Label, &m.ToID, &m.Text,
			&m.ReplyTo, &m.ReplyKind, &m.Scope, &m.Status, &m.CreatedAt, &m.ExpiresAt, &m.NotifiedAt, &m.ReadAt, &m.ExpectsReply, &m.Wake)
		m.FromMachine = from.machineName()
		return &m, err
	})
}

// getMessage returns the inbox item id of session toID, nil when there is none.
func (a *Agents) getMessage(id, toID string) (*message, error) {
	list, err := queryMessages(a.db(), messageSelect+" WHERE m.id = ? AND m.to_id = ?", id, toID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// unread: unread messages for a session, oldest first.
func unread(q querier, toID string) ([]*message, error) {
	return queryMessages(q, messageSelect+" WHERE m.to_id = ? AND m.status = 'unread' ORDER BY m.created_at, m.kind, m.seq", toID)
}

// pendingNotices: notices not delivered by a hook yet, oldest first.
func (a *Agents) pendingNotices(sessionID string) ([]notice, error) {
	rows, err := a.db().QueryContext(bg, `SELECT n.id, n.text, COALESCE(n.meeting_id, ''), COALESCE(mm.mode, 'active') = 'active' AND mm.left_at IS NULL
		FROM agent_notices n LEFT JOIN meeting_members mm ON mm.meeting_id = n.meeting_id AND mm.member_id = n.session_id
		WHERE n.session_id = ? AND n.notified_at IS NULL ORDER BY n.id`, sessionID)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (notice, error) {
		var n notice
		return n, rows.Scan(&n.ID, &n.Text, &n.MeetingID, &n.Wakes)
	})
}

// addNotice adds a notice for a session; meetingID is the meeting it comes from, "" for none.
func (a *Agents) addNotice(q querier, sessionID, text, meetingID string, now time.Time) error {
	_, err := q.ExecContext(bg, "INSERT INTO agent_notices (session_id, text, created_at, meeting_id) VALUES (?, ?, ?, ?)",
		sessionID, text, a.iso(now), sql.NullString{String: meetingID, Valid: meetingID != ""})
	return err
}

// unmarkNotified marks messages and notices as not notified again (a wake
// whose delivery failed); the messages it showed whole are unread again.
func (a *Agents) unmarkNotified(sessionID string, messageIDs []string, noticeIDs []int64) error {
	// A failed wake can arrive after the owner revoked its assignment or the
	// assignee reported it. Only put a still-actionable assignment back.
	const retryable = `status IN ('unread', 'read') AND NOT EXISTS (
		SELECT 1 FROM task_dispatches d JOIN tasks t ON t.id = d.task_id
		WHERE d.message_id = ? AND (d.status <> 'assigned' OR t.status NOT IN ('pending', 'running')
			OR EXISTS (SELECT 1 FROM task_dispatches newer WHERE newer.task_id = d.task_id AND newer.seq > d.seq)))`
	return a.tx(func(tx *sql.Tx) error {
		for _, id := range messageIDs {
			if err := updateItem(tx, sessionID, id, "notified_at = NULL, status = 'unread', read_at = NULL", retryable, id); err != nil {
				return err
			}
		}
		for _, id := range noticeIDs {
			if _, err := tx.ExecContext(bg, "UPDATE agent_notices SET notified_at = NULL WHERE id = ?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

// unmarkUnread offers tool-only announcements again, without rewinding past
// messages already read or the beginning of this turn's meeting news.
func (a *Agents) unmarkUnread(sessionID string, messageIDs []string, meetings map[string]int64) error {
	return a.tx(func(tx *sql.Tx) error {
		for _, id := range messageIDs {
			if err := updateItem(tx, sessionID, id, "notified_at = NULL", "status = 'unread'"); err != nil {
				return err
			}
		}
		for meetingID, before := range meetings {
			if _, err := tx.ExecContext(bg, `UPDATE meeting_members SET notified_id = MIN(notified_id, MAX(?,
				COALESCE((SELECT last_read_id FROM read_cursors WHERE instance_id = ? AND context_type = 'meeting' AND context_id = ?), 0)))
				WHERE meeting_id = ? AND member_id = ? AND mode = 'active' AND left_at IS NULL`,
				before, sessionID, meetingID, meetingID, sessionID); err != nil {
				return err
			}
		}
		return nil
	})
}

// readUnread returns the oldest count unread messages, marked read, and the unread count left.
func (a *Agents) readUnread(toID string, count int, now time.Time) ([]*message, int, error) {
	var messages []*message
	var remaining int
	err := a.tx(func(tx *sql.Tx) error {
		all, err := unread(tx, toID)
		if err != nil {
			return err
		}
		if len(all) > count {
			all = all[:count]
		}
		messages = all
		at := a.iso(now)
		for _, m := range messages {
			if err := updateItem(tx, toID, m.ID, "status = 'read', read_at = ?, notified_at = COALESCE(notified_at, ?)", "1", at, at); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(bg, "SELECT COUNT(*) FROM agent_inbox WHERE to_id = ? AND status = 'unread'", toID).Scan(&remaining)
	})
	return messages, remaining, err
}

// subscribeIdle adds a one-shot notifyWhenIdle subscription; repeating it restarts its lifetime.
func (a *Agents) subscribeIdle(subscriberID, targetID string, now time.Time) error {
	_, err := a.db().ExecContext(bg, "INSERT OR REPLACE INTO agent_idle_subscriptions (subscriber_id, target_id, created_at) VALUES (?, ?, ?)", subscriberID, targetID, a.iso(now))
	return err
}

// fireIdle: the target finished its turn ("idle") or went offline; every live
// subscriber gets a notice and all subscriptions on the target are dropped.
// Returns the notified subscribers.
func (a *Agents) fireIdle(targetID, event string, now time.Time) ([]string, error) {
	var subscribers []string
	err := a.tx(func(tx *sql.Tx) error {
		target, err := getSession(tx, targetID)
		if err != nil || target == nil {
			return err
		}
		since := now.Add(-ms(a.o.Contract.Hook.Timing.IdleSubscriptionTtlMs))
		rows, err := tx.QueryContext(bg, "SELECT subscriber_id FROM agent_idle_subscriptions WHERE target_id = ? AND created_at > ?", targetID, a.iso(since))
		if subscribers, err = store.Append(subscribers, rows, err, store.ScanString); err != nil {
			return err
		}
		text := fmt.Sprintf("%s (%s) finished its turn.", target.Name, target.ID)
		if event == "offline" {
			text = fmt.Sprintf("%s (%s) went offline.", target.Name, target.ID)
		}
		for _, s := range subscribers {
			if err := a.addNotice(tx, s, text, "", now); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(bg, "DELETE FROM agent_idle_subscriptions WHERE target_id = ?", targetID)
		return err
	})
	return subscribers, err
}

// expireMessages expires unread messages past expires_at and tells their
// senders; returns the notified senders and how many messages expired.
func (a *Agents) expireMessages(now time.Time) ([]string, int, error) {
	var senders []string
	var n int
	err := a.tx(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(bg, `
            SELECT m.id, m.from_id, m.to_id, m.text, s.name
            FROM agent_messages m JOIN agent_sessions s ON s.id = m.to_id
            WHERE m.status = 'unread' AND m.expires_at <= ?`, a.iso(now))
		type row struct{ id, from, to, text, toName string }
		list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
			var r row
			return r, rows.Scan(&r.id, &r.from, &r.to, &r.text, &r.toName)
		})
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, r := range list {
			if _, err := tx.ExecContext(bg, "UPDATE agent_messages SET status = 'expired' WHERE id = ?", r.id); err != nil {
				return err
			}
			text := fmt.Sprintf("Your message to %s (%s) expired unread: \"%s\"", r.toName, r.to, a.preview(r.text))
			if err := a.addNotice(tx, r.from, text, "", now); err != nil {
				return err
			}
			if !seen[r.from] {
				seen[r.from] = true
				senders = append(senders, r.from)
			}
		}
		// A broadcast's deliveries expire with it and tell nobody.
		expired, err := store.Affected(tx.ExecContext(bg, "UPDATE broadcast_deliveries SET status = 'expired' WHERE status = 'unread' AND broadcast_id IN (SELECT id FROM broadcasts WHERE expires_at <= ?)", a.iso(now)))
		n = len(list) + int(expired)
		return err
	})
	return senders, n, err
}

// bindToolUse records which session, and which sub-agent of it (agentID, "" for the
// conversation itself), is about to make the tool call toolUseID.
func (a *Agents) bindToolUse(toolUseID, sessionID, agentID string, now time.Time) error {
	_, err := a.db().ExecContext(bg, "INSERT OR REPLACE INTO tool_use_bindings (tool_use_id, session_id, agent_id, created_at) VALUES (?, ?, ?, ?)", toolUseID, sessionID, agentID, a.iso(now))
	return err
}

// preview is the first line of a message, cut to the contract's preview length
// (counted in UTF-16 code units like the TypeScript clients; a surrogate pair is never split).
func (a *Agents) preview(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSuffix(line, "\r")
	return protocol.CutUnits(line, a.o.Contract.Hook.Limits.PreviewChars)
}

// displayName is how notifications name a session: its name, its machine in
// parentheses when known, and its title in quotes when it has one.
func displayName(name, machine, title string) string {
	if machine != "" {
		name = fmt.Sprintf("%s (%s)", name, machine)
	}
	if title == "" {
		return name
	}
	return fmt.Sprintf("%s \"%s\"", name, title)
}
