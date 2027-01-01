package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

type session struct {
	ID, Client, Name, Note, Cwd, Status string
	// Title is the conversation's title, for display only; TitleSource is
	// "client" (from the hooks), "self" (set_profile) or "" (none).
	Title, TitleSource string
	machine
	// Label is a short machine name the session set itself, shown in place of Hostname.
	Label                   string
	CreatedAt, LastActiveAt string
	// StaleFrom is the status before expiry, or "" if not expired. Only an
	// expired idle session may resume through BackgroundWait; SessionEnd clears it.
	StaleFrom  string
	HasRuntime bool
	RetainedAt string
	// Gone: it said that it does not come back (the leaves of its SessionEnd). Any later activity clears it.
	Gone      bool
	TasksOnly bool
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

const sessionColumns = "id, client, name, note, cwd, status, created_at, last_active_at, title, title_source, hostname, platform, environment, utc_offset, label, stale_from, has_runtime, retained_at, gone, tasks_only"

func scanSession(row interface{ Scan(...any) error }) (*session, error) {
	var s session
	if err := row.Scan(&s.ID, &s.Client, &s.Name, &s.Note, &s.Cwd, &s.Status, &s.CreatedAt, &s.LastActiveAt, &s.Title, &s.TitleSource, &s.Hostname, &s.Platform, &s.Environment, &s.UTCOffset, &s.Label, &s.StaleFrom, &s.HasRuntime, &s.RetainedAt, &s.Gone, &s.TasksOnly); err != nil {
		return nil, err
	}
	return &s, nil
}

func querySessions(q querier, query string, args ...any) ([]*session, error) {
	rows, err := q.QueryContext(bg, query, args...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (*session, error) { return scanSession(rows) })
}

// getSession returns the session, or nil when there is none.
func getSession(q querier, id string) (*session, error) {
	s, err := scanSession(q.QueryRowContext(bg, "SELECT "+sessionColumns+" FROM session_states WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

// nameTaken: whether a session other than exceptID that is not offline uses name.
func nameTaken(q querier, name, exceptID string) (bool, error) {
	return store.Exists(q.QueryRowContext(bg, "SELECT 1 FROM session_states WHERE name = ? AND id != ? AND status != 'offline' LIMIT 1", name, exceptID))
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
func (a *conversationStore) touch(id, client, cwd string, m *machine, tasksOnly *bool, now time.Time) error {
	return a.tx(func(tx *sql.Tx) error {
		at := store.ISO(now)
		existing, err := getSession(tx, id)
		if err != nil {
			return err
		}
		if existing != nil {
			if tasksOnly != nil && existing.TasksOnly != *tasksOnly {
				if _, err = tx.ExecContext(bg, "UPDATE agent_sessions SET tasks_only = ? WHERE id = ?", *tasksOnly, id); err != nil {
					return err
				}
			}
			if m != nil && existing.machine != *m {
				if _, err = tx.ExecContext(bg, "UPDATE agent_sessions SET hostname = ?, platform = ?, environment = ?, utc_offset = ? WHERE id = ?", m.Hostname, m.Platform, m.Environment, m.UTCOffset, id); err != nil {
					return err
				}
			}
			return refreshActivity(tx, existing, now)
		}
		name, err := autoName(tx, id, client, cwd)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(bg,
			"INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, environment, utc_offset, tasks_only) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, client, name, cwd, at, retentionHour(now), m.Hostname, m.Platform, m.Environment, m.UTCOffset, tasksOnly != nil && *tasksOnly)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(bg, "INSERT INTO session_runtime (id, status, last_active_at) VALUES (?, 'idle', ?)", id, at)
		return err
	})
}

// setCwd records the directory the conversation goes on in. Its name stays: others address it by that.
func (a *conversationStore) setCwd(id, cwd string) error {
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET cwd = ? WHERE id = ? AND cwd != ?", cwd, id, cwd)
	return err
}

// Only cleanup needs a durable retention boundary. Round up so a restart
// cannot expire a profile early. Live ordering and expiry use the exact clock.
func retentionHour(now time.Time) string {
	return store.ISO(now.Truncate(time.Hour).Add(time.Hour))
}

func refreshActivity(tx *sql.Tx, s *session, now time.Time) error {
	if s.Gone {
		if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET gone = 0 WHERE id = ?", s.ID); err != nil {
			return err
		}
	}
	if until := retentionHour(now); until > s.RetainedAt {
		if _, err := tx.ExecContext(bg, "UPDATE agent_sessions SET retained_at = ? WHERE id = ?", until, s.ID); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(bg, `INSERT INTO session_runtime (id, last_active_at) VALUES (?, ?)
		ON CONFLICT(id) DO UPDATE SET last_active_at = excluded.last_active_at`, s.ID, store.ISO(now))
	return err
}

func (a *conversationStore) refresh(s *session, now time.Time) error {
	return a.tx(func(tx *sql.Tx) error { return refreshActivity(tx, s, now) })
}

// setStatus sets the status. A session coming back from offline whose name
// another non-offline session took meanwhile (with set_profile) gets its own name again.
func (a *conversationStore) setStatus(id, status string) error {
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
		_, err = tx.ExecContext(bg, `INSERT INTO session_runtime (id, status, last_active_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET status = excluded.status, stale_from = ''`, id, status, current.LastActiveAt)
		return err
	})
}

// setStatusIf sets the status only while it is still expected.
func (a *conversationStore) setStatusIf(id, expected, status string) error {
	_, err := a.db().ExecContext(bg, "UPDATE session_runtime SET status = ? WHERE id = ? AND status = ?", status, id, expected)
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
func (a *conversationStore) setClientTitle(id, title string) error {
	title = oneLine(title)
	if r := []rune(title); len(r) > a.hook.Limits.MaxTitleChars {
		title = string(r[:a.hook.Limits.MaxTitleChars])
	}
	if title == "" {
		return nil
	}
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET title = ?, title_source = 'client' WHERE id = ? AND title_source != 'self' AND title != ?", title, id, title)
	return err
}

// setClientTitleOnce stores the client's title, cut as setClientTitle does, only
// while the session has none: neither an earlier one from the client nor its own.
func (a *conversationStore) setClientTitleOnce(id, title string) error {
	title = oneLine(title)
	if r := []rune(title); len(r) > a.hook.Limits.MaxTitleChars {
		title = string(r[:a.hook.Limits.MaxTitleChars])
	}
	if title == "" {
		return nil
	}
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET title = ?, title_source = 'client' WHERE id = ? AND title_source = ''", title, id)
	return err
}

// updateProfile sets name, note, title and/or label; a name another non-offline session uses is the caller's error.
// A non-empty title is the session's own (the client's no longer replaces it); "" clears it and lets the client's apply again.
func (a *conversationStore) updateProfile(id string, name, note, title, label *string) (*session, error) {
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

// knownSession is the session with this id in any status, or nil when there is
// none or it said that it does not come back.
func (a *conversationStore) knownSession(id string) (*session, error) {
	s, err := getSession(a.db(), id)
	if err != nil || s == nil || s.Gone {
		return nil, err
	}
	return s, nil
}

// sessionsOf returns every session of these clients that can come back, in any status.
func (a *conversationStore) sessionsOf(clients []string) ([]*session, error) {
	names, _ := json.Marshal(clients)
	return querySessions(a.db(), "SELECT "+sessionColumns+" FROM session_states WHERE gone = 0 AND client IN (SELECT value FROM json_each(?)) ORDER BY id", string(names))
}

// noRecipient is the refusal of a recipient that findRecipient did not find: 410
// for a session id, which tells a program that the session was never here or does
// not come back. A name (it has no colon) can belong to one that is only offline.
func noRecipient(to, message string) error {
	if strings.Contains(to, ":") {
		return api.Gone(message)
	}
	return api.Errorf("%s", message)
}

// findRecipient: a known session by exact id (any status), else a non-offline session by name.
func (a *conversationStore) findRecipient(to string) (*session, error) {
	s, err := a.knownSession(to)
	if err != nil || s != nil {
		return s, err
	}
	list, err := querySessions(a.db(), "SELECT "+sessionColumns+" FROM session_states WHERE name = ? AND status != 'offline' ORDER BY last_active_at DESC LIMIT 1", to)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// SessionExpiry lets meeting reads use the same presence rules as health and
// hook expiry. Take the snapshot before acquiring the store connection.
func (a *Agents) SessionExpiry() store.SessionExpiry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionExpiry(a.o.Clock.Now())
}

func (a *Agents) sessionExpiry(now time.Time) store.SessionExpiry {
	e := store.SessionExpiry{StaleBefore: store.ISO(now.Add(-ms(a.o.Contract.Hook.Timing.StaleSessionMs)))}
	for id, deadline := range a.disconnected {
		if !now.Before(deadline) {
			if client, _, _ := strings.Cut(id, ":"); a.isDirect(client) {
				e.Expired = append(e.Expired, id) // its link carried every event: it is gone in a turn too
			} else {
				e.Disconnected = append(e.Disconnected, id)
			}
		}
	}
	for id, m := range a.monitors {
		if m.timer == nil {
			continue
		}
		// A read may precede the heartbeat timer callback.
		if !now.Before(m.until) {
			e.Expired = append(e.Expired, id)
		} else if !m.postTurnWait && (!m.shared || a.runsCommand(id)) {
			// A live process protects a long silent turn, but not an idle session.
			e.Protected = append(e.Protected, id)
		}
	}
	return e
}

func (a *Agents) expireStale(now time.Time) ([]string, error) {
	if err := a.expireMonitors(now); err != nil {
		return nil, err
	}
	where, args := a.sessionExpiry(now).Condition()
	checkSubscriptions := !a.started.IsZero() && now.Sub(a.started) >= ms(a.o.Contract.Hook.Timing.StaleSessionMs)
	var ids, missing []string
	err := a.storage.tx(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(bg, "SELECT id FROM session_runtime WHERE "+where, args...)
		if ids, err = store.Append(ids, rows, err, store.ScanString); err != nil {
			return err
		}
		// A silent target from before restart has no runtime row to expire.
		if checkSubscriptions {
			rows, err = tx.QueryContext(bg, `SELECT DISTINCT target_id FROM agent_idle_subscriptions
				WHERE created_at <= ? AND NOT EXISTS (SELECT 1 FROM session_runtime WHERE id = target_id)`, store.ISO(a.started))
			if missing, err = store.Append(missing, rows, err, store.ScanString); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(bg, "UPDATE session_runtime SET stale_from = status, status = 'offline' WHERE "+where, args...)
		return err
	})
	if err == nil {
		// Hook-driven expiry and scheduled cleanup share the same turn boundary.
		// Keep the prompt ID so a silent turn can still report its own interrupt.
		for _, id := range ids {
			a.forgetMonitor(id)
			if err := a.delivery.clearInterruption(id); err != nil {
				return nil, err
			}
			a.approvals.dropApprovals(id)
		}
		if checkSubscriptions {
			for _, id := range missing {
				subscribers, err := a.storage.fireIdleThrough(id, "offline", now, a.started)
				if err != nil {
					return nil, err
				}
				a.waiters.wake(subscribers...)
			}
			if err := a.approvals.dropLostQuestions(); err != nil {
				return nil, err
			}
			a.started = time.Time{}
		}
		for id, deadline := range a.disconnected {
			if !now.Before(deadline) {
				delete(a.disconnected, id)
			}
		}
	}
	return ids, err
}

// listPeers: other sessions that are not offline, most recent first.
func (a *conversationStore) listPeers(selfID string) ([]*session, error) {
	return querySessions(a.db(), "SELECT "+sessionColumns+" FROM session_states WHERE id != ? AND status != 'offline' ORDER BY last_active_at DESC", selfID)
}

// openTasks returns, per assignee, the tasks whose current dispatch is assigned,
// accepted or blocked and that are pending or running and not past their deadline, oldest first.
func (a *conversationStore) openTasks(now time.Time) (map[string][]openTask, error) {
	rows, err := a.db().QueryContext(bg, `SELECT d.assignee_id, t.id,
		CASE WHEN json_valid(t.metadata) THEN COALESCE(json_extract(t.metadata, '$.title'), '') ELSE '' END
		FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.status IN ('assigned', 'accepted', 'blocked') AND t.status IN ('pending', 'running')
			AND COALESCE(`+taskdispatch.Deadline+` > ?, 1)
		ORDER BY t.created_at, t.id`, now.UnixMilli())
	type row struct {
		assignee string
		task     openTask
	}
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
		var r row
		return r, rows.Scan(&r.assignee, &r.task.TaskID, &r.task.Title)
	})
	if err != nil {
		return nil, err
	}
	open := map[string][]openTask{}
	for _, r := range list {
		open[r.assignee] = append(open[r.assignee], r.task)
	}
	return open, nil
}

// holdsTaskFrom: assigneeID has a task from ownerID that it has not finished (a
// current dispatch as openTasks lists it).
func (a *conversationStore) holdsTaskFrom(assigneeID, ownerID string, now time.Time) (bool, error) {
	var held bool
	err := a.db().QueryRowContext(bg, `SELECT EXISTS (SELECT 1 FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.assignee_id = ? AND d.owner_id = ? AND d.status IN ('assigned', 'accepted', 'blocked')
			AND t.status IN ('pending', 'running') AND COALESCE(`+taskdispatch.Deadline+` > ?, 1))`,
		assigneeID, ownerID, now.UnixMilli()).Scan(&held)
	return held, err
}

// bindToolUse records which session, and which sub-agent of it (agentID, "" for the
// conversation itself), is about to make the tool call toolUseID.
func (a *conversationStore) bindToolUse(toolUseID, sessionID, agentID string, now time.Time) error {
	_, err := a.db().ExecContext(bg, "INSERT OR REPLACE INTO tool_use_bindings (tool_use_id, session_id, agent_id, created_at) VALUES (?, ?, ?, ?)", toolUseID, sessionID, agentID, store.ISO(now))
	return err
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
