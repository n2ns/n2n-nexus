package core

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"nexus/host/internal/api"
	"nexus/host/internal/cursors"
	"nexus/host/internal/store"
)

// ---------------------------------------------------------------------------
// identity

// subagentError refuses a chat or meeting call a sub-agent makes (tool name).
const subagentError = "%s cannot be called by a sub-agent: chat and meetings belong to the conversation that started you. A sub-agent can read the history with read_messages (latest or afterId); leave the rest to that conversation and go on with your task."

// identity resolves who a chat or meeting call of tool acts as. A sub-agent's
// call is refused: it shares its conversation's session, and these tools act as
// the conversation. A call that names neither a conversation nor an instance is
// refused: every such caller would act as one shared identity ("unknown"), with
// one membership and one read cursor. Call it outside c.tx: the resolver uses
// the store, which has one connection.
func (c *Core) identity(call api.Call, tool string) (api.Identity, error) {
	id, err := c.d.Identities.Identity(call)
	if err != nil {
		return id, err
	}
	// Posting, reading unread, stances and membership are the conversation's own.
	if id.Subagent {
		return id, api.Errorf(subagentError, tool)
	}
	if id.Kind == api.IdentityInstance && call.InstanceID == "" {
		hint := "."
		if tool == "read_messages" {
			hint = "; history reads (latest or afterId) need none."
		}
		return id, api.Errorf("%s needs the instanceId field of the POST /api/tools/call body (the n2n-nexus MCP adapter sends it automatically) to tell who calls%s", tool, hint)
	}
	return id, nil
}

// ---------------------------------------------------------------------------
// send_message

type sendMessageArgs struct {
	AgendaTitle string `json:"agendaTitle"`
	AgendaID    int64  `json:"agendaId"`
	Message     string `json:"message"`
	Category    string `json:"category"`
	MeetingID   string `json:"meetingId"`
	// Draft publishes the message as the meeting's current draft (a PROPOSAL).
	Draft bool `json:"draft"`
	// Global posts to the global chat even while a meeting is active.
	Global bool `json:"global"`
}

