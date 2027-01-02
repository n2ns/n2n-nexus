package agents

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/attachments"
	"nexus/host/internal/store"
)

// Event types (EventTypes in contract/errors.json). The host says what has happened and keeps what a
// device reports of it. Whether to ring, read it aloud or show it is the program's to decide.
const (
	questionEvent = "question"
	approvalEvent = "approval"
	planEvent     = "plan"
	draftEvent    = "draft"
	taskEvent     = "task"
	commandEvent  = "command"
	silentEvent   = "silent"
	quotaEvent    = "quota"
	workDoneEvent = "work_done"
	exitedEvent   = "exited"
)

// Why an event is not in the list any more (eventRemoved in contract/errors.json).
const (
	goneBack      = "back"
	goneEnded     = "ended"
	goneTakenBack = "taken_back"
	goneSeen      = "seen"
)

const (
	// atComputerFor: the user typed at a computer at most this long ago.
	atComputerFor = 10 * time.Minute
	// receiveTime is how long the devices have to report a question as received.
	receiveTime = 30 * time.Second
	claimTime   = 30 * time.Second
	ringTime    = 60 * time.Second
	// resumeTime is how long an answered call waits for a lost link.
	resumeTime = 90 * time.Second
)

type eventDevice struct {
	*api.Watch
	id     string
	phone  api.PhoneState
	limits api.Limits
	// events, atComputer and call are what the device was sent last.
	events     map[string][]byte
	atComputer bool
	call       []byte
}

type eventQueue struct {
	devices map[string]*eventDevice
	timer   *time.Timer
	// wake are the sessions to wake with what they were told in the running transaction.
	wake []string
}

type eventLast struct {
	State string `json:"state"`
	At    string `json:"at"`
}

type eventSession struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title"`
}

type event struct {
	ID       string     `json:"id"`
	Type     string     `json:"type"`
	Session  string     `json:"session"`
	Name     string     `json:"name"`
	Title    string     `json:"title"`
	Computer string     `json:"computer"`
	Client   string     `json:"client"`
	Text     string     `json:"text"`
	At       string     `json:"at"`
	Open     bool       `json:"open"`
	Seen     bool       `json:"seen"`
	Last     *eventLast `json:"last,omitempty"`

	TurnID    string         `json:"turnId,omitempty"`
	Options   []string       `json:"options,omitempty"`
	Confirm   bool           `json:"confirm,omitempty"`
	Approval  *approval      `json:"approval,omitempty"`
	MeetingID string         `json:"meetingId,omitempty"`
	DraftID   int64          `json:"draftId,omitempty"`
	Topic     string         `json:"topic,omitempty"`
	Seat      string         `json:"seat,omitempty"`
	TaskIDs   []string       `json:"taskIds,omitempty"`
	Status    string         `json:"status,omitempty"`
	Command   string         `json:"command,omitempty"`
	Since     string         `json:"since,omitempty"`
	InBack    bool           `json:"background,omitempty"`
	StallID   string         `json:"stallId,omitempty"`
	Actions   []string       `json:"actions,omitempty"`
	Tried     []string       `json:"tried,omitempty"`
	Clients   []string       `json:"clients,omitempty"`
	Sessions  []eventSession `json:"sessions,omitempty"`
	ResetsAt  string         `json:"resetsAt,omitempty"`

	at, since    int64
	rung, inCall bool
}

type activeCall struct {
	ID       string   `json:"id"`
	DeviceID string   `json:"deviceId"`
	State    string   `json:"state"`
	Events   []string `json:"events"`
	At       string   `json:"at"`
	expires  int64
}

func (q *eventQueue) stopTimer() {
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
}

func (q *eventQueue) busy() bool {
	for _, d := range q.devices {
		if *d.phone.Busy {
			return true
		}
	}
	return false
}

func (q *eventQueue) dnd() bool {
	for _, d := range q.devices {
		if *d.phone.DND {
			return true
		}
	}
	return false
}

func callTime(ms int64) string { return store.Local(store.ISO(time.UnixMilli(ms))) }

func (a *Agents) atComputer(now time.Time) bool {
	return !a.storage.typed.IsZero() && now.Sub(a.storage.typed) < atComputerFor
}

// usedPhone: the user has the phone in hand, whatever they typed at a computer before (mu held).
func (a *Agents) usedPhone() {
	if !a.storage.typed.IsZero() {
		a.storage.typed = time.Time{}
		a.notifyEvents()
	}
}

