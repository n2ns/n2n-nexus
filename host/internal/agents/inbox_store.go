package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/protocol"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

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
	// recipient (every direct message but an assignee's notice to its task's
	// owner; a broadcast delivered while listening or asking for a window reply).
	ExpectsReply, Wake bool
	RequestID          string
	ReplyInWindow      bool
	// Said is how the user said it, Turn the sentTurn of the sender as JSON, nil for none.
	Said *howSaid
	Turn *string
	// Assignment: the message is a task assignment, reported with report_task.
	Assignment bool
	// Report is the taskReport of a report from the assignee of a task, as JSON, nil for none.
	Report *string
}

// messageExtra is what only the programs of the user read of a message. window: it asks for an answer in the window.
type messageExtra struct {
	window bool
	said   *howSaid
	turn   *sentTurn
}

// jsonOrNull is v as JSON for a column, NULL for a nil v.
func jsonOrNull[T any](v *T) (sql.NullString, error) {
	if v == nil {
		return sql.NullString{}, nil
	}
	raw, err := json.Marshal(v)
	return sql.NullString{String: string(raw), Valid: true}, err
}

func (e messageExtra) columns() (said, turn sql.NullString, err error) {
	if said, err = jsonOrNull(e.said); err == nil {
		turn, err = jsonOrNull(e.turn)
	}
	return said, turn, err
}

type notice struct {
	ID   int64
	Text string
	// MeetingID is the meeting the notice comes from, "" for none.
	MeetingID string
	Data      api.NoticeData
	// Wakes: the notice may wake the session (not from a meeting it left or takes part in asynchronously).
	Wakes bool
}

// addMessage adds an unread direct message and returns its id; replyTo is
// the inbox item it answers, nil for none; wake false: it never wakes the
// recipient or holds its Stop. requestID is the one of send, "" for none.
func (a *conversationStore) addMessage(fromID, toID, text, requestID string, replyTo *message, expectsReply, wake bool, extra messageExtra, now time.Time) (string, error) {
	return a.insertMessage(a.db(), fromID, toID, text, requestID, replyTo, expectsReply, wake, extra, now, a.messageDeadline(now))
}

