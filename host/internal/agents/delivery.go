package agents

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"nexus/host/internal/store"
)

// deliveryState owns what each session has already seen or can still
// receive. The coordinator serializes it with session and wait transitions.
type deliveryState struct {
	o       *Options
	storage *conversationStore
	// Items withheld after an interrupted turn until the next manual prompt.
	interrupted map[string]*interruption
	// Automatic turns since the user's last prompt and the last wake.
	autoTurns map[string]int
	wokenAt   map[string]wakeMark
	// Meeting roles for turns started or continued solely by a meeting.
	// A direct message delivered during the turn makes it an ordinary reply.
	meetingTurns map[string]string
	runs         map[string]*chatRun
	// Unconfirmed deliveries in order, oldest first.
	dispatches map[string][]*dispatch
	// An announcement at a tool call might reach only a sub-agent.
	tools map[string]toolAnnouncements
}

func newDeliveryState(o *Options, storage *conversationStore) deliveryState {
	return deliveryState{
		o: o, storage: storage,
		interrupted:  map[string]*interruption{},
		autoTurns:    map[string]int{},
		wokenAt:      map[string]wakeMark{},
		meetingTurns: map[string]string{},
		runs:         map[string]*chatRun{},
		dispatches:   map[string][]*dispatch{},
		tools:        map[string]toolAnnouncements{},
	}
}

// remove is for permanent deletion, not SessionEnd: a session can resume.
func (a *deliveryState) remove(id string) {
	delete(a.interrupted, id)
	delete(a.runs, id)
	delete(a.meetingTurns, id)
	delete(a.autoTurns, id)
	delete(a.wokenAt, id)
	delete(a.dispatches, id)
	delete(a.tools, id)
}

type toolAnnouncements struct {
	messages []string
	// First boundary before news announced only by a tool or brief Stop.
	meetings map[string]int64
}

func (a *deliveryState) takeAnnouncements(id string) toolAnnouncements {
	announced := a.tools[id]
	delete(a.tools, id)
	return announced
}

// A brief wake consuming the last automatic turn still owes its prompt
// the messages and notices it named. Later arrivals wait for the user.
type wakeMark struct {
	at         time.Time
	messageIDs []string
	noticeIDs  []int64
}

func (a *deliveryState) autoTurnAllowed(sessionID string) bool {
	return a.o.MaxAutoTurns == 0 || a.autoTurns[sessionID] < a.o.MaxAutoTurns
}

// autoTurn counts an automatic turn for text (a notification that continues the session) and says so in it.
func (a *deliveryState) autoTurn(sessionID, text string) string {
	n := a.autoTurns[sessionID] + 1
	a.autoTurns[sessionID] = n
	if a.o.MaxAutoTurns == 0 {
		return text
	}
	return fmt.Sprintf("%s\n%s Automatic turn %d of %d since your user's last prompt; after turn %d, messages wait until your user prompts again.",
		text, a.o.Contract.Hook.Texts.NoticePrefix, n, a.o.MaxAutoTurns, a.o.MaxAutoTurns)
}

// userPrompted: a prompt resets the count, unless it starts the turn a wake
// just began; in that case return the wake. One in the background is not the user's.
func (a *deliveryState) userPrompted(sessionID string, background bool, now time.Time) (bool, wakeMark) {
	delete(a.tools, sessionID)
	wake, ok := a.wokenAt[sessionID]
	delete(a.wokenAt, sessionID)
	if !ok || now.Sub(wake.at) > ms(a.o.Contract.Hook.Timing.WakePromptWindowMs) {
		if !background {
			delete(a.autoTurns, sessionID)
		}
		delete(a.meetingTurns, sessionID)
		return false, wakeMark{}
	}
	return true, wake
}

// undoTurn takes back the turn that the undelivered wake d counted as begun (mu held).
func (a *deliveryState) undoTurn(sessionID string, d *dispatch) {
	delete(a.runs, sessionID)
	delete(a.meetingTurns, sessionID)
	if d.counted {
		if n := a.autoTurns[sessionID] - 1; n > 0 {
			a.autoTurns[sessionID] = n
		} else {
			delete(a.autoTurns, sessionID)
		}
	}
	if d.prevWokenAt.at.IsZero() {
		delete(a.wokenAt, sessionID)
	} else {
		a.wokenAt[sessionID] = d.prevWokenAt
	}
}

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