func (a *Agents) watchEvents(w *api.EventWatch) (*api.EventConnection, error) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	q := &a.events
	if q.devices == nil {
		q.devices = make(map[string]*eventDevice)
	}
	if err := a.storage.keepLimits(a.storage.db(), w.DeviceID, w.Limits); err != nil {
		return nil, err
	}
	old := q.devices[w.DeviceID]
	d := &eventDevice{Watch: &w.Watch, id: w.DeviceID, phone: w.Phone, limits: w.Limits}
	q.devices[d.id] = d
	if err := a.updateEvents(d); err != nil {
		delete(q.devices, d.id)
		if old != nil {
			q.devices[d.id] = old
		}
		return nil, err
	}
	if old != nil {
		old.End()
	}
	return &api.EventConnection{
		Close: func() {
			a.mu.Lock()
			defer a.unlockAndNotifyPeers()
			if q.devices[d.id] != d {
				return
			}
			delete(q.devices, d.id)
			if a.closed {
				return
			}
			_, err := a.storage.db().Exec("UPDATE call_line SET expires=? WHERE device=? AND state='answered'", a.o.Clock.Now().Add(resumeTime).UnixMilli(), d.id)
			a.logErr("release call", err)
			a.notifyEvents()
		},
		Do: func(r api.EventRequest, reply func(int, any)) {
			a.mu.Lock()
			defer a.unlockAndNotifyPeers()
			if a.closed || q.devices[d.id] != d {
				reply(409, map[string]any{"ok": false, "error": "Device link replaced"})
				return
			}
			a.doEvent(d, r, reply)
		},
	}, nil
}

func (a *conversationStore) keepLimits(q querier, device string, limits api.Limits) error {
	raw, err := json.Marshal(limits)
	if err == nil {
		_, err = q.ExecContext(bg, "INSERT INTO event_devices(id,limits) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET limits=excluded.limits", device, string(raw))
	}
	return err
}

// commandLimit is the shortest time after which a device wants to hear of a command, 0 for none.
func (a *conversationStore) commandLimit() (time.Duration, error) {
	var minutes sql.NullInt64
	err := a.db().QueryRowContext(bg, "SELECT MIN(json_extract(limits,'$.command')) FROM event_devices").Scan(&minutes)
	return time.Duration(minutes.Int64) * time.Minute, err
}

// notifyEvents sends each device what has changed for it (mu held, outside a transaction).
func (a *Agents) notifyEvents() {
	if a.closed {
		return
	}
	if err := a.updateEvents(nil); err != nil {
		a.logErr("update events", err)
		for _, d := range a.events.devices {
			d.End()
		}
	}
}

// eventRow is what putEvent writes.
type eventRow struct {
	id, session, kind, status, task, turn, text string
	data                                        any
	at                                          time.Time
}

