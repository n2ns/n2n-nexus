package agents

import (
	"database/sql"
	"fmt"
	"slices"

	"nexus/host/internal/api"
	"nexus/host/internal/cursors"
	"nexus/host/internal/store"
)

// Meetings reach their members through the same notifications as direct
// messages. A member's notified_id (meeting_members) is the newest meeting
// message it was told about: the messages of others above it that it has not
// read are its news, each shown with its text. Active members are woken by news; async members
// see it at their next hook. Instance members (clients without hooks) are
// never told. As with direct messages, what a notification that drives the
// turn or reaches the conversation shows whole is read: the member's read
// cursor (read_cursors) moves to the last message shown whole, when every
// message of others before it was read or shown whole too.

// meetingNews is what a member has not been told about one meeting.
type meetingNews struct {
	meetingID, topic string
	active           bool
	// messages: the news, oldest first.
	messages []newsMessage
}

// newsMessage is a meeting message of news; row is its table id, seq its number in the meeting.
type newsMessage struct {
	row, seq                                int64
	from, name, machine, category, text, at string
}

// upTo is the table id of the newest message of the news.
func (n meetingNews) upTo() int64 { return n.messages[len(n.messages)-1].row }

// news lists the meetings with news for a session: active meetings it takes part in, oldest membership first.
func (a *deliveryState) news(sessionID string) ([]meetingNews, error) {
	rows, err := a.storage.db().QueryContext(bg, `
		SELECT mm.meeting_id, m.topic, mm.mode, mm.notified_id FROM meeting_members mm JOIN meetings m ON m.id = mm.meeting_id
		WHERE mm.member_id = ? AND mm.left_at IS NULL AND m.status = 'active' ORDER BY mm.joined_at, mm.rowid`, sessionID)
	type membership struct {
		id, topic, mode string
		notified        int64
	}
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (membership, error) {
		var m membership
		return m, rows.Scan(&m.id, &m.topic, &m.mode, &m.notified)
	})
	if err != nil {
		return nil, err
	}
	var out []meetingNews
	for _, m := range list {
		n := meetingNews{meetingID: m.id, topic: m.topic, active: m.mode == "active"}
		rows, err := a.storage.db().QueryContext(bg, `SELECT id, seq, sender, COALESCE(sender_name, sender), COALESCE(sender_machine, ''), COALESCE(category, ''), text, timestamp
			FROM meeting_messages m WHERE meeting_id = ? AND id > ? AND sender != ? AND `+cursors.OutsideReadRanges+`
				AND id > COALESCE((SELECT last_read_id FROM read_cursors WHERE instance_id = ? AND context_type = 'meeting' AND context_id = ?), 0)
			ORDER BY id`, m.id, m.notified, sessionID, sessionID, sessionID, m.id)
		if n.messages, err = store.Append(n.messages, rows, err, func(rows *sql.Rows) (newsMessage, error) {
			var msg newsMessage
			return msg, rows.Scan(&msg.row, &msg.seq, &msg.from, &msg.name, &msg.machine, &msg.category, &msg.text, &msg.at)
		}); err != nil {
			return nil, err
		}
		if len(n.messages) > 0 {
			out = append(out, n)
		}
	}
	return out, nil
}

// earlierMeeting counts the messages of others in one meeting that a member
// was told about (or that came before a join starting at the beginning) and
// has not read: a tool call's notification, which may reach a sub-agent only,
// or a cut one announced them without moving the read cursor.
type earlierMeeting struct {
	meetingID, topic string
	active           bool
	count            int
	notified         int64
}

// earlierNews lists, per active meeting the session takes part in, the
// messages of others up to its notified_id and after its read cursor.
func (a *deliveryState) earlierNews(sessionID string) ([]earlierMeeting, error) {
	rows, err := a.storage.db().QueryContext(bg, `
		SELECT mm.meeting_id, m.topic, mm.mode, mm.notified_id, (SELECT COUNT(*) FROM meeting_messages m
			WHERE m.meeting_id = mm.meeting_id AND m.sender != mm.member_id AND m.id <= mm.notified_id
				AND `+cursors.OutsideReadRanges+`
				AND m.id > COALESCE((SELECT rc.last_read_id FROM current_read_cursors rc
					WHERE rc.instance_id = mm.member_id AND rc.context_type = 'meeting' AND rc.context_id = mm.meeting_id), 0))
		FROM meeting_members mm JOIN meetings m ON m.id = mm.meeting_id
		WHERE mm.member_id = ? AND mm.left_at IS NULL AND m.status = 'active' ORDER BY mm.joined_at, mm.rowid`, sessionID, sessionID)
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (earlierMeeting, error) {
		var e earlierMeeting
		var mode string
		err := rows.Scan(&e.meetingID, &e.topic, &mode, &e.notified, &e.count)
		e.active = mode == "active"
		return e, err
	})
	if err != nil {
		return nil, err
	}
	var out []earlierMeeting
	for _, e := range list {
		if e.count > 0 {
			out = append(out, e)
		}
	}
	return out, nil
}