// requestedMessage is what send answered when the session sent a message with
// this requestID, with the recipient's name and status of now; nil when there is none.
func (a *conversationStore) requestedMessage(fromID, requestID string) (*sent, error) {
	var m sent
	err := a.db().QueryRowContext(bg, `SELECT m.id, s.id, s.name, COALESCE(r.status, 'offline')
		FROM agent_messages m JOIN agent_sessions s ON s.id = m.to_id
		LEFT JOIN session_runtime r ON r.id = s.id WHERE m.from_id = ? AND m.request_id = ?`, fromID, requestID).
		Scan(&m.MessageID, &m.To.ID, &m.To.Name, &m.To.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &m, err
}

func (a *conversationStore) messageDeadline(now time.Time) time.Time {
	return now.Add(ms(a.hook.Timing.MessageTtlMs))
}

func (a *conversationStore) insertMessage(q querier, fromID, toID, text, requestID string, replyTo *message, expectsReply, wake bool, extra messageExtra, now, expiresAt time.Time) (string, error) {
	said, turn, err := extra.columns()
	if err != nil {
		return "", err
	}
	var direct, broadcast *string
	if replyTo != nil {
		if replyTo.Kind == "broadcast" {
			broadcast = &replyTo.ID
		} else {
			direct = &replyTo.ID
		}
	}
	id := uuid.NewString()
	_, err = q.ExecContext(bg,
		"INSERT INTO agent_messages (id, from_id, to_id, text, reply_to, reply_to_broadcast, status, created_at, expires_at, expects_reply, wake, request_id, reply_in_window, said, turn) VALUES (?, ?, ?, ?, ?, ?, 'unread', ?, ?, ?, ?, ?, ?, ?, ?)",
		id, fromID, toID, text, direct, broadcast, store.ISO(now), store.ISO(expiresAt), expectsReply, wake, requestID, extra.window, said, turn)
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

// requestedBroadcast returns the original receipt or nil if the request is new.
func (a *conversationStore) requestedBroadcast(fromID, requestID string) (*broadcastReceipt, error) {
	var receipt broadcastReceipt
	var raw string
	err := a.db().QueryRowContext(bg, "SELECT id, recipients FROM broadcasts WHERE from_id = ? AND request_id = ?", fromID, requestID).Scan(&receipt.ID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &receipt.Recipients); err != nil {
		return nil, err
	}
	return &receipt, nil
}

// addBroadcast writes a broadcast and its delivery to each recipient in one
// transaction and returns its receipt. Only a window question or a delivery to a listening recipient wakes it.
func (a *conversationStore) addBroadcast(fromID string, to []*session, text string, project *string, requestID string, expectsReply bool, extra messageExtra, now time.Time) (*broadcastReceipt, error) {
	receipt := &broadcastReceipt{ID: uuid.NewString(), Recipients: make([]broadcastRecipient, len(to))}
	for i, s := range to {
		receipt.Recipients[i] = broadcastRecipient{ID: s.ID, Name: s.Name}
	}
	raw, err := json.Marshal(receipt.Recipients)
	if err != nil {
		return nil, err
	}
	said, turn, err := extra.columns()
	if err != nil {
		return nil, err
	}
	err = a.tx(func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(bg, "INSERT INTO broadcasts (id, from_id, text, project, expects_reply, created_at, expires_at, request_id, recipients, said, turn) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			receipt.ID, fromID, text, project, expectsReply, store.ISO(now), store.ISO(now.Add(ms(a.hook.Timing.MessageTtlMs))), requestID, string(raw), said, turn); err != nil {
			return err
		}
		for _, s := range to {
			inline := extra.window && slices.Contains(a.hook.Clients, s.Client)
			if _, err := tx.ExecContext(bg, "INSERT INTO broadcast_deliveries (broadcast_id, to_id, status, wake, reply_in_window) VALUES (?, ?, 'unread', ?, ?)", receipt.ID, s.ID, s.Status == "listening" || inline, inline); err != nil {
				return err
			}
		}
		return nil
	})
	return receipt, err
}

const messageSelect = `
    SELECT m.kind, m.id, m.from_id, s.name AS from_name, s.title AS from_title, s.hostname, s.platform, s.environment, s.label, m.to_id, m.text,
           m.reply_to, m.reply_kind, m.scope, m.status, m.created_at, m.expires_at, m.notified_at, m.read_at, m.expects_reply, m.wake,
           EXISTS (SELECT 1 FROM task_dispatches d WHERE d.message_id = m.id) AS assignment, m.report,m.request_id,m.reply_in_window,m.said,m.turn
    FROM agent_inbox m JOIN agent_sessions s ON s.id = m.from_id`

func queryMessages(q querier, query string, args ...any) ([]*message, error) {
	rows, err := q.QueryContext(bg, query, args...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (*message, error) {
		var m message
		var from session
		var words sql.NullString
		err := rows.Scan(&m.Kind, &m.ID, &m.FromID, &m.FromName, &m.FromTitle, &from.Hostname, &from.Platform, &from.Environment, &from.Label, &m.ToID, &m.Text,
			&m.ReplyTo, &m.ReplyKind, &m.Scope, &m.Status, &m.CreatedAt, &m.ExpiresAt, &m.NotifiedAt, &m.ReadAt, &m.ExpectsReply, &m.Wake, &m.Assignment, &m.Report, &m.RequestID, &m.ReplyInWindow, &words, &m.Turn)
		if err == nil && words.Valid {
			err = json.Unmarshal([]byte(words.String), &m.Said)
		}
		m.FromMachine = from.machineName()
		return &m, err
	})
}

// getMessage returns the inbox item id of session toID, nil when there is none.
func (a *conversationStore) getMessage(id, toID string) (*message, error) {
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
func (a *conversationStore) pendingNotices(sessionID string) ([]notice, error) {
	rows, err := a.db().QueryContext(bg, `SELECT n.id, n.text, COALESCE(n.meeting_id, ''), n.data, COALESCE(mm.mode, 'active') = 'active' AND mm.left_at IS NULL
		FROM agent_notices n LEFT JOIN meeting_members mm ON mm.meeting_id = n.meeting_id AND mm.member_id = n.session_id
		WHERE n.session_id = ? AND n.notified_at IS NULL ORDER BY n.id`, sessionID)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (notice, error) {
		var n notice
		var data sql.NullString
		if err := rows.Scan(&n.ID, &n.Text, &n.MeetingID, &data, &n.Wakes); err != nil {
			return n, err
		}
		n.Data.MeetingID = n.MeetingID
		if !data.Valid {
			return n, nil
		}
		err := json.Unmarshal([]byte(data.String), &n.Data)
		n.Wakes = n.Wakes && !n.Data.Quiet
		return n, err
	})
}

// addNotice adds a notice for a session; data says what text is about, with the meeting it comes from, "" for none.
func (a *conversationStore) addNotice(q querier, sessionID, text string, data api.NoticeData, now time.Time) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(bg, "INSERT INTO agent_notices (session_id, text, created_at, meeting_id, data) VALUES (?, ?, ?, ?, ?)",
		sessionID, text, store.ISO(now), sql.NullString{String: data.MeetingID, Valid: data.MeetingID != ""}, string(raw))
	return err
}