// putEvent adds an event, or brings a known one anew when its words or its status are new, or with again.
func putEvent(q querier, e eventRow, again bool, now time.Time) error {
	data := []byte("{}")
	if e.data != nil {
		var err error
		if data, err = json.Marshal(e.data); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(bg, `INSERT INTO user_events(id,session_id,type,status,task_id,turn_id,text,data,at,due) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)
		ON CONFLICT(id) DO UPDATE SET type=?3,status=?4,task_id=?5,text=?7,data=?8,at=MAX(?9,user_events.at+1),due=?10,
			held=0,seen=0,rung=0,state='',state_at=0,told='',gone=''
		WHERE ?11 OR user_events.gone='`+goneTakenBack+`' OR user_events.status!=?4 OR user_events.text!=?7`,
		e.id, e.session, e.kind, e.status, e.task, e.turn, e.text, string(data), e.at.UnixMilli(), now.UnixMilli(), again)
	return err
}

// removeEvent takes an event out of the list (mu held).
func (a *Agents) removeEvent(key, reason string) {
	if key == "" {
		return
	}
	n, err := store.Affected(a.storage.db().ExecContext(bg, "UPDATE user_events SET gone=? WHERE id=? AND gone=''", reason, key))
	a.logErr("remove event", err)
	if n > 0 {
		a.storage.logCall(key, "removed: %s", reason)
		a.notifyEvents()
	}
}

// approvalChanged keeps the event of an approval that was opened or, with a reason, closed (mu held).
func (a *Agents) approvalChanged(p *approval, reason string) {
	switch reason {
	case "":
		a.logErr("approval event", a.keepApprovalEvent(p))
		a.notifyEvents()
	case goneAnswered, goneComputer:
		a.removeEvent(p.ID, goneAnswered)
	default:
		a.removeEvent(p.ID, goneEnded)
	}
	a.windowEvent(p.Session)
}

// A hook asks again under the same ID after a restart of the host, which makes it no new event.
func (a *Agents) keepApprovalEvent(p *approval) error {
	kind := approvalEvent
	if p.Kind == "plan" {
		kind = planEvent
	}
	_, err := a.storage.db().ExecContext(bg, `INSERT INTO user_events(id,session_id,type,text,at,due) VALUES(?1,?2,?3,?4,?5,?5)
		ON CONFLICT(id) DO UPDATE SET gone=''`, p.ID, p.Session, kind,
		fmt.Sprintf(a.o.Contract.Hook.Texts.StallApprovalCall, cmp.Or(p.Title, p.Name)), p.asked.UnixMilli())
	return err
}

// windowEvent keeps the event of a Codex session that waits in its window for what no approval tells (mu held).
func (a *Agents) windowEvent(id string) {
	s := a.stalls.sessions[id]
	if s == nil {
		return
	}
	open := !s.awaiting.IsZero() && !slices.ContainsFunc(a.approvals.asked, func(p *approval) bool { return p.Session == id })
	if open == s.window {
		return
	}
	s.window = open
	key := "window:" + id
	if !open {
		a.removeEvent(key, goneAnswered)
		return
	}
	session, err := getSession(a.storage.db(), id)
	if err == nil && session != nil {
		text := fmt.Sprintf(a.o.Contract.Hook.Texts.StallApprovalCall, cmp.Or(session.Title, session.Name))
		err = putEvent(a.storage.db(), eventRow{id: key, session: id, kind: approvalEvent, text: text, at: s.awaiting}, true, a.o.Clock.Now())
	}
	a.logErr("approval event", err)
	a.notifyEvents()
}

// restoreEvents: what an approval waits for was only in memory. Its hook asks again.
func (a *Agents) restoreEvents() error {
	if _, err := a.storage.db().ExecContext(bg, "UPDATE user_events SET gone=? WHERE type IN (?,?) AND gone=''", goneEnded, approvalEvent, planEvent); err != nil {
		return err
	}
	for _, p := range a.approvals.asked {
		if err := a.keepApprovalEvent(p); err != nil {
			return err
		}
	}
	// The phone of an answered call needs the time to connect again.
	_, err := a.storage.db().ExecContext(bg, "UPDATE call_line SET expires=? WHERE state='answered'", a.o.Clock.Now().Add(resumeTime).UnixMilli())
	return err
}

func currentCall(tx *sql.Tx) (*activeCall, error) {
	var c activeCall
	var at int64
	err := tx.QueryRow("SELECT id,device,state,expires,at FROM call_line").Scan(&c.ID, &c.DeviceID, &c.State, &c.expires, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.At = callTime(at)
	rows, err := tx.Query("SELECT id FROM user_events WHERE in_call=1 ORDER BY at,rowid")
	c.Events, err = store.Append([]string{}, rows, err, store.ScanString)
	return &c, err
}

// reported keeps the state that a device reported of the events that match, and tells their sessions
// what concerns them.
func (a *Agents) reported(tx *sql.Tx, state string, now time.Time, where string, args ...any) error {
	rows, err := tx.Query("SELECT id,session_id,type,text,told FROM user_events WHERE "+where, args...)
	type row struct{ id, session, kind, text, told string }
	list, err := store.Append([]row{}, rows, err, func(rows *sql.Rows) (row, error) {
		var r row
		return r, rows.Scan(&r.id, &r.session, &r.kind, &r.text, &r.told)
	})
	if err != nil {
		return err
	}
	for _, r := range list {
		if state != "unreachable" {
			if _, err := tx.Exec("UPDATE user_events SET state=?,state_at=? WHERE id=?", state, now.UnixMilli(), r.id); err != nil {
				return err
			}
		}
		if r.kind != questionEvent && r.kind != workDoneEvent || r.told == state {
			continue
		}
		texts := a.o.Contract.Hook.Texts
		text, wakes := "", false
		switch state {
		case "unreachable":
			text = texts.CallUnreachable
		case "busy":
			text = texts.CallBusy
		case "answered":
			text = texts.CallAnswered
		case "missed":
			text, wakes = texts.CallMissed, true
		case "declined":
			text, wakes = texts.CallDeclined, true
		case "received":
			if r.told != "unreachable" {
				continue
			}
			text = texts.CallReceived
		default:
			continue
		}
		// What it has not been shown yet is replaced.
		n, err := store.Affected(tx.Exec("DELETE FROM agent_notices WHERE "+pendingResult+" AND json_extract(data,'$.eventId')=?", r.session, r.id))
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE user_events SET told=? WHERE id=?", state, r.id); err != nil {
			return err
		}
		if state == "received" && n > 0 {
			continue
		}
		about := texts.CallAboutWork
		if r.kind == questionEvent {
			about = r.text
		}
		text = fmt.Sprintf(text, about)
		if a.events.dnd() {
			text += " " + texts.CallDnd
		}
		if err := a.storage.addNotice(tx, r.session, text, api.NoticeData{Type: api.NoticeCallResult, EventID: r.id, State: state, Quiet: !wakes}, now); err != nil {
			return err
		}
		a.storage.logCall(r.id, "the session is told: %s", state)
		if wakes {
			a.events.wake = append(a.events.wake, r.session)
		}
	}
	return nil
}

// pendingResult selects what reported tells a session and it has not been shown.
const pendingResult = "session_id=? AND notified_at IS NULL AND json_extract(data,'$.type')='" + api.NoticeCallResult + "'"

// finishCall ends the call: missed or declined, "ended" after the answer, or "" when it never came to ring
// or the line was taken before the answer, so that its events can be claimed again.
func (a *Agents) finishCall(tx *sql.Tx, c *activeCall, state string, now time.Time) error {
	if state == "missed" || state == "declined" {
		if err := a.reported(tx, state, now, "in_call=1"); err != nil {
			return err
		}
	}
	if state == "missed" {
		if _, err := tx.Exec("INSERT OR IGNORE INTO event_repeats(event_id,device,kind,due,done) SELECT id,?,'missed',?,0 FROM user_events WHERE in_call=1", c.DeviceID, now.UnixMilli()); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("UPDATE user_events SET in_call=0,rung=MAX(rung,?) WHERE in_call=1", state != ""); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM call_line")
	return err
}

// Advance persisted deadlines before every request and every list.
func (a *Agents) advanceEvents(tx *sql.Tx, now time.Time) error {
	if err := a.releaseHeld(tx, now.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE user_events SET gone=? WHERE type=? AND gone='' AND json_extract(data,'$.reset')<=?", goneBack, quotaEvent, now.UnixMilli()); err != nil {
		return err
	}
	if err := takeDrafts(tx); err != nil {
		return err
	}
	// What a call was about was answered elsewhere, or is over.
	if _, err := tx.Exec("UPDATE user_events SET in_call=0 WHERE in_call=1 AND gone!='' AND NOT EXISTS(SELECT 1 FROM call_line WHERE state='answered')"); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM call_line WHERE state!='answered' AND NOT EXISTS(SELECT 1 FROM user_events WHERE in_call=1)"); err != nil {
		return err
	}
	c, err := currentCall(tx)
	if err != nil {
		return err
	}
	if c != nil && now.UnixMilli() >= c.expires {
		switch {
		case c.State == "claimed":
			err = a.finishCall(tx, c, "", now)
		case c.State == "ringing":
			err = a.finishCall(tx, c, "missed", now)
		case a.events.devices[c.DeviceID] == nil:
			// What the user has heard is not known.
			err = a.finishCall(tx, c, "ended", now)
		}
		if err != nil {
			return err
		}
	}
	return a.reported(tx, "unreachable", now, unreceived+" AND due<=?", now.Add(-receiveTime).UnixMilli())
}

// unreceived selects what a session made with call_user and no device has reported yet.
const unreceived = "gone='' AND held=0 AND state='' AND told='' AND type IN ('" + questionEvent + "','" + workDoneEvent + "')"

// takeDrafts follows the formal drafts of the meetings in which a session holds the user's seat.
func takeDrafts(tx *sql.Tx) error {
	const current = `FROM meetings m JOIN meeting_messages p ON p.id=m.current_proposal_id JOIN agent_sessions s ON s.id=m.seat_member_id WHERE m.status='active'`
	if _, err := tx.Exec(`INSERT INTO user_events(id,session_id,type,text,data,at)
		SELECT 'draft:'||m.id||':'||p.seq,s.id,'` + draftEvent + `',p.text,json_object('meetingId',m.id,'draftId',p.seq,'topic',m.topic,'seat',s.id),
			CAST(ROUND(unixepoch(p.timestamp,'subsec')*1000) AS INTEGER) ` + current + `
		ON CONFLICT(id) DO UPDATE SET session_id=excluded.session_id,data=excluded.data WHERE user_events.data!=excluded.data`); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE user_events SET gone=CASE WHEN EXISTS(SELECT 1 FROM meeting_agenda g WHERE g.meeting_id=json_extract(data,'$.meetingId')
		AND g.draft_id=json_extract(data,'$.draftId') AND g.outcome IS NOT NULL) THEN '` + goneAnswered + `' ELSE '` + goneEnded + `' END
		WHERE type='` + draftEvent + `' AND gone='' AND id NOT IN (SELECT 'draft:'||m.id||':'||p.seq ` + current + `)`)
	return err
}

// listEvents returns what is in the list, oldest first.
func (a *Agents) listEvents(tx *sql.Tx) ([]*event, error) {
	stalls, err := a.stallItemsIn(tx, "1")
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT e.id,e.type,e.session_id,s.name,s.title,s.hostname,s.client,e.text,e.at,e.seen,e.status,e.turn_id,e.options,e.confirm,
		e.data,e.state,e.state_at,e.rung,e.in_call,(SELECT json_group_array(task_id) FROM call_work w WHERE w.work_id=e.id)
		FROM user_events e JOIN agent_sessions s ON s.id=e.session_id WHERE e.gone='' AND e.held=0 ORDER BY e.at,e.rowid`)
	list, err := store.Append([]*event{}, rows, err, func(rows *sql.Rows) (*event, error) {
		e := &event{}
		var options, data, state, tasks string
		var stateAt int64
		if err := rows.Scan(&e.ID, &e.Type, &e.Session, &e.Name, &e.Title, &e.Computer, &e.Client, &e.Text, &e.at, &e.Seen, &e.Status, &e.TurnID, &options, &e.Confirm,
			&data, &state, &stateAt, &e.rung, &e.inCall, &tasks); err != nil {
			return e, err
		}
		e.At = callTime(e.at)
		if state != "" {
			e.Last = &eventLast{state, callTime(stateAt)}
		}
		if options != "" {
			if err := json.Unmarshal([]byte(options), &e.Options); err != nil {
				return e, err
			}
		}
		switch e.Type {
		case questionEvent:
			e.Open = true
		case approvalEvent, planEvent:
			e.Open = true
			if p := a.approvals.findApproval(e.ID); p != nil {
				// The links encode it later.
				given := *p
				e.Approval = &given
			}
		case taskEvent, workDoneEvent:
			e.Open = e.Status == "blocked"
			return e, json.Unmarshal([]byte(tasks), &e.TaskIDs)
		case draftEvent, quotaEvent:
			e.Open = e.Type == draftEvent
			return e, json.Unmarshal([]byte(data), e)
		case commandEvent, silentEvent:
			i := slices.IndexFunc(stalls, func(s stallItem) bool { return stallKey(s.ID) == e.ID })
			if i < 0 {
				return nil, nil
			}
			s := stalls[i]
			e.StallID, e.Command, e.Since, e.Actions, e.Tried, e.Clients, e.since = s.ID, s.Command, s.Since, s.Actions, s.Tried, s.Clients, s.since
			if of := a.stalls.sessions[e.Session]; of != nil && of.commands[s.commandID] != nil {
				e.InBack = of.commands[s.commandID].background
			}
			// A command in the background, such as a development server, keeps nobody waiting.
			e.Open = !e.InBack
		}
		return e, nil
	})
	return slices.DeleteFunc(list, func(e *event) bool { return e == nil }), err
}

