package core

import (
	"database/sql"
	"fmt"
	"strings"

	"nexus/host/internal/api"
)

type stanceArgs struct {
	MeetingID string `json:"meetingId"`
	MessageID int64  `json:"messageId"`
	Stance    string `json:"stance"`
	Note      string `json:"note"`
}

var stanceVerbs = map[string]string{"endorse": "endorsed", "object": "objected to", "withdraw": "withdrew their stance on"}

type stanceOutcome struct {
	author, topic   string
	currentID       *int64
	appr            approvals
	posted, decided bool
	// refused is the result of a stance refused for unread messages; a
	// withdrawal goes through with them attached.
	refused        map[string]any
	unreadAttached []unreadMessage
	unreadMessage  string
	// confirmed is set only after decide_draft has matched the seat and draft.
	confirmed bool
	// decisionID is the DECISION number, or the veto message for decide_draft.
	decisionID int64
}

func (c *Core) stance(call api.Call, a stanceArgs) (any, error) {
	// Who calls comes first: a sub-agent is told so, not what is wrong with its arguments.
	who, err := c.identity(call, "stance")
	if err != nil {
		return nil, err
	}
	note := strings.TrimSpace(a.Note)
	if a.Stance == "object" && note == "" {
		return nil, api.Errorf("An objection needs a note: the reason for it.")
	}
	var out stanceOutcome
	dispatch, err := c.d.Confirms.Confirming(call, who, func(read api.MarkRead) error {
		return c.tx(call, func(tx *sql.Tx) error { return c.takeStance(tx, a, who, note, read, &out) })
	})
	if err != nil {
		return nil, err
	}
	if out.refused != nil {
		return confirmable(out.refused, dispatch), nil
	}
	c.notifyStance(a, who, note, &out)
	c.afterMeetingChange(a.MeetingID, who.ID, out.posted || out.decided, out.decided)
	result := map[string]any{"ok": true, "meetingId": a.MeetingID, "messageId": a.MessageID, "stance": a.Stance,
		"currentProposalId": out.currentID, "counted": who.Kind == api.IdentitySession, "approvals": out.appr, "decided": out.decided}
	if out.decisionID != 0 {
		result["decisionId"] = out.decisionID
	}
	if out.unreadAttached != nil {
		done := "Stance taken. "
		if a.Stance == "withdraw" {
			done = "Stance withdrawn. "
		}
		result["unread"], result["message"] = out.unreadAttached, done+out.unreadMessage
	}
	return confirmable(result, dispatch), nil
}

func (c *Core) notifyStance(a stanceArgs, who api.Identity, note string, out *stanceOutcome) {
	if c.isSession(out.author) && out.author != who.ID {
		name := who.Name
		if name == "" {
			name = who.ID
		}
		suffix := ""
		if note != "" {
			suffix = ": " + note
		}
		c.d.Meetings.MeetingNotice(a.MeetingID, []string{out.author},
			fmt.Sprintf(c.d.Contract.Hook.Texts.StanceNotice, name, stanceVerbs[a.Stance], a.MessageID, out.topic, a.MeetingID, suffix),
			api.NoticeData{Type: api.NoticeStanceTaken, Draft: a.MessageID, Stance: a.Stance, Session: who.ID, Name: who.Name})
	}
}