// unmarkNotified marks messages and notices as not notified again (a wake
// whose delivery failed); the messages it showed whole are unread again.
func (a *conversationStore) unmarkNotified(sessionID string, messageIDs []string, noticeIDs []int64) error {
	// A failed wake can arrive after the owner revoked its assignment or the
	// assignee reported it. Only put a still-actionable assignment back.
	const retryable = `status IN ('unread', 'read') AND NOT EXISTS (
		SELECT 1 FROM task_dispatches d JOIN tasks t ON t.id = d.task_id
		WHERE d.message_id = ? AND (d.status <> 'assigned' OR t.status NOT IN ('pending', 'running')
			OR NOT (` + taskdispatch.Current + `)))`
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
func (a *conversationStore) unmarkUnread(sessionID string, messageIDs []string, meetings map[string]int64) error {
	return a.tx(func(tx *sql.Tx) error {
		for _, id := range messageIDs {
			if err := updateItem(tx, sessionID, id, "notified_at = NULL", "status = 'unread'"); err != nil {
				return err
			}
		}
		for meetingID, before := range meetings {
			if _, err := tx.ExecContext(bg, `UPDATE meeting_members SET notified_id = MIN(notified_id, MAX(?,
				COALESCE((SELECT last_read_id FROM current_read_cursors WHERE instance_id = ? AND context_type = 'meeting' AND context_id = ?), 0)))
				WHERE meeting_id = ? AND member_id = ? AND mode = 'active' AND left_at IS NULL`,
				before, sessionID, meetingID, meetingID, sessionID); err != nil {
				return err
			}
		}
		return nil
	})
}

// readUnread returns the oldest count unread messages, marked read, and the unread count left.
// also, unless nil, runs with them in the same transaction.
func (a *conversationStore) readUnread(toID string, count int, now time.Time, deferred func(*message) bool, also func(*sql.Tx, []*message) error) ([]*message, int, error) {
	var messages []*message
	var remaining int
	err := a.tx(func(tx *sql.Tx) error {
		all, err := unread(tx, toID)
		if err != nil {
			return err
		}
		all = slices.DeleteFunc(all, deferred)
		if len(all) > count {
			remaining = len(all) - count
			all = all[:count]
		}
		messages = all
		if also != nil {
			if err := also(tx, messages); err != nil {
				return err
			}
		}
		at := store.ISO(now)
		for _, m := range messages {
			if err := updateItem(tx, toID, m.ID, "status = 'read', read_at = ?, notified_at = COALESCE(notified_at, ?)", "1", at, at); err != nil {
				return err
			}
		}
		return nil
	})
	return messages, remaining, err
}

// expireMessages expires unread messages past expires_at and tells their
// senders; returns the notified senders and how many messages expired.
func (a *conversationStore) expireMessages(now time.Time) ([]string, int, error) {
	var senders []string
	var n int
	err := a.tx(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(bg, `
            SELECT m.id, m.from_id, m.to_id, m.text, s.name, m.wake
            FROM agent_messages m JOIN agent_sessions s ON s.id = m.to_id
            WHERE m.status = 'unread' AND m.expires_at <= ?`, store.ISO(now))
		type row struct {
			id, from, to, text, toName string
			wake                       bool
		}
		list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
			var r row
			return r, rows.Scan(&r.id, &r.from, &r.to, &r.text, &r.toName, &r.wake)
		})
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, r := range list {
			if _, err := tx.ExecContext(bg, "UPDATE agent_messages SET status = 'expired' WHERE id = ?", r.id); err != nil {
				return err
			}
			// A notice that never wakes its recipient expires as a broadcast does, telling nobody.
			if !r.wake {
				continue
			}
			text := fmt.Sprintf("Your message to %s (%s) expired unread: \"%s\"", r.toName, r.to, a.preview(r.text))
			data := api.NoticeData{Type: api.NoticeMessageExpired, MessageID: r.id, Session: r.to, Name: r.toName}
			if err := a.addNotice(tx, r.from, text, data, now); err != nil {
				return err
			}
			if !seen[r.from] {
				seen[r.from] = true
				senders = append(senders, r.from)
			}
		}
		// A broadcast's deliveries expire with it and tell nobody.
		expired, err := store.Affected(tx.ExecContext(bg, "UPDATE broadcast_deliveries SET status = 'expired' WHERE status = 'unread' AND broadcast_id IN (SELECT id FROM broadcasts WHERE expires_at <= ?)", store.ISO(now)))
		n = len(list) + int(expired)
		return err
	})
	return senders, n, err
}

// preview is the first line of a message, cut to the contract's preview length
// (counted in UTF-16 code units like the TypeScript clients; a surrogate pair is never split).
func (a *conversationStore) preview(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSuffix(line, "\r")
	return protocol.CutUnits(line, a.hook.Limits.PreviewChars)
}