func minutes(n int) int64 { return (time.Duration(n) * time.Minute).Milliseconds() }

// repeats names the events that d gets again now, and calls schedule with the times of the next ones. An
// event that comes to the device for the first time is noted for it.
func repeats(tx *sql.Tx, d *eventDevice, list []*event, now int64, schedule func(int64)) ([]string, error) {
	rows, err := tx.Query("SELECT event_id,kind,due,done FROM event_repeats WHERE device=?", d.id)
	type key struct{ id, kind string }
	type mark struct {
		key
		due  int64
		done bool
	}
	marks, err := store.Append([]mark{}, rows, err, func(rows *sql.Rows) (mark, error) {
		var m mark
		return m, rows.Scan(&m.id, &m.kind, &m.due, &m.done)
	})
	if err != nil {
		return nil, err
	}
	known := map[key]mark{}
	for _, m := range marks {
		known[m.key] = m
	}
	note := func(id, kind string, due int64, done bool) error {
		_, err := tx.Exec("INSERT OR REPLACE INTO event_repeats(event_id,device,kind,due,done) VALUES(?,?,?,?,?)", id, d.id, kind, due, done)
		return err
	}
	again := []string{}
	for _, e := range list {
		sent, was := known[key{e.ID, "sent"}]
		if !was {
			sent.due = now
			if err := note(e.ID, "sent", now, false); err != nil {
				return nil, err
			}
		}
		due := false
		at := func(ms int64, done func() error) error {
			if ms > now {
				schedule(ms)
				return nil
			}
			due = true
			return done()
		}
		limit := 0
		switch e.Type {
		case approvalEvent, planEvent:
			limit = d.limits.Approval
		case questionEvent:
			limit = d.limits.Question
		case draftEvent:
			limit = d.limits.Draft
		}
		if _, done := known[key{e.ID, "limit"}]; limit > 0 && !done {
			if err := at(e.at+minutes(limit), func() error { return note(e.ID, "limit", now, true) }); err != nil {
				return nil, err
			}
		}
		missed, was := known[key{e.ID, "missed"}]
		if !was && !sent.done {
			missed, was = sent, true
		}
		if d.limits.Missed > 0 && was && !missed.done {
			if err := at(missed.due+minutes(d.limits.Missed), func() error { return note(e.ID, "missed", now, true) }); err != nil {
				return nil, err
			}
		}
		if later, was := known[key{e.ID, "later"}]; was {
			if err := at(later.due, func() error {
				_, err := tx.Exec("DELETE FROM event_repeats WHERE event_id=? AND device=? AND kind='later'", e.ID, d.id)
				return err
			}); err != nil {
				return nil, err
			}
		}
		if due {
			again = append(again, e.ID)
			if _, err := tx.Exec("UPDATE user_events SET rung=0 WHERE id=?", e.ID); err != nil {
				return nil, err
			}
		}
	}
	return again, nil
}