// memberState is what a delivery changes for a member of a meeting, kept to undo one that failed.
type memberState struct {
	cursors.Step
	Wakes   int64
	WokenAt sql.NullString
}

// memberStates returns the states of the session in the meetings of news, before they are announced.
func (a *deliveryState) memberStates(sessionID string, news []meetingNews) ([]memberState, error) {
	var states []memberState
	return states, a.storage.tx(func(tx *sql.Tx) error {
		for _, n := range news {
			step, err := cursors.Begin(tx, sessionID, "meeting", n.meetingID)
			if err != nil {
				return err
			}
			s := memberState{Step: step}
			if err := tx.QueryRow("SELECT wakes, last_woken_at FROM meeting_members WHERE meeting_id = ? AND member_id = ?", n.meetingID, sessionID).Scan(&s.Wakes, &s.WokenAt); err != nil {
				return err
			}
			states = append(states, s)
		}
		return nil
	})
}

// countMeetingWakes counts active meeting wakes and returns every announced
// meeting's state before, including async news carried with another wake (mu held).
func (a *deliveryState) countMeetingWakes(sessionID string, news []meetingNews) ([]memberState, error) {
	before, err := a.memberStates(sessionID, news)
	if err != nil {
		return nil, err
	}
	now := store.ISO(a.o.Clock.Now())
	for _, n := range news {
		if n.active {
			if _, err := a.storage.db().ExecContext(bg, "UPDATE meeting_members SET wakes = wakes + 1, last_woken_at = ? WHERE meeting_id = ? AND member_id = ?",
				now, n.meetingID, sessionID); err != nil {
				return nil, err
			}
		}
	}
	return before, nil
}

// countEarlierWakes counts a held Stop as a wake of each active meeting whose
// earlier unread messages it holds for and that has no news in it (news counts
// in countMeetingWakes) (mu held).
func (a *deliveryState) countEarlierWakes(sessionID string, b batch) error {
	now := store.ISO(a.o.Clock.Now())
	for _, e := range b.earlierNews {
		if !e.active || slices.ContainsFunc(b.news, func(n meetingNews) bool { return n.meetingID == e.meetingID }) {
			continue
		}
		if _, err := a.storage.db().ExecContext(bg, "UPDATE meeting_members SET wakes = wakes + 1, last_woken_at = ? WHERE meeting_id = ? AND member_id = ?",
			now, e.meetingID, sessionID); err != nil {
			return err
		}
	}
	return nil
}

// markMeetingsNotified moves the session's watermarks past the news and, for
// the meetings in read, its read cursor to the given message when no message
// of others between the cursor and the news is left unread.
func (a *deliveryState) markMeetingsNotified(tx *sql.Tx, sessionID string, news []meetingNews, read map[string]int64) error {
	now := store.ISO(a.o.Clock.Now())
	for _, n := range news {
		if err := cursors.Announced(tx, n.meetingID, sessionID, n.upTo()); err != nil {
			return err
		}
		to, ok := read[n.meetingID]
		if !ok || to == 0 {
			continue
		}
		gap, err := cursors.UnreadBefore(tx, n.meetingID, sessionID, n.messages[0].row)
		if err != nil {
			return err
		}
		if gap > 0 {
			continue
		}
		if err := cursors.Read(tx, sessionID, "meeting", n.meetingID, to, now); err != nil {
			return err
		}
	}
	return nil
}

// restoreMembers puts members' notification and read states back (a wake whose delivery failed).
func (a *deliveryState) restoreMembers(sessionID string, states []memberState) error {
	return a.storage.tx(func(tx *sql.Tx) error {
		for _, s := range states {
			if _, err := tx.ExecContext(bg, "UPDATE meeting_members SET wakes = ?, last_woken_at = ? WHERE meeting_id = ? AND member_id = ?",
				s.Wakes, s.WokenAt, s.ID, sessionID); err != nil {
				return err
			}
			if err := s.Undo(tx, sessionID); err != nil {
				return err
			}
		}
		return nil
	})
}