func (a *deliveryState) resetInterruption(id string) error {
	delete(a.tools, id)
	delete(a.wokenAt, id)
	return a.clearInterruption(id)
}

func (a *deliveryState) armed(id string) bool {
	prior := a.interrupted[id]
	return prior != nil && prior.Armed
}

// A wake resumes delivery of new messages. Only a manual prompt releases
// what was already pending when the user interrupted the session.
func (a *deliveryState) resume(id string, woken bool) error {
	if !woken {
		return a.clearInterruption(id)
	}
	if prior := a.interrupted[id]; prior != nil {
		prior.Armed = false
		return a.keepInterruption(id, prior)
	}
	return nil
}

// Each affected meeting gets a temporary cursor starting after the
// interrupted turn's pending rows. The durable cursor stays where it was.
func (a *deliveryState) interrupt(sessionID string) error {
	b, err := a.gather(sessionID, true, false)
	if err != nil {
		return err
	}
	p := b.interrupt()
	if err := a.suspendReads(sessionID, p); err != nil {
		return err
	}
	a.interrupted[sessionID] = p
	return a.keepInterruption(sessionID, p)
}

// suspendReads gives the meetings of p their temporary cursors. After a restart
// they go on where the session has read since (meeting_read_ranges).
func (a *deliveryState) suspendReads(sessionID string, p *interruption) error {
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

func (a *deliveryState) keepInterruption(sessionID string, p *interruption) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = a.storage.db().Exec("INSERT OR REPLACE INTO interruptions (session_id, held) VALUES (?, ?)", sessionID, string(raw))
	return err
}