// updateEvents sends each device what has changed for it, joining the whole list, and sets the timer for
// what changes by itself. The timer runs without a phone too: a session learns that nobody was reached.
func (a *Agents) updateEvents(joining *eventDevice) error {
	q := &a.events
	now := a.o.Clock.Now()
	ms := now.UnixMilli()
	var next int64
	schedule := func(at int64) {
		if next == 0 || at < next {
			next = at
		}
	}
	type change struct {
		ids   []string
		view  map[string][]byte
		again []string
		gone  map[string]string
	}
	changes := map[*eventDevice]*change{}
	var call []byte
	q.wake = nil
	err := a.storage.tx(func(tx *sql.Tx) error {
		if err := a.advanceEvents(tx, now); err != nil {
			return err
		}
		list, err := a.listEvents(tx)
		if err != nil {
			return err
		}
		for _, d := range q.devices {
			c := &change{view: map[string][]byte{}, gone: map[string]string{}}
			changes[d] = c
			var visible []*event
			for _, e := range list {
				if e.Type == commandEvent {
					if d.limits.Command == 0 {
						continue
					}
					if at := e.since + minutes(d.limits.Command); at > ms {
						schedule(at)
						continue
					}
				}
				raw, err := json.Marshal(e)
				if err != nil {
					return err
				}
				visible = append(visible, e)
				c.ids = append(c.ids, e.ID)
				c.view[e.ID] = raw
			}
			if c.again, err = repeats(tx, d, visible, ms, schedule); err != nil {
				return err
			}
			for id := range d.events {
				if c.view[id] != nil {
					continue
				}
				var reason string
				if err := tx.QueryRow("SELECT gone FROM user_events WHERE id=?", id).Scan(&reason); errors.Is(err, sql.ErrNoRows) {
					reason = goneEnded
				} else if err != nil {
					return err
				}
				c.gone[id] = cmp.Or(reason, goneTakenBack)
			}
		}
		c, err := currentCall(tx)
		if err != nil {
			return err
		}
		if c != nil {
			if c.State != "answered" || q.devices[c.DeviceID] == nil {
				schedule(c.expires)
			}
			if call, err = json.Marshal(c); err != nil {
				return err
			}
		}
		var due sql.NullInt64
		// A call held back past its time waits for its session to stop.
		if err := tx.QueryRow("SELECT MIN(MAX(due,?)) FROM user_events WHERE held=?", now.Add(15*time.Second).UnixMilli(), callGoesOn).Scan(&due); err != nil {
			return err
		}
		if due.Valid {
			schedule(due.Int64)
		}
		if err := tx.QueryRow("SELECT MIN(due) FROM user_events WHERE " + unreceived).Scan(&due); err != nil {
			return err
		}
		if due.Valid {
			schedule(due.Int64 + receiveTime.Milliseconds())
		}
		if err := tx.QueryRow("SELECT MIN(json_extract(data,'$.reset')) FROM user_events WHERE type=? AND gone=''", quotaEvent).Scan(&due); err != nil {
			return err
		}
		if due.Valid {
			schedule(due.Int64)
		}
		return nil
	})
	if err != nil {
		return err
	}
	atComputer := a.atComputer(now)
	if atComputer && len(q.devices) > 0 {
		schedule(a.storage.typed.Add(atComputerFor).UnixMilli())
	}
	for d, c := range changes {
		body := map[string]any{}
		if d == joining {
			events := []json.RawMessage{}
			for _, id := range c.ids {
				events = append(events, c.view[id])
			}
			body["events"], body["atComputer"] = events, atComputer
			if call != nil {
				body["call"] = json.RawMessage(call)
			}
			d.Snapshot(body)
			body = map[string]any{}
		} else {
			var upsert []json.RawMessage
			for _, id := range c.ids {
				if !bytes.Equal(d.events[id], c.view[id]) {
					upsert = append(upsert, c.view[id])
				}
			}
			if upsert != nil {
				body["upsert"] = upsert
			}
			var removed []map[string]string
			for id, reason := range c.gone {
				removed = append(removed, map[string]string{"id": id, "reason": reason})
			}
			if removed != nil {
				body["removed"] = removed
			}
			if atComputer != d.atComputer {
				body["atComputer"] = atComputer
			}
			if !bytes.Equal(call, d.call) {
				body["call"] = nil
				if call != nil {
					body["call"] = json.RawMessage(call)
				}
			}
		}
		if len(c.again) > 0 {
			body["repeat"] = c.again
		}
		if len(body) > 0 {
			d.Delta(body)
		}
		d.events, d.atComputer, d.call = c.view, atComputer, call
	}
	q.stopTimer()
	if next != 0 {
		q.timer = time.AfterFunc(time.UnixMilli(next).Sub(now), func() {
			a.mu.Lock()
			defer a.unlockAndNotifyPeers()
			a.notifyEvents()
		})
	}
	a.waiters.wake(q.wake...)
	return nil
}

