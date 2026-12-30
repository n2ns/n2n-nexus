package agents

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"nexus/host/internal/store"
)

// ---------------------------------------------------------------------------
// Notifications
// ---------------------------------------------------------------------------

// batch is what one notification announces.
type batch struct {
	// messages: unread direct messages not announced yet, listed in full.
	messages []*message
	// earlier: unread direct messages announced before, only counted.
	earlier []*message
	notices []notice
	news    []meetingNews
	// earlierNews: meeting messages of others announced before (or before a
	// join that starts at the beginning) and still unread, only counted.
	earlierNews []earlierMeeting
}

// A cancelled turn's pending items stay unread until a manual prompt,
// including during any intervening automatic turns. Keep IDs, not bodies.
// The database has it as JSON for the next host (keepInterruption).
type interruption struct {
	Armed    bool
	Messages map[string]bool
	Notices  map[int64]bool
	Meetings map[string]int64
}

func (b batch) interrupt() *interruption {
	p := &interruption{true, map[string]bool{}, map[int64]bool{}, map[string]int64{}}
	for _, m := range append(b.messages, b.earlier...) {
		p.Messages[m.ID] = true
	}
	for _, n := range b.notices {
		p.Notices[n.ID] = true
	}
	for _, n := range b.earlierNews {
		p.Meetings[n.meetingID] = n.notified
	}
	for _, n := range b.news {
		p.Meetings[n.meetingID] = n.upTo()
	}
	return p
}

// Each affected meeting gets a temporary cursor starting after the
// interrupted turn's pending rows. The durable cursor stays where it was.
func (a *Agents) interrupt(sessionID string, b batch) error {
	p := b.interrupt()
	if err := a.suspendReads(sessionID, p); err != nil {
		return err
	}
	a.interrupted[sessionID] = p
	return a.keepInterruption(sessionID, p)
}

// suspendReads gives the meetings of p their temporary cursors. After a restart
// they go on where the session has read since (meeting_read_ranges).
func (a *Agents) suspendReads(sessionID string, p *interruption) error {
	if len(p.Meetings) == 0 {
		return nil
	}
	return a.storage.tx(func(tx *sql.Tx) error {
		for meetingID, through := range p.Meetings {
			if _, err := tx.Exec(`INSERT INTO interrupted_reads (instance_id, context_id, after_id, last_read_id)
				VALUES (?1, ?2, ?3, COALESCE((SELECT last_read_id FROM meeting_read_ranges WHERE instance_id = ?1 AND context_id = ?2 AND after_id = ?3), ?3))`,
				sessionID, meetingID, through); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *Agents) keepInterruption(sessionID string, p *interruption) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = a.storage.db().Exec("INSERT OR REPLACE INTO interruptions (session_id, held) VALUES (?, ?)", sessionID, string(raw))
	return err
}

// restoreInterruptions takes over the interruptions that the last host kept.
func (a *Agents) restoreInterruptions() error {
	type row struct{ session, held string }
	rows, err := a.storage.db().Query("SELECT session_id, held FROM interruptions")
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
		var r row
		return r, rows.Scan(&r.session, &r.held)
	})
	if err != nil {
		return err
	}
	for _, r := range list {
		p := new(interruption)
		if err := json.Unmarshal([]byte(r.held), p); err != nil {
			return err
		}
		if err := a.suspendReads(r.session, p); err != nil {
			return err
		}
		a.interrupted[r.session] = p
	}
	return nil
}

func (a *Agents) clearInterruption(sessionID string) error {
	if a.interrupted[sessionID] == nil {
		return nil
	}
	for _, table := range []string{"interrupted_reads WHERE instance_id", "interruptions WHERE session_id"} {
		if _, err := a.storage.db().Exec("DELETE FROM "+table+" = ?", sessionID); err != nil {
			return err
		}
	}
	delete(a.interrupted, sessionID)
	return nil
}

func (b *batch) excludePrior(p *interruption) {
	old := func(m *message) bool { return p.Messages[m.ID] }
	b.messages = slices.DeleteFunc(b.messages, old)
	b.earlier = slices.DeleteFunc(b.earlier, old)
	b.notices = slices.DeleteFunc(b.notices, func(n notice) bool { return p.Notices[n.ID] })
	for i := range b.news {
		n := &b.news[i]
		// Rows are ordered. Keep any later messages in this same meeting.
		for len(n.messages) > 0 && n.messages[0].row <= p.Meetings[n.meetingID] {
			n.messages = n.messages[1:]
		}
	}
	b.news = slices.DeleteFunc(b.news, func(n meetingNews) bool { return len(n.messages) == 0 })
}

func (b batch) empty() bool {
	return len(b.messages) == 0 && len(b.earlier) == 0 && len(b.notices) == 0 && len(b.news) == 0 && len(b.earlierNews) == 0
}