// What the events for the user read of the meetings.
const (
	// seatDrafts is the formal draft of each active meeting in which a session holds the user's seat.
	seatDrafts = `(SELECT m.id AS meeting, p.seq AS draft, m.topic AS topic, s.id AS seat, p.text AS text,
		CAST(ROUND(unixepoch(p.timestamp,'subsec')*1000) AS INTEGER) AS at
		FROM meetings m JOIN meeting_messages p ON p.id=m.current_proposal_id JOIN agent_sessions s ON s.id=m.seat_member_id WHERE m.status='active')`
	// decidedDrafts are the drafts with an outcome.
	decidedDrafts = "(SELECT meeting_id AS meeting, draft_id AS draft FROM meeting_agenda WHERE outcome IS NOT NULL)"
)

// members: the sessions taking part in a meeting that have not left; with activeOnly, only active ones.
func (a *Agents) members(meetingID string, activeOnly bool) ([]string, error) {
	query := `SELECT mm.member_id FROM meeting_members mm JOIN agent_sessions s ON s.id = mm.member_id
		WHERE mm.meeting_id = ? AND mm.left_at IS NULL`
	if activeOnly {
		query += " AND mm.mode = 'active'"
	}
	rows, err := a.storage.db().QueryContext(bg, query+" ORDER BY mm.joined_at, mm.rowid", meetingID)
	return store.Append(nil, rows, err, store.ScanString)
}

// MeetingUpdated (api.MeetingNotifier): the meeting has new messages; the waits
// of its active members check for news.
func (a *Agents) MeetingUpdated(meetingID string) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	ids, err := a.members(meetingID, true)
	a.logErr("meeting updated", err)
	a.notifyEvents() // a draft
	a.waiters.wake(ids...)
}

// MeetingClosed (api.MeetingNotifier): every member but byID, who ended it,
// gets one notice that the meeting ended, which needs no reply; active members
// are woken with it, async ones see it at their next hook.
func (a *Agents) MeetingClosed(meetingID, byID string) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	var topic string
	var summary sql.NullString
	if err := a.storage.db().QueryRowContext(bg, "SELECT topic, summary FROM meetings WHERE id = ?", meetingID).Scan(&topic, &summary); err != nil {
		a.logErr("meeting closed", err)
		return
	}
	a.notifyEvents() // its drafts
	ids, err := a.members(meetingID, false)
	if err != nil {
		a.logErr("meeting closed", err)
		return
	}
	detail := ""
	if summary.String != "" {
		detail = ": " + summary.String
	}
	text := fmt.Sprintf(a.o.Contract.Hook.Texts.MeetingEnded, topic, meetingID, detail)
	data := api.NoticeData{Type: api.NoticeMeetingEnded, MeetingID: meetingID}
	now := a.o.Clock.Now()
	err = a.storage.tx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if id == byID {
				continue
			}
			if err := a.storage.addNotice(tx, id, text, data, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		a.logErr("meeting closed", err)
		return
	}
	active, err := a.members(meetingID, true)
	a.logErr("meeting closed", err)
	a.waiters.wake(slices.DeleteFunc(active, func(id string) bool { return id == byID })...)
}

// MeetingNotice (api.MeetingNotifier): each of the sessions in to that exists
// gets the notice from the meeting; those that are active members of it (and
// have not left) are woken with it, others see it at their next hook.
func (a *Agents) MeetingNotice(meetingID string, to []string, text string, data api.NoticeData) {
	data.MeetingID = meetingID
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	a.notifyEvents() // a stance can settle a draft
	now := a.o.Clock.Now()
	told := map[string]bool{}
	err := a.storage.tx(func(tx *sql.Tx) error {
		for _, id := range to {
			if told[id] {
				continue
			}
			s, err := getSession(tx, id)
			if err != nil {
				return err
			}
			if s == nil {
				continue
			}
			if err := a.storage.addNotice(tx, id, text, data, now); err != nil {
				return err
			}
			told[id] = true
		}
		return nil
	})
	if err != nil {
		a.logErr("meeting notice", err)
		return
	}
	active, err := a.members(meetingID, true)
	a.logErr("meeting notice", err)
	a.waiters.wake(slices.DeleteFunc(active, func(id string) bool { return !told[id] })...)
}