// eventRefusal is an error with the answer that the device gets.
type eventRefusal struct {
	status int
	reason string
}

func (e eventRefusal) Error() string { return e.reason }

var (
	errEventInput   = eventRefusal{400, "Invalid action or missing fields"}
	errEventUnknown = eventRefusal{410, "Unknown event"}
	errCallConflict = eventRefusal{409, "This device has no such call, or the call is past that"}
	errLineBusy     = eventRefusal{409, "line"}
	errEventTaken   = eventRefusal{409, "taken"}
)

// doEvent carries out one request of a device and answers it before the others learn of it.
func (a *Agents) doEvent(d *eventDevice, r api.EventRequest, reply func(int, any)) {
	now := a.o.Clock.Now()
	answer := map[string]any{"ok": true}
	a.events.wake = nil
	err := a.storage.tx(func(tx *sql.Tx) error {
		if err := a.advanceEvents(tx, now); err != nil {
			return err
		}
		switch {
		case r.Limits != nil:
			return a.storage.keepLimits(tx, d.id, *r.Limits)
		case r.State != nil:
			return a.takeState(tx, d, *r.State, now)
		case r.Snooze != nil:
			if !slices.Contains([]int{5, 10, 30}, r.Snooze.Minutes) {
				return errEventInput
			}
			n, err := store.Affected(tx.Exec(`INSERT OR REPLACE INTO event_repeats(event_id,device,kind,due,done)
				SELECT id,?,'later',?,0 FROM user_events WHERE id=? AND gone='' AND held=0`, d.id, now.UnixMilli()+minutes(r.Snooze.Minutes), r.Snooze.EventID))
			if err == nil && n == 0 {
				err = errEventUnknown
			}
			if err != nil {
				return err
			}
			// The user has dealt with it for now: no phone goes on ringing for it, and its session is told nothing.
			_, err = tx.Exec(`UPDATE user_events SET in_call=0,rung=1,state=CASE state WHEN 'ringing' THEN 'received' ELSE state END
				WHERE id=? AND (in_call=0 OR NOT EXISTS(SELECT 1 FROM call_line WHERE state='answered'))`, r.Snooze.EventID)
			return err
		case r.Call != nil:
			if err := a.callAction(tx, d, *r.Call, now); err != nil {
				return err
			}
			c, err := currentCall(tx)
			answer = map[string]any{"call": c}
			return err
		}
		return nil
	})
	wake := a.events.wake
	var refused eventRefusal
	switch {
	case errors.As(err, &refused):
		body := map[string]any{"ok": false, "error": refused.reason}
		if refused == errLineBusy || refused == errEventTaken {
			body["reason"] = refused.reason
		}
		reply(refused.status, body)
	case err != nil:
		a.logErr("event request", err)
		reply(500, map[string]any{"ok": false, "error": "Could not update the events"})
	default:
		switch {
		case r.Phone != nil:
			d.phone = *r.Phone
		case r.Limits != nil:
			d.limits = *r.Limits
		case r.Call != nil:
			a.storage.logCall(cmp.Or(r.Call.CallID, "line"), "%s by %s", r.Call.Action, d.id)
			if r.Call.Action == "return" {
				busy := true
				d.phone.Busy = &busy
			}
		}
		reply(200, answer)
		if r.State != nil && r.State.State == "seen" && !r.State.Auto || r.Snooze != nil ||
			r.Call != nil && (r.Call.Action == "answered" || r.Call.Action == "declined") {
			a.usedPhone()
		}
		a.waiters.wake(wake...)
	}
	a.notifyEvents()
}