// wakes: the batch may wake the session or hold its Stop: a direct message, a
// broadcast delivered while the session was listening, a notice that is not from a meeting the session takes part in
// asynchronously, or news or earlier unread messages of a meeting it takes part in actively.
func (b batch) wakes() bool {
	for _, m := range append(append([]*message(nil), b.messages...), b.earlier...) {
		if m.Wake {
			return true
		}
	}
	for _, n := range b.news {
		if n.active {
			return true
		}
	}
	for _, n := range b.earlierNews {
		if n.active {
			return true
		}
	}
	for _, n := range b.notices {
		if n.Wakes {
			return true
		}
	}
	return false
}

// counts: delivering the batch is an automatic turn (maxAutoTurns): it has
// direct messages or notices that do not come from a meeting.
func (b batch) counts() bool {
	if len(b.messages) > 0 || len(b.earlier) > 0 {
		return true
	}
	for _, n := range b.notices {
		if n.MeetingID == "" {
			return true
		}
	}
	return false
}

// gather collects what to announce to a session: direct messages not announced
// yet (with all, the earlier unread ones too, counted), pending notices and
// meeting news (with all, the earlier unread meeting messages too, counted). With capped (the automatic-turn limit is reached), direct
// messages and their notices are left for the user's next prompt.
func (a *Agents) gather(sessionID string, all, capped bool) (batch, error) {
	var b batch
	unreadMessages, err := unread(a.storage.db(), sessionID)
	if err != nil {
		return b, err
	}
	notices, err := a.storage.pendingNotices(sessionID)
	if err != nil {
		return b, err
	}
	if b.news, err = a.news(sessionID); err != nil {
		return b, err
	}
	if all {
		if b.earlierNews, err = a.earlierNews(sessionID); err != nil {
			return b, err
		}
	}
	for _, n := range notices {
		if !capped || n.MeetingID != "" {
			b.notices = append(b.notices, n)
		}
	}
	if capped {
		unreadMessages = nil
	}
	for _, m := range unreadMessages {
		switch {
		case m.NotifiedAt == nil:
			b.messages = append(b.messages, m)
		case all:
			b.earlier = append(b.earlier, m)
		}
	}
	if prior := a.interrupted[sessionID]; prior != nil {
		b.excludePrior(prior)
	}
	return b, nil
}

// readMark says which of the messages an announcement shows whole it also marks read.
type readMark int

const (
	// markNone: a tool call's context can reach a sub-agent only, and a brief held Stop shows
	// no text, so every message stays unread for read; the Stop of a turn that an earlier Stop
	// continued offers those still unread again (stop).
	markNone readMark = iota
	// markToolNoReply: a pi tool call, whose context reaches the conversation (pi has no
	// sub-agents sharing it): a direct message (not a broadcast) that needs no reply is
	// done once shown whole; the rest is handled as with markNone.
	markToolNoReply
	// markNoReply: a prompt's context reaches the conversation; a message that needs no reply is done once shown.
	markNoReply
	// markShown: the text drives the turn (it wakes the session or holds its Stop), so what it shows whole is read.
	markShown
)

// announce builds the notification text of a batch and marks it notified.
// d is what the client confirms, nil when it confirms nothing.
// Each listed message is shown with its text, all texts together cut to the
// contract's notifyTextChars; mark says which of those shown whole are also
// marked read. The others, and a message cut or not listed, stay unread until
// read returns them or reply answers them, so Stop holds the turn for them.
// closing ends the direct-message part when a message expects a reply.
func (a *Agents) announce(sessionID string, b batch, label, closing string, mark readMark, d *dispatch) (string, error) {
	var client string
	wantsReply := b.wantsReply()
	if wantsReply {
		session, err := getSession(a.storage.db(), sessionID)
		if err != nil {
			return "", err
		}
		if session != nil {
			client = session.Client
		}
	}
	rendered := renderAnnouncement(&a.o.Contract.Hook, b, client, label, closing, mark, wantsReply)
	if d != nil && d.kept {
		if err := a.addWakeItems(d, b, rendered); err != nil {
			return "", err
		}
	}
	if err := a.markAnnounced(sessionID, b, rendered.readMessages, rendered.readMeetings, mark, d); err != nil {
		return "", err
	}
	return rendered.text, nil
}

// markAnnounced marks a batch notified, the messages in shown and, up to the
// message named per meeting in read, its meeting news read.
func (a *Agents) markAnnounced(sessionID string, b batch, shown []string, read map[string]int64, mark readMark, d *dispatch) error {
	now := store.ISO(a.o.Clock.Now())
	if d != nil && d.members == nil {
		var err error
		if d.members, err = a.memberStates(sessionID, b.news); err != nil {
			return err
		}
	}
	err := a.storage.tx(func(tx *sql.Tx) error {
		if d != nil {
			d.takes(b)
		}
		for _, m := range b.messages {
			if err := updateItem(tx, sessionID, m.ID, "notified_at = ?", "notified_at IS NULL", now); err != nil {
				return err
			}
		}
		for _, id := range shown {
			if err := updateItem(tx, sessionID, id, "status = 'read', read_at = ?", "status = 'unread'", now); err != nil {
				return err
			}
		}
		for _, n := range b.notices {
			if _, err := tx.ExecContext(bg, "UPDATE agent_notices SET notified_at = ? WHERE id = ? AND notified_at IS NULL", now, n.ID); err != nil {
				return err
			}
		}
		if err := a.markMeetingsNotified(tx, sessionID, b.news, read); err != nil || d == nil {
			return err
		}
		for i := range d.members {
			if err := d.members[i].End(tx, sessionID); err != nil {
				return err
			}
		}
		return a.keep(tx, sessionID, d)
	})
	if err != nil {
		return err
	}
	if mark == markNone || mark == markToolNoReply {
		for _, n := range b.news {
			if !n.active {
				continue
			}
			if a.toolMeetings[sessionID] == nil {
				a.toolMeetings[sessionID] = map[string]int64{}
			}
			if _, tracked := a.toolMeetings[sessionID][n.meetingID]; !tracked {
				a.toolMeetings[sessionID][n.meetingID] = n.messages[0].row - 1
			}
		}
		// A tool call's announcement may have reached a sub-agent only: the Stop of a turn
		// that an earlier Stop continued offers these again (stop).
		for _, m := range b.messages {
			if m.Wake && !slices.Contains(shown, m.ID) {
				a.toolAnnounced[sessionID] = append(a.toolAnnounced[sessionID], m.ID)
			}
		}
	}
	return nil
}