func (c *Core) sendMessage(call api.Call, a sendMessageArgs) (any, error) {
	// Who calls comes first: a sub-agent is told so, not what is wrong with its arguments.
	id, err := c.identity(call, "send_message")
	if err != nil {
		return nil, err
	}
	if a.AgendaTitle != "" || a.AgendaID != 0 {
		if a.MeetingID == "" || a.AgendaID != 0 && (!a.Draft || a.AgendaTitle != "") {
			return nil, api.Errorf("Use meetingId with agendaTitle for a new item or agendaId with draft for a revision.")
		}
		if a.AgendaTitle != "" {
			a.AgendaTitle = strings.TrimSpace(a.AgendaTitle)
			if a.AgendaTitle == "" {
				return nil, api.Errorf("An agenda title cannot be blank.")
			}
		}
	}
	if a.Global && (a.MeetingID != "" || a.Draft) {
		return nil, api.Errorf("global posts to the global chat: leave out meetingId and draft, or global.")
	}
	if a.Draft {
		if a.Category != "" && a.Category != "PROPOSAL" {
			return nil, api.Errorf("A draft is a PROPOSAL; leave category out or set it to PROPOSAL, not %s.", a.Category)
		}
		a.Category = "PROPOSAL"
	}
	var result map[string]any
	dispatch, err := c.d.Confirms.Confirming(call, id, func(read api.MarkRead) error {
		return c.tx(call, func(tx *sql.Tx) (err error) {
			if a.MeetingID == "" && !a.Global {
				if a.MeetingID, err = defaultMeetingID(tx); err != nil {
					return err
				}
			}
			switch {
			case a.MeetingID != "":
				result, err = c.postToMeeting(tx, id, a, read)
			case a.Draft:
				err = api.Errorf("A draft is published to a meeting: give meetingId, or start one; no meeting is active.")
			default:
				result, err = c.postToGlobalChat(tx, id, a)
			}
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	if a.MeetingID != "" && result["ok"] == true {
		c.d.Meetings.MeetingUpdated(a.MeetingID)
	}
	return confirmable(result, dispatch), nil
}

// confirmable adds what the calling program confirms (api.Confirmer) to a result, unless it is "".
func confirmable(result map[string]any, dispatch string) map[string]any {
	if dispatch != "" {
		result["dispatchId"] = dispatch
	}
	return result
}

// postToMeeting adds the message to the active meeting a.MeetingID, as its draft
// when a.Draft, or refuses it when id has not read what others wrote there.
func (c *Core) postToMeeting(tx *sql.Tx, id api.Identity, a sendMessageArgs, read api.MarkRead) (map[string]any, error) {
	m, err := loadMeeting(tx, a.MeetingID)
	if err != nil {
		return nil, err
	}
	if m.status != "active" {
		return nil, api.Errorf("Meeting '%s' is %s, cannot add messages.", a.MeetingID, m.status)
	}
	u, err := loadUnread(tx, a.MeetingID, id.ID)
	if err != nil {
		return nil, err
	}
	text := a.Message
	if len(u.messages) > 0 {
		// A draft or a DECISION becomes a decision's text: it is never let through unread.
		final := a.Draft || a.Category == "DECISION"
		if !u.refused || final {
			return c.refusePost(tx, id, u, final, read)
		}
		text += "\n\n" + fmt.Sprintf(c.d.Contract.Hook.Texts.SentWithUnread, u.span())
	}
	if u.refused {
		if err := c.setSendRefused(tx, u, false); err != nil {
			return nil, err
		}
	}
	messageID, err := c.addMeetingMessage(tx, a.MeetingID, id.ID, text, a.Category)
	if err != nil {
		return nil, err
	}
	if err := recordAgenda(tx, a, messageID); err != nil {
		return nil, err
	}
	result := map[string]any{"ok": true, "sentTo": "meeting", "meetingId": a.MeetingID, "messageId": messageID,
		"identity": id.Kind, "message": fmt.Sprintf("Message sent to meeting %s.", a.MeetingID)}
	if !a.Draft {
		return result, nil
	}
	var row int64
	if err := tx.QueryRow(`SELECT id FROM meeting_messages WHERE meeting_id = ? AND seq = ?`, a.MeetingID, messageID).Scan(&row); err != nil {
		return nil, err
	}
	result["currentProposalId"] = messageID
	return result, publishDraft(tx, a.MeetingID, row)
}

// refusePost is the result of a message refused for the unread messages u, which
// it attaches; final: a draft or a DECISION, which needs everything read.
func (c *Core) refusePost(tx *sql.Tx, id api.Identity, u unread, final bool, read api.MarkRead) (map[string]any, error) {
	attached, note, err := c.attach(tx, u, read)
	if err != nil {
		return nil, err
	}
	next := " Your next send_message to this meeting goes through even if more arrive, with a note of what was unread; a draft or a DECISION is posted only once everything is read."
	if final {
		next = " A draft or a DECISION is posted only once everything is read."
	}
	return map[string]any{"ok": false, "refused": true, "sentTo": "meeting", "meetingId": u.meetingID, "identity": id.Kind, "unread": attached,
		"message": "Not sent: " + unreadNote(u) + " Take them into account and post again only if you still have something to add; do not resend the same text." + next + note}, c.setSendRefused(tx, u, true)
}

func (c *Core) postToGlobalChat(tx *sql.Tx, id api.Identity, a sendMessageArgs) (map[string]any, error) {
	res, err := tx.Exec(`INSERT INTO global_messages (sender, text, category, timestamp, sender_name, sender_machine)
		VALUES (?, ?, ?, ?, `+snapshotName+`, `+snapshotMachine+`)`,
		id.ID, a.Message, nullString(a.Category), c.now(), id.ID, id.ID)
	if err != nil {
		return nil, err
	}
	messageID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "sentTo": "global", "messageId": messageID, "identity": id.Kind,
		"message": "Message sent to global chat."}, nil
}

// addMeetingMessage appends to an active meeting, adds the sender to its
// participants and records a DECISION message as a decision; it returns the
// message's number in the meeting. A message of the user's seat names its
// sender as the seat, held by the session.
func (c *Core) addMeetingMessage(tx *sql.Tx, meetingID, from, text, category string) (int64, error) {
	var status, participantsJSON string
	var seat sql.NullString
	err := tx.QueryRow(`SELECT status, participants, seat_member_id FROM meetings WHERE id = ?`, meetingID).Scan(&status, &participantsJSON, &seat)
	if err == sql.ErrNoRows {
		return 0, notFoundMeeting(meetingID)
	}
	if err != nil {
		return 0, err
	}
	if status != "active" {
		return 0, api.Errorf("Meeting '%s' is %s, cannot add messages.", meetingID, status)
	}
	now := c.now()
	var seq int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM meeting_messages WHERE meeting_id = ?`, meetingID).Scan(&seq); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO meeting_messages (meeting_id, seq, sender, text, category, timestamp, sender_name, sender_machine)
		VALUES (?, ?, ?, ?, ?, ?, CASE WHEN ? THEN printf(?, `+snapshotName+`) ELSE `+snapshotName+` END, `+snapshotMachine+`)`,
		meetingID, seq, from, text, nullString(category), now, seat.String == from, c.d.Contract.Hook.Texts.SeatSender, from, from, from); err != nil {
		return 0, err
	}
	var participants []string
	if err := json.Unmarshal([]byte(participantsJSON), &participants); err != nil {
		return 0, err
	}
	// The host's own messages do not make it a participant.
	known := from == consensusSender
	for _, p := range participants {
		known = known || p == from
	}
	if !known {
		raw, _ := json.Marshal(append(participants, from))
		if _, err := tx.Exec(`UPDATE meetings SET participants = ? WHERE id = ?`, string(raw), meetingID); err != nil {
			return 0, err
		}
	}
	if category == "DECISION" {
		if _, err := tx.Exec(`INSERT INTO decisions (meeting_id, content, timestamp) VALUES (?, ?, ?)`, meetingID, text, now); err != nil {
			return 0, err
		}
	}
	return seq, nil
}

// ---------------------------------------------------------------------------
// read_messages

type readMessagesArgs struct {
	Count     int    `json:"count"`
	MeetingID string `json:"meetingId"`
	Latest    bool   `json:"latest"`
	AfterID   *int64 `json:"afterId"`
}

// machineSQL is a session's machine as shown, "<label or hostname> ·
// <platform>[ <environment>]", for the agent_sessions row aliased s; the
// platform is shown as api.Platforms names it.
var machineSQL = `CASE WHEN s.label != '' THEN s.label ELSE s.hostname END || ' · ' ||
	` + platformSQL() + ` ||
	CASE WHEN s.environment != '' THEN ' ' || s.environment ELSE '' END`

// platformSQL is CASE s.platform WHEN '<platform>' THEN '<shown>' ... END.
func platformSQL() string {
	var b strings.Builder
	b.WriteString("CASE s.platform")
	for _, p := range slices.Sorted(maps.Keys(api.Platforms)) {
		fmt.Fprintf(&b, " WHEN '%s' THEN '%s'", p, api.Platforms[p])
	}
	b.WriteString(" END")
	return b.String()
}

// Snapshots of a session (its id the argument), NULL for an adapter instance:
// what a row shows of who wrote it, kept after the session is deleted.
var (
	snapshotName    = `(SELECT s.name FROM agent_sessions s WHERE s.id = ?)`
	snapshotTitle   = `(SELECT s.title FROM agent_sessions s WHERE s.id = ?)`
	snapshotMachine = `(SELECT ` + machineSQL + ` FROM agent_sessions s WHERE s.id = ?)`
)

// chatMessage is a global or meeting message. ID is its number: the global
// chat id, or its number in the meeting; row is the table id, which orders
// messages and keeps read cursors. SenderName and SenderMachine are the
// sending session's name and machine when it wrote the message, null for an
// instance; SenderBackfilled says they were filled in later, when the
// database was upgraded, from the session as it was then. Category is null
// when none was given.
type chatMessage struct {
	row              int64
	ID               int64   `json:"id"`
	From             string  `json:"from"`
	SenderName       *string `json:"senderName"`
	SenderMachine    *string `json:"senderMachine"`
	SenderBackfilled bool    `json:"senderBackfilled"`
	Text             string  `json:"text"`
	Category         *string `json:"category"`
	Timestamp        string  `json:"timestamp"`
}

// firstGlobalReadNote is returned by the first unread read of global chat as a session.
const firstGlobalReadNote = "First read of global chat as this session: unread messages are counted from now on. Use latest or afterId to see earlier messages."

// messageSource is the table and filter of one read_messages context.
type messageSource struct {
	contextType, contextID string
	table                  string
	// number is the column of the message number shown as id.
	number string
	// where filters the context ("" for global chat); args are its arguments.
	where string
	args  []any
}

func sourceOf(meetingID string) messageSource {
	if meetingID == "" {
		return messageSource{contextType: "global", contextID: "global", table: "global_messages", number: "m.id"}
	}
	return messageSource{contextType: "meeting", contextID: meetingID, table: "meeting_messages", number: "m.seq",
		where: "m.meeting_id = ? AND ", args: []any{meetingID}}
}

// query selects the context's messages matching cond (with its arguments appended).
func (s messageSource) query(tx *sql.Tx, cond, tail string, args ...any) ([]chatMessage, error) {
	rows, err := tx.Query(`SELECT m.id, `+s.number+`, m.sender, m.text, m.category, m.timestamp, m.sender_name, m.sender_machine, m.snapshot_backfilled
		FROM `+s.table+` m
		WHERE `+s.where+cond+` `+tail, append(append([]any{}, s.args...), args...)...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (chatMessage, error) {
		var m chatMessage
		var category, name, machine sql.NullString
		err := rows.Scan(&m.row, &m.ID, &m.From, &m.Text, &category, &m.Timestamp, &name, &machine, &m.SenderBackfilled)
		m.Timestamp = store.Local(m.Timestamp)
		m.Category, m.SenderName, m.SenderMachine = nullable(category), nullable(name), nullable(machine)
		return m, err
	})
}

// unread skips messages already read above a suspended meeting backlog.
func (s messageSource) unread(tx *sql.Tx, last int64, reader string, limit int) ([]chatMessage, error) {
	cond, args := "m.id > ? AND m.sender != ?", []any{last, reader}
	if s.contextType == "meeting" {
		cond += " AND " + cursors.OutsideReadRanges
		args = append(args, reader)
	}
	tail := "ORDER BY m.id"
	if limit > 0 {
		tail += " LIMIT ?"
		args = append(args, limit)
	}
	return s.query(tx, cond, tail, args...)
}

// maxID is the table id of the context's newest message, or 0.
func (s messageSource) maxID(tx *sql.Tx) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT COALESCE(MAX(m.id), 0) FROM `+s.table+` m WHERE `+s.where+`1`, s.args...).Scan(&id)
	return id, err
}

func (c *Core) readMessages(call api.Call, a readMessagesArgs) (any, error) {
	if a.Latest && a.AfterID != nil {
		return nil, api.Errorf("read_messages takes latest or afterId, not both.")
	}
	src := sourceOf(a.MeetingID)
	history := a.Latest || a.AfterID != nil
	// History reads need no identity: they neither read nor move a cursor.
	var id api.Identity
	if !history {
		var err error
		if id, err = c.identity(call, "read_messages"); err != nil {
			return nil, err
		}
	}
	var messages []chatMessage
	note := ""
	read := func(tx *sql.Tx, mark api.MarkRead) error {
		if a.MeetingID != "" {
			if ok, err := meetingExists(tx, a.MeetingID); err != nil {
				return err
			} else if !ok {
				return notFoundMeeting(a.MeetingID)
			}
		}
		var err error
		switch {
		case a.Latest:
			messages, err = src.query(tx, "1", "ORDER BY m.id DESC LIMIT ?", a.Count)
			slices.Reverse(messages)
			return err
		case a.AfterID != nil:
			messages, err = src.query(tx, src.number+" > ?", "ORDER BY m.id LIMIT ?", *a.AfterID, a.Count)
			return err
		}
		var last int64
		err = tx.QueryRow(`SELECT last_read_id FROM current_read_cursors WHERE instance_id = ? AND context_type = ? AND context_id = ?`,
			id.ID, src.contextType, src.contextID).Scan(&last)
		first := err == sql.ErrNoRows
		if err != nil && !first {
			return err
		}
		var cursor int64
		switch {
		case first && id.Kind == api.IdentitySession && a.MeetingID == "":
			// A session's first read of global chat starts at the newest message.
			if cursor, err = src.maxID(tx); err != nil {
				return err
			}
			note = firstGlobalReadNote
		default:
			// The caller's own messages are left out; the cursor moves past them.
			if messages, err = src.unread(tx, last, id.ID, a.Count); err != nil {
				return err
			}
			if len(messages) == a.Count {
				cursor = messages[len(messages)-1].row
			} else {
				// Fewer than count: the scan reached the newest message.
				if cursor, err = src.maxID(tx); err != nil {
					return err
				}
			}
			if cursor <= last {
				return nil
			}
		}
		move := func() error {
			if src.contextType == "meeting" {
				// What a member read is announced: its next notification does not repeat it.
				return c.markRead(tx, src.contextID, id.ID, cursor)
			}
			return cursors.Read(tx, id.ID, src.contextType, src.contextID, cursor, c.now())
		}
		if len(messages) == 0 {
			return move()
		}
		return mark(tx, src.contextType, src.contextID, move)
	}
	dispatch, err := c.d.Confirms.Confirming(call, id, func(mark api.MarkRead) error {
		return c.tx(call, func(tx *sql.Tx) error { return read(tx, mark) })
	})
	if err != nil {
		return nil, err
	}
	result := map[string]any{"mode": "unread", "count": len(messages)}
	if history {
		result["mode"] = "history"
	} else {
		result["identity"] = id.Kind
	}
	if note != "" {
		result["note"] = note
	}
	if messages == nil {
		messages = []chatMessage{}
	}
	result["source"], result["messages"] = "global", messages
	if a.MeetingID != "" {
		result["source"], result["meetingId"] = "meeting", a.MeetingID
	}
	return confirmable(result, dispatch), nil
}

// ---------------------------------------------------------------------------
// list_events

type listEventsArgs struct {
	Limit  int    `json:"limit"`
	Action string `json:"action"`
}

type event struct {
	ID        int64           `json:"id"`
	Timestamp string          `json:"timestamp"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	Target    string          `json:"target,omitempty"`
	Detail    json.RawMessage `json:"detail,omitempty"`
}

func (c *Core) listEvents(call api.Call, a listEventsArgs) (any, error) {
	events := []event{}
	err := c.tx(call, func(tx *sql.Tx) error {
		var rows *sql.Rows
		var err error
		if a.Action != "" {
			// Exact comparison: LIKE folds ASCII case and treats '_' and '%' as wildcards.
			rows, err = tx.Query(`SELECT id, timestamp, actor, action, target, detail FROM events
				WHERE action = ? OR substr(action, 1, length(?) + 1) = ? || '.' ORDER BY id DESC LIMIT ?`,
				a.Action, a.Action, a.Action, a.Limit)
		} else {
			rows, err = tx.Query(`SELECT id, timestamp, actor, action, target, detail FROM events ORDER BY id DESC LIMIT ?`, a.Limit)
		}
		events, err = store.Append(events, rows, err, func(rows *sql.Rows) (event, error) {
			var e event
			var target, detail sql.NullString
			err := rows.Scan(&e.ID, &e.Timestamp, &e.Actor, &e.Action, &target, &detail)
			e.Timestamp = store.Local(e.Timestamp)
			e.Target = target.String
			if detail.Valid && detail.String != "" {
				e.Detail = json.RawMessage(detail.String)
			}
			return e, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": len(events), "events": events}, nil
}