func (a *Agents) takeState(tx *sql.Tx, d *eventDevice, r api.EventState, now time.Time) error {
	if !slices.Contains([]string{"received", "busy", "missed", "seen"}, r.State) {
		return errEventInput
	}
	var gone string
	err := tx.QueryRow("SELECT gone FROM user_events WHERE id=?", r.EventID).Scan(&gone)
	if errors.Is(err, sql.ErrNoRows) {
		return keepSaid(tx, r.EventID, r.State == "seen", now)
	}
	if err != nil || gone != "" {
		return err
	}
	switch r.State {
	case "received":
		if _, err := tx.Exec("UPDATE event_repeats SET done=1 WHERE event_id=? AND device=? AND kind='sent'", r.EventID, d.id); err != nil {
			return err
		}
		// Another device may have reported more by now.
		return a.reported(tx, "received", now, "id=? AND state=''", r.EventID)
	case "busy":
		return a.reported(tx, "busy", now, "id=?", r.EventID)
	case "missed":
		// It did not ring here. Another device can still ring for it, or is about to.
		if _, err := tx.Exec("INSERT OR IGNORE INTO event_repeats(event_id,device,kind,due,done) VALUES(?,?,'missed',?,0)", r.EventID, d.id, now.UnixMilli()); err != nil {
			return err
		}
		return a.reported(tx, "missed", now, "id=? AND in_call=0", r.EventID)
	}
	return a.seen(tx, r.EventID)
}