// restoreInterruptions takes over the interruptions that the last host kept.
func (a *deliveryState) restoreInterruptions() error {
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

func (a *deliveryState) clearInterruption(sessionID string) error {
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
func (a *deliveryState) gather(sessionID string, all, capped bool) (batch, error) {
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
func (a *deliveryState) announce(sessionID string, b batch, label, closing string, mark readMark, d *dispatch) (string, error) {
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
func (a *deliveryState) markAnnounced(sessionID string, b batch, shown []string, read map[string]int64, mark readMark, d *dispatch) error {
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
		t := a.tools[sessionID]
		for _, n := range b.news {
			if !n.active {
				continue
			}
			if t.meetings == nil {
				t.meetings = map[string]int64{}
			}
			if _, tracked := t.meetings[n.meetingID]; !tracked {
				t.meetings[n.meetingID] = n.messages[0].row - 1
			}
		}
		// A tool call's announcement may have reached a sub-agent only: the Stop of a turn
		// that an earlier Stop continued offers these again (stop).
		for _, m := range b.messages {
			if m.Wake && !slices.Contains(shown, m.ID) {
				t.messages = append(t.messages, m.ID)
			}
		}
		if len(t.messages) > 0 || len(t.meetings) > 0 {
			a.tools[sessionID] = t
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
func (a *deliveryState) announceBriefly(sessionID string, b batch, d *dispatch) (string, error) {
	return renderBriefAnnouncement(&a.o.Contract.Hook, b), a.markAnnounced(sessionID, b, nil, nil, markNone, d)
}

// notifyAll: for a prompt, every unread message (the earlier ones counted), pending notices and meeting news; "" when there are none.
func (a *deliveryState) notifyAll(sessionID, closing string, mark readMark, d *dispatch) (string, error) {
	b, err := a.gather(sessionID, true, false)
	if err != nil || b.empty() {
		return "", err
	}
	a.observe(sessionID, b)
	return a.announce(sessionID, b, "unread", closing, mark, d)
}

// notifyFresh: for a tool call, or the prompt of a woken turn, what was not announced yet, or "" when nothing is new.
func (a *deliveryState) notifyFresh(sessionID string, wake wakeMark, closing string, mark readMark, d *dispatch) (string, error) {
	b, err := a.gather(sessionID, false, false)
	// Leave a new window question for Stop, where it starts its own answer.
	// A tool notification could reach only a sub-agent and be shown again.
	if mark == markNone || mark == markToolNoReply {
		b.messages = slices.DeleteFunc(b.messages, func(m *message) bool { return m.ReplyInWindow && m.Wake })
	}
	if !a.autoTurnAllowed(sessionID) {
		b.messages = slices.DeleteFunc(b.messages, func(m *message) bool { return !slices.Contains(wake.messageIDs, m.ID) })
		b.notices = slices.DeleteFunc(b.notices, func(n notice) bool { return n.MeetingID == "" && !slices.Contains(wake.noticeIDs, n.ID) })
	}
	if err != nil || b.empty() {
		return "", err
	}
	if b.counts() {
		delete(a.meetingTurns, sessionID)
	}
	a.observe(sessionID, b)
	return a.announce(sessionID, b, "new", closing, mark, d)
}

// continueWith announces a batch that wakes the session or holds its Stop: it
// counts the meeting wakes and, for direct messages, the automatic turn. It
// returns the text (mu held).
func (a *deliveryState) continueWith(sessionID string, b batch, label, closing string, d *dispatch) (string, error) {
	return a.continueTurn(sessionID, b, d, func() (string, error) { return a.announce(sessionID, b, label, closing, markShown, d) })
}

// holdWith is continueWith for a Stop, brief for a brief client.
func (a *deliveryState) holdWith(client, sessionID string, b batch, label string, d *dispatch) (string, error) {
	if briefClient(client) {
		return a.continueTurn(sessionID, b, d, func() (string, error) { return a.announceBriefly(sessionID, b, d) })
	}
	return a.continueWith(sessionID, b, label, a.o.Contract.Hook.Texts.StopClosing, d)
}

// prepareWake returns nil if nothing can wake the session. Active meetings
// can still wake it when direct messages have reached the automatic-turn limit.
func (a *deliveryState) prepareWake(s *session, link int64) (map[string]any, *dispatch, error) {
	b, err := a.gather(s.ID, false, !a.autoTurnAllowed(s.ID))
	if err != nil || !b.wakes() {
		return nil, nil, err
	}
	role, err := a.meetingRole(s.Client, s.ID, b)
	if err != nil {
		return nil, nil, err
	}
	d := &dispatch{
		id: newDispatchID(), prevWokenAt: a.wokenAt[s.ID], counted: b.counts(),
		turn: true, kept: a.o.Contract.Hook.DirectClient(s.Client), link: link,
	}
	text, err := a.wakeWith(s.Client, s.ID, b, d)
	if err != nil {
		return nil, nil, err
	}
	delete(a.runs, s.ID)
	a.observe(s.ID, b)
	if role != "" {
		a.meetingTurns[s.ID] = role
	} else {
		delete(a.meetingTurns, s.ID)
	}
	out := a.handOver(s.ID, d, map[string]any{"wake": text})
	return out, d, nil
}

func (a *deliveryState) recordWake(s *session, d *dispatch) {
	wake := wakeMark{at: a.o.Clock.Now()}
	if briefClient(s.Client) && d.counted && !a.autoTurnAllowed(s.ID) {
		wake.messageIDs, wake.noticeIDs = d.messageIDs, d.noticeIDs
	}
	a.wokenAt[s.ID] = wake
}

// wakeWith is continueWith for a background wait. The wake of a brief client
// says what is new and marks nothing: the prompt it becomes brings the texts
// (UserPromptSubmit).
func (a *deliveryState) wakeWith(client, sessionID string, b batch, d *dispatch) (string, error) {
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
func (a *deliveryState) continueTurn(sessionID string, b batch, d *dispatch, build func() (string, error)) (string, error) {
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

// meetingRole classifies only a batch that actually wakes or continues the
// session. Membership or a meeting mentioned by a normal prompt is not enough.
func (a *deliveryState) meetingRole(client, id string, b batch) (string, error) {
	if b.counts() || !slices.Contains(a.o.Contract.Hook.Clients, client) {
		return "", nil
	}
	var ids []string
	for _, n := range b.news {
		if n.active {
			ids = append(ids, n.meetingID)
		}
	}
	for _, n := range b.earlierNews {
		if n.active {
			ids = append(ids, n.meetingID)
		}
	}
	for _, n := range b.notices {
		if n.Wakes {
			ids = append(ids, n.MeetingID)
		}
	}
	if len(ids) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	var seat bool
	err = a.storage.db().QueryRowContext(bg, `SELECT EXISTS (SELECT 1 FROM meetings
		WHERE id IN (SELECT value FROM json_each(?)) AND seat_member_id = ?)`, string(raw), id).Scan(&seat)
	if err != nil {
		return "", err
	}
	if seat {
		return meetingSeat, nil
	}
	return meetingMember, nil
}
