package agents

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"nexus/host/internal/api"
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
	target
}

func callTime(ms int64) string { return store.Local(store.ISO(time.UnixMilli(ms))) }

// eventRow is what putEvent writes.
type eventRow struct {
	id, session, kind, status, task, turn, text string
	data                                        any
	at                                          time.Time
	to                                          target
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
	_, err := q.ExecContext(bg, `INSERT INTO user_events(id,session_id,type,status,task_id,turn_id,text,data,at,due,device,for_main) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?12,?13)
		ON CONFLICT(id) DO UPDATE SET type=?3,status=?4,task_id=?5,text=?7,data=?8,at=MAX(?9,user_events.at+1),due=?10,device=?12,for_main=?13,
			held=0,seen=0,rung=0,state='',state_at=0,told='',gone=''
		WHERE ?11 OR user_events.gone='`+goneTakenBack+`' OR user_events.status!=?4 OR user_events.text!=?7`,
		e.id, e.session, e.kind, e.status, e.task, e.turn, e.text, string(data), e.at.UnixMilli(), now.UnixMilli(), again, e.to.device, e.to.main)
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

// listEvents returns what is in the list, oldest first.
func (a *Agents) listEvents(tx *sql.Tx) ([]*event, error) {
	stalls, err := a.stallItemsIn(tx, "1")
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT e.id,e.type,e.session_id,s.name,s.title,s.hostname,s.client,e.text,e.at,e.seen,e.status,e.turn_id,e.options,e.confirm,
		e.data,e.state,e.state_at,e.rung,e.in_call,e.device,e.for_main,(SELECT json_group_array(task_id) FROM call_work w WHERE w.work_id=e.id)
		FROM user_events e JOIN agent_sessions s ON s.id=e.session_id WHERE e.gone='' AND e.held=0 ORDER BY e.at,e.rowid`)
	list, err := store.Append([]*event{}, rows, err, func(rows *sql.Rows) (*event, error) {
		e := &event{}
		var options, data, state, tasks string
		var stateAt int64
		if err := rows.Scan(&e.ID, &e.Type, &e.Session, &e.Name, &e.Title, &e.Computer, &e.Client, &e.Text, &e.at, &e.Seen, &e.Status, &e.TurnID, &options, &e.Confirm,
			&data, &state, &stateAt, &e.rung, &e.inCall, &e.device, &e.main, &tasks); err != nil {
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

// reported keeps the state that a device reported of the events that match, and tells their sessions
// what concerns them.
func (a *Agents) reported(tx *sql.Tx, state string, now time.Time, where string, args ...any) error {
	rows, err := tx.Query("SELECT id,session_id,type,text,told,device,for_main FROM user_events WHERE "+where, args...)
	type row struct {
		id, session, kind, text, told string
		target
	}
	list, err := store.Append([]row{}, rows, err, func(rows *sql.Rows) (row, error) {
		var r row
		return r, rows.Scan(&r.id, &r.session, &r.kind, &r.text, &r.told, &r.device, &r.main)
	})
	if err != nil {
		return err
	}
	primary, err := primaryPhone(tx)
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
		if a.events.dnd(r.at(primary)) {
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

// unreceived selects what a session made with call_user and no device has reported yet.
const unreceived = "gone='' AND held=0 AND state='' AND told='' AND type IN ('" + questionEvent + "','" + workDoneEvent + "')"