// briefClient: what starts or continues a turn of this client is shown in its
// chat as the user's message (Codex: the prompt of codex queue and the reason of
// a Stop), so it only says what is new; the context of its hooks is not shown.
func briefClient(client string) bool { return client == "codex" }

// announceBriefly is announce for a Stop of a brief client: one line says what
// is new, read and read_messages return the texts. Only notices, which no tool
// returns, are shown.
func (a *Agents) announceBriefly(sessionID string, b batch, d *dispatch) (string, error) {
	return renderBriefAnnouncement(&a.o.Contract.Hook, b), a.markAnnounced(sessionID, b, nil, nil, markNone, d)
}

// notifyAll: for a prompt, every unread message (the earlier ones counted), pending notices and meeting news; "" when there are none.
func (a *Agents) notifyAll(sessionID, closing string, mark readMark, d *dispatch) (string, error) {
	b, err := a.gather(sessionID, true, false)
	if err != nil || b.empty() {
		return "", err
	}
	return a.announce(sessionID, b, "unread", closing, mark, d)
}

// notifyFresh: for a tool call, or the prompt of a woken turn, what was not announced yet, or "" when nothing is new.
func (a *Agents) notifyFresh(sessionID string, wake wakeMark, closing string, mark readMark, d *dispatch) (string, error) {
	b, err := a.gather(sessionID, false, false)
	if !a.autoTurnAllowed(sessionID) {
		b.messages = slices.DeleteFunc(b.messages, func(m *message) bool { return !slices.Contains(wake.messageIDs, m.ID) })
		b.notices = slices.DeleteFunc(b.notices, func(n notice) bool { return n.MeetingID == "" && !slices.Contains(wake.noticeIDs, n.ID) })
	}
	if err != nil || b.empty() {
		return "", err
	}
	return a.announce(sessionID, b, "new", closing, mark, d)
}

// continueWith announces a batch that wakes the session or holds its Stop: it
// counts the meeting wakes and, for direct messages, the automatic turn. It
// returns the text (mu held).
func (a *Agents) continueWith(sessionID string, b batch, label, closing string, d *dispatch) (string, error) {
	return a.continueTurn(sessionID, b, d, func() (string, error) { return a.announce(sessionID, b, label, closing, markShown, d) })
}

// holdWith is continueWith for a Stop, brief for a brief client.
func (a *Agents) holdWith(client, sessionID string, b batch, label string, d *dispatch) (string, error) {
	if briefClient(client) {
		return a.continueTurn(sessionID, b, d, func() (string, error) { return a.announceBriefly(sessionID, b, d) })
	}
	return a.continueWith(sessionID, b, label, a.o.Contract.Hook.Texts.StopClosing, d)
}

// wakeWith is continueWith for a background wait. The wake of a brief client
// says what is new and marks nothing: the prompt it becomes brings the texts
// (UserPromptSubmit).
func (a *Agents) wakeWith(client, sessionID string, b batch, d *dispatch) (string, error) {
	h := a.o.Contract.Hook
	if !briefClient(client) {
		return a.continueWith(sessionID, b, "new", h.Texts.NotifyClosing, d)
	}
	d.takes(b)
	return a.continueTurn(sessionID, b, d, func() (string, error) {
		return h.Texts.NoticePrefix + " " + fmt.Sprintf(h.Texts.BriefWake, briefNews(&a.o.Contract.Hook, b, true)), nil
	})
}

// continueTurn counts what continueWith says around the announcement build makes (mu held).
func (a *Agents) continueTurn(sessionID string, b batch, d *dispatch, build func() (string, error)) (string, error) {
	before, err := a.countMeetingWakes(sessionID, b.news)
	if err != nil {
		return "", err
	}
	if d != nil {
		d.members = before
	}
	if err := a.countEarlierWakes(sessionID, b); err != nil {
		return "", err
	}
	text, err := build()
	if err != nil {
		return "", err
	}
	if b.counts() {
		text = a.autoTurn(sessionID, text)
	}
	return text, nil
}