func (c *Core) takeStance(tx *sql.Tx, a stanceArgs, who api.Identity, note string, read api.MarkRead, out *stanceOutcome) error {
	m, err := loadMeeting(tx, a.MeetingID)
	if err != nil {
		return err
	}
	if m.status != "active" {
		return api.Errorf("Meeting '%s' is %s, cannot take a stance.", a.MeetingID, m.status)
	}
	out.topic = m.topic
	var row int64
	var category sql.NullString
	err = tx.QueryRow(`SELECT id, sender, category FROM meeting_messages WHERE meeting_id = ? AND seq = ?`,
		a.MeetingID, a.MessageID).Scan(&row, &out.author, &category)
	if err == sql.ErrNoRows {
		return api.Errorf("Meeting '%s' has no message %d.", a.MeetingID, a.MessageID)
	}
	if err != nil {
		return err
	}
	if category.String != "PROPOSAL" {
		return api.Errorf("Message %d of meeting '%s' is not a PROPOSAL; stances are taken on proposals.", a.MessageID, a.MeetingID)
	}
	seat, err := seatOf(tx, a.MeetingID)
	if err != nil {
		return err
	}
	isSeat := seat == who.ID
	var prev sql.NullString
	var changes int
	var withdrawn bool
	err = tx.QueryRow(`SELECT stance, changes, withdrawn FROM meeting_stances WHERE meeting_id = ? AND message_id = ? AND member_id = ?`,
		a.MeetingID, row, who.ID).Scan(&prev, &changes, &withdrawn)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	// A change is a stance other than the last one taken, withdrawn or not.
	changed := a.Stance != "withdraw" && prev.Valid && prev.String != a.Stance
	// The seat speaks for the user: no grounds asked, no limit.
	if !isSeat && a.Stance != "withdraw" {
		if changed && changes >= maxStanceChanges {
			return api.Errorf("Your stance on proposal #%d is fixed after %d changes; with new grounds, say so with send_message and wait for the next draft. withdraw still works.", a.MessageID, maxStanceChanges)
		}
		if a.Stance == "object" || changed {
			if err := checkEvidence(tx, a.MeetingID, note); err != nil {
				return err
			}
		}
	}
	// A stance needs what others said read first; withdrawing one, or the seat's veto, does not.
	u, err := loadUnread(tx, a.MeetingID, who.ID)
	if err != nil {
		return err
	}
	if out.confirmed && len(u.messages) > 0 && a.Stance == "endorse" {
		return api.Errorf("Read the unread meeting messages before approving this draft.")
	}
	// A confirmed veto leaves any unread discussion for the meeting page.
	if !out.confirmed && len(u.messages) > 0 {
		attached, unreadNoteText, err := c.attach(tx, u, read)
		if err != nil {
			return err
		}
		if a.Stance != "withdraw" && !(isSeat && a.Stance == "object") {
			out.refused = map[string]any{"ok": false, "refused": true, "meetingId": a.MeetingID, "messageId": a.MessageID, "stance": a.Stance, "unread": attached,
				"message": "Stance not taken: " + unreadNote(u) + " Read them, then take your stance again if it still holds." + unreadNoteText}
			return nil
		}
		out.unreadAttached, out.unreadMessage = attached, unreadNote(u)+unreadNoteText
	}
	switch a.Stance {
	case "withdraw":
		n, err := exec(tx, `UPDATE meeting_stances SET withdrawn = 1, at = ? WHERE meeting_id = ? AND message_id = ? AND member_id = ? AND withdrawn = 0`,
			c.now(), a.MeetingID, row, who.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return api.Errorf("%s has no stance on message %d to withdraw.", who.ID, a.MessageID)
		}
	default:
		if changed {
			changes++
		}
		if _, err := tx.Exec(`
				INSERT INTO meeting_stances (meeting_id, message_id, member_id, identity_kind, stance, note, at, changes) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (meeting_id, message_id, member_id) DO UPDATE SET identity_kind = excluded.identity_kind, stance = excluded.stance,
					note = excluded.note, at = excluded.at, changes = excluded.changes, withdrawn = 0`,
			a.MeetingID, row, who.ID, who.Kind, a.Stance, nullString(note), c.now(), changes); err != nil {
			return err
		}
	}
	return c.resolveStance(tx, a, who, note, row, isSeat, out)
}

func (c *Core) resolveStance(tx *sql.Tx, a stanceArgs, who api.Identity, note string, row int64, isSeat bool, out *stanceOutcome) error {
	d, ok, err := currentDraft(tx, a.MeetingID)
	if err != nil {
		return err
	}
	current := ok && d.row == row
	if isSeat && current && a.Stance != "withdraw" {
		// The user decides the current draft: endorse makes it a decision, object voids it.
		result, err := c.seatDecides(tx, a.MeetingID, who, d, a.Stance, note)
		if a.Stance == "endorse" || out.confirmed {
			out.decisionID = result
		}
		if err != nil {
			return err
		}
		if out.appr, err = loadApprovals(tx, a.MeetingID, row, false); err != nil {
			return err
		}
		out.posted = true
		return nil
	}
	if a.Stance == "object" {
		if _, err := c.addMeetingMessage(tx, a.MeetingID, who.ID, fmt.Sprintf("Objection to draft #%d: %s", a.MessageID, note), "CHAT"); err != nil {
			return err
		}
		out.posted = true
	}
	if ok {
		out.currentID = &d.seq
	}
	if out.appr, err = loadApprovals(tx, a.MeetingID, row, current); err != nil {
		return err
	}
	if current {
		var told bool
		told, out.decided, err = c.checkConsensus(tx, a.MeetingID, who.ID)
		out.posted = out.posted || told
	}
	return err
}