// seen: an open event stays until it is answered.
func (a *Agents) seen(tx *sql.Tx, ids ...string) error {
	list, err := a.listEvents(tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		gone := goneSeen
		if slices.ContainsFunc(list, func(e *event) bool { return e.ID == id && e.Open }) {
			gone = ""
		}
		if _, err := tx.Exec("UPDATE user_events SET seen=1,gone=? WHERE id=? AND gone=''", gone, id); err != nil {
			return err
		}
	}
	return nil
}

// keepSaid keeps that a device has the words of a turn or a file, and that the user has looked at them.
func keepSaid(tx *sql.Tx, id string, seen bool, now time.Time) error {
	var known bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM chat_events WHERE json_extract(payload,'$.turn.id')=?1)
		OR EXISTS(SELECT 1 FROM module_data WHERE module=?2 AND key='meta/'||?1)`, id, attachments.Module).Scan(&known); err != nil {
		return err
	}
	if !known {
		return errEventUnknown
	}
	_, err := tx.Exec("INSERT INTO said_states(id,seen,at) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET seen=MAX(seen,excluded.seen)", id, seen, now.UnixMilli())
	return err
}

func (a *Agents) callAction(tx *sql.Tx, d *eventDevice, r api.CallAction, now time.Time) error {
	c, err := currentCall(tx)
	if err != nil {
		return err
	}
	if r.Action == "claim" {
		if len(r.EventIDs) == 0 {
			return errEventInput
		}
		if c != nil || a.events.busy() {
			return errLineBusy
		}
		ids, err := json.Marshal(r.EventIDs)
		if err != nil {
			return err
		}
		n, err := store.Affected(tx.Exec("UPDATE user_events SET in_call=1 WHERE gone='' AND held=0 AND rung=0 AND id IN (SELECT value FROM json_each(?))", string(ids)))
		if err != nil {
			return err
		}
		if n == 0 {
			return errEventTaken
		}
		_, err = tx.Exec("INSERT INTO call_line(slot,id,device,state,expires,at) VALUES(1,?,?,'claimed',?,?)", uuid.NewString(), d.id, now.Add(claimTime).UnixMilli(), now.UnixMilli())
		return err
	}
	if !slices.Contains([]string{"ringing", "answered", "missed", "declined", "ended", "return"}, r.Action) || strings.TrimSpace(r.CallID) == "" {
		return errEventInput
	}
	if c == nil || c.ID != r.CallID || c.DeviceID != d.id || (c.State == "answered") != (r.Action == "ended") && r.Action != c.State {
		return errCallConflict
	}
	if c.State == r.Action {
		return nil
	}
	switch r.Action {
	case "ringing", "answered":
		if err := a.reported(tx, r.Action, now, "in_call=1"); err != nil {
			return err
		}
		lease := ringTime
		if r.Action == "answered" {
			lease = resumeTime
		}
		_, err = tx.Exec("UPDATE call_line SET state=?,expires=?", r.Action, now.Add(lease).UnixMilli())
		return err
	case "ended":
		heard := c.Events
		if r.EventIDs != nil {
			heard = slices.DeleteFunc(r.EventIDs, func(id string) bool { return !slices.Contains(c.Events, id) })
		}
		if err := a.seen(tx, heard...); err != nil {
			return err
		}
		return a.finishCall(tx, c, "ended", now)
	case "return":
		return a.finishCall(tx, c, "", now)
	}
	return a.finishCall(tx, c, r.Action, now)
}
