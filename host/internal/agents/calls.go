package agents

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

type callDevice struct {
	*api.Watch
	busy bool
}

type callQueue struct {
	devices  map[string]*callDevice
	previous *callState
	// logged is what the log last said of each item that waits for a phone.
	logged map[string]string
	timer  *time.Timer
}

type callDetails struct {
	Session  string `json:"session"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Computer string `json:"computer"`
	Client   string `json:"client"`
	Reason   string `json:"reason"`
	Text     string `json:"text"`
	At       string `json:"at"`
}
type callItem struct {
	callDetails
	ID string `json:"id"`
	// Options are the answers the session offers, in its words.
	Options []string `json:"options,omitempty"`
	// Confirm: it waits only for the user's go-ahead.
	Confirm bool   `json:"confirm,omitempty"`
	TaskID  string `json:"taskId,omitempty"`
	TurnID  string `json:"turnId,omitempty"`
	DueAt   string `json:"dueAt"`
	State   string `json:"state"`
	// Open: the user has to decide it. Rung: it does not ring again by itself.
	Open bool `json:"open"`
	Rung bool `json:"rung"`
	Seen bool `json:"seen"`
}
type activeCall struct {
	callDetails
	ID       string   `json:"id"`
	DeviceID string   `json:"deviceId"`
	State    string   `json:"state"`
	ItemIDs  []string `json:"itemIds"`
	// Items are the matters of the call, each with its own session: an answer goes to that one.
	Items   []callItem `json:"items"`
	expires int64
}
type callState struct {
	Busy  bool        `json:"busy"`
	Items []callItem  `json:"items"`
	Call  *activeCall `json:"call,omitempty"`
}

func (q *callQueue) stopTimer() {
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
}

func (a *Agents) watchCalls(w *api.Watch, id string, busy bool) (*api.CallConnection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := &a.calls
	if q.devices == nil {
		q.devices = make(map[string]*callDevice)
	}
	old := q.devices[id]
	// If this was the last link, no timer ran during its absence. Expire
	// disconnected conversations before this device counts as present again.
	if len(q.devices) == 0 {
		if err := a.storage.tx(func(tx *sql.Tx) error { return a.advanceCalls(tx, a.o.Clock.Now().UnixMilli()) }); err != nil {
			return nil, err
		}
	}
	d := &callDevice{w, busy}
	q.devices[id] = d
	if err := a.updateCalls(d); err != nil {
		delete(q.devices, id)
		if old != nil {
			q.devices[id] = old
		}
		return nil, err
	}
	if old != nil {
		old.End()
	}
	return &api.CallConnection{
		Close: func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if q.devices[id] != d {
				return
			}
			delete(q.devices, id)
			if a.closed {
				return
			}
			// A reconnect may finish an answered conversation on the same installation.
			_, err := a.storage.db().Exec("UPDATE call_line SET expires=? WHERE device=? AND state='answered'", a.o.Clock.Now().Add(90*time.Second).UnixMilli(), id)
			a.logErr("release call", err)
			a.notifyCalls()
		},
		Act: func(r api.CallAction, reply func(int, any)) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.closed || q.devices[id] != d {
				reply(409, "Device link replaced")
				return
			}
			a.actOnCall(id, d, r, reply)
		},
	}, nil
}

func (a *Agents) notifyCalls() {
	if len(a.calls.devices) == 0 {
		a.calls.stopTimer()
		a.calls.previous = nil
		a.logWaiting(nil)
		return
	}
	if err := a.updateCalls(nil); err != nil {
		a.logErr("update calls", err)
		for _, d := range a.calls.devices {
			d.End()
		}
	}
}

// usedPhone: the user has the phone in hand, whatever they typed at a computer before (mu held).
func (a *Agents) usedPhone() { a.storage.typed = time.Time{} }

// logWaiting logs once per item why a call that should ring has not reached a phone.
func (a *Agents) logWaiting(items []callItem) {
	q := &a.calls
	why := ""
	switch {
	case len(q.devices) == 0:
		why = "not sent: no phone is connected"
		rows, err := a.storage.db().QueryContext(bg, "SELECT id,state FROM call_items WHERE held=0 AND state IN ('waiting','queued')")
		items, err = store.Append(items, rows, err, func(rows *sql.Rows) (callItem, error) {
			var i callItem
			return i, rows.Scan(&i.ID, &i.State)
		})
		a.logErr("calls", err)
	case q.busy():
		why = "not rung yet: a phone or the line is busy"
	default:
		why = "sent to the connected phones to ring"
	}
	logged := map[string]string{}
	for _, i := range items {
		if i.State != "queued" && (i.State != "waiting" || len(q.devices) > 0) {
			continue
		}
		logged[i.ID] = why
		if q.logged[i.ID] != why {
			a.storage.logCall(i.ID, "%s", why)
		}
	}
	q.logged = logged
}

func (q *callQueue) busy() bool {
	for _, d := range q.devices {
		if d.busy {
			return true
		}
	}
	return false
}

func currentCall(tx *sql.Tx) (*activeCall, error) {
	var c activeCall
	err := tx.QueryRow("SELECT id, device, state, expires FROM call_line").Scan(&c.ID, &c.DeviceID, &c.State, &c.expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

// finishCall ends the call. What has rung does not ring again unless the user chose a time (waiting), or
// the line was taken before they could answer (queued). What they have not decided stays in the list.
func finishCall(tx *sql.Tx, state string) error {
	if _, err := tx.Exec("DELETE FROM call_items WHERE state='active' AND asked=4"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE call_items SET state=CASE WHEN asked IN (2,3) THEN 'seen' WHEN ?1='seen' AND `+undecided+` THEN 'banner' ELSE ?1 END,
		rung=CASE WHEN ?1='queued' THEN rung ELSE 1 END, snoozed=CASE ?1 WHEN 'queued' THEN snoozed WHEN 'waiting' THEN 1 ELSE 0 END
		WHERE state='active'`, state); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM call_line")
	return err
}

// Advance persisted deadlines on every connection and before every claim.
// An unconfirmed claim must never count as a missed call.
func (a *Agents) advanceCalls(tx *sql.Tx, now int64) error {
	q := &a.calls
	if err := a.releaseHeld(tx, now); err != nil {
		return err
	}
	if err := a.expireQuota(tx, now); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE call_items SET state='queued' WHERE state='waiting' AND held=0 AND due<=?", now); err != nil {
		return err
	}
	// What it was about was answered elsewhere, or is over.
	if _, err := tx.Exec("DELETE FROM call_line WHERE state!='answered' AND NOT EXISTS(SELECT 1 FROM call_items WHERE state='active')"); err != nil {
		return err
	}
	c, err := currentCall(tx)
	if err != nil || c == nil || now < c.expires {
		return err
	}
	switch c.State {
	case "claimed":
		return finishCall(tx, "queued")
	case "ringing":
		return finishCall(tx, "missed")
	case "answered":
		if q.devices[c.DeviceID] == nil {
			// What the user has heard is not known.
			return finishCall(tx, "banner")
		}
	}
	return nil
}

func callTime(ms int64) string { return store.Local(store.ISO(time.UnixMilli(ms))) }

// Snapshot and timer use the same committed state. No timer is needed without a phone.
func (a *Agents) updateCalls(joining *callDevice) error {
	q := &a.calls
	now := a.o.Clock.Now()
	var next int64
	schedule := func(ms int64) {
		if next == 0 || ms < next {
			next = ms
		}
	}
	state := callState{Busy: q.busy()}
	err := a.storage.tx(func(tx *sql.Tx) error {
		if err := a.advanceCalls(tx, now.UnixMilli()); err != nil {
			return err
		}
		c, err := currentCall(tx)
		if err != nil {
			return err
		}
		if c != nil {
			state.Call = c
			state.Busy = true
			if c.State != "answered" || q.devices[c.DeviceID] == nil {
				schedule(c.expires)
			}
		}
		rows, err := tx.Query(`SELECT i.id,i.session_id,s.name,
			CASE WHEN s.title='' AND json_valid(t.metadata) THEN COALESCE(json_extract(t.metadata,'$.title'),'') ELSE s.title END,
			s.hostname,s.client,i.reason,i.text,i.at,i.due,i.state,i.turn_id,i.task_id,
			` + undecided + `,i.rung,i.viewed,i.options,i.confirm
			FROM call_items i JOIN agent_sessions s ON s.id=i.session_id
			LEFT JOIN tasks t ON t.id=i.task_id WHERE i.state!='seen' ORDER BY i.due,i.rowid`)
		state.Items, err = store.Append([]callItem{}, rows, err, func(rows *sql.Rows) (callItem, error) {
			var i callItem
			var at, due int64
			var options string
			if err := rows.Scan(&i.ID, &i.Session, &i.Name, &i.Title, &i.Computer, &i.Client, &i.Reason, &i.Text, &at, &due, &i.State, &i.TurnID, &i.TaskID, &i.Open, &i.Rung, &i.Seen, &options, &i.Confirm); err != nil {
				return i, err
			}
			if options != "" {
				if err := json.Unmarshal([]byte(options), &i.Options); err != nil {
					return i, err
				}
			}
			i.At, i.DueAt = callTime(at), callTime(due)
			if i.State == "waiting" {
				// A call held back past its time waits for its session to stop.
				if due <= now.UnixMilli() {
					due = now.Add(15 * time.Second).UnixMilli()
				}
				schedule(due)
			}
			if i.State == "active" && c != nil {
				if len(c.ItemIDs) == 0 {
					c.callDetails = i.callDetails
				} else {
					c.Text += "\n\n" + i.Text
				}
				c.ItemIDs = append(c.ItemIDs, i.ID)
				c.Items = append(c.Items, i)
			}
			return i, nil
		})
		return err
	})
	if err != nil {
		return err
	}
	a.logWaiting(state.Items)
	changed := !reflect.DeepEqual(q.previous, &state)
	for _, d := range q.devices {
		if d == joining {
			d.Snapshot(state)
		} else if changed {
			d.Delta(state)
		}
	}
	q.previous = &state
	q.stopTimer()
	if next != 0 {
		q.timer = time.AfterFunc(time.UnixMilli(next).Sub(now), func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if !a.closed {
				a.notifyCalls()
			}
		})
	}
	return nil
}

var errCallConflict = errors.New("The line is busy, the call changed, or no item is due")
var errCallInput = errors.New("Invalid call action or missing fields")

func (a *Agents) actOnCall(id string, d *callDevice, r api.CallAction, reply func(int, any)) {
	q := &a.calls
	now := a.o.Clock.Now()
	err := a.storage.tx(func(tx *sql.Tx) error {
		if err := a.advanceCalls(tx, now.UnixMilli()); err != nil {
			return err
		}
		switch r.Action {
		case "presence":
			if r.Busy == nil {
				return errCallInput
			}
			return nil
		case "claim":
			if r.Busy == nil || *r.Busy {
				return errCallInput
			}
			if q.busy() {
				return errCallConflict
			}
			// A phone that does not tell the sessions of a call apart would send every answer to the first.
			n, err := store.Affected(tx.Exec(`UPDATE call_items SET state='active' WHERE state='queued' AND (? OR session_id=(
				SELECT session_id FROM call_items WHERE state='queued' ORDER BY due,rowid LIMIT 1))
				AND NOT EXISTS (SELECT 1 FROM call_line)`, r.Merge))
			if err != nil {
				return err
			}
			if n == 0 {
				return errCallConflict
			}
			_, err = tx.Exec("INSERT INTO call_line(slot,id,device,state,expires) VALUES(1,?,?,'claimed',?)", uuid.NewString(), id, now.Add(30*time.Second).UnixMilli())
			return err
		case "seen":
			if len(r.ItemIDs) == 0 {
				return errCallInput
			}
			for _, item := range r.ItemIDs {
				if item == "" {
					return errCallInput
				}
				if _, err := tx.Exec("UPDATE call_items SET viewed=1,state=CASE WHEN "+undecided+" THEN state ELSE 'seen' END WHERE id=? AND state!='active'", item); err != nil {
					return err
				}
			}
			return nil
		case "offer", "immediate":
			return a.offerCall(tx, r, now)
		case "ringing", "answered", "return", "missed", "ended", "snooze":
			return acknowledgeCall(tx, id, r, now)
		default:
			return errCallInput
		}
	})
	if err != nil {
		a.notifyCalls()
		switch {
		case errors.Is(err, errCallConflict):
			reply(409, err.Error())
		case errors.Is(err, errCallInput):
			reply(400, err.Error())
		default:
			a.logErr("call action", err)
			reply(500, "Could not update calls")
		}
		return
	}
	if r.Action == "presence" {
		d.busy = *r.Busy
	}
	if r.Action == "return" {
		d.busy = true
	}
	switch r.Action {
	case "answered", "snooze", "seen":
		if !r.Auto {
			a.usedPhone()
		}
	}
	switch r.Action {
	case "seen":
		for _, item := range r.ItemIDs {
			a.storage.logCall(item, "seen on a phone")
		}
	case "presence", "offer", "immediate":
	default:
		a.storage.logCall(cmp.Or(r.CallID, "line"), "%s", r.Action)
	}
	if err := a.updateCalls(nil); err != nil {
		a.logErr("call state", err)
		reply(500, "Could not read calls")
		d.End()
		return
	}
	reply(200, q.previous)
}

func acknowledgeCall(tx *sql.Tx, id string, r api.CallAction, now time.Time) error {
	if strings.TrimSpace(r.CallID) == "" {
		return errCallInput
	}
	c, err := currentCall(tx)
	if err != nil {
		return err
	}
	if c == nil || c.ID != r.CallID || c.DeviceID != id {
		return errCallConflict
	}
	if c.State == r.Action {
		return nil
	}
	if r.Action == "ended" && c.State == "answered" {
		if r.ItemIDs != nil {
			// What the user did not get to hear stays unread.
			dealt, err := json.Marshal(r.ItemIDs)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE call_items SET state='banner',rung=1,snoozed=0 WHERE state='active' AND asked=0 AND id NOT IN (SELECT value FROM json_each(?))", string(dealt)); err != nil {
				return err
			}
		}
		return finishCall(tx, "seen")
	}
	if c.State == "answered" {
		return errCallConflict
	}
	switch r.Action {
	case "snooze":
		if r.Minutes != 5 && r.Minutes != 10 && r.Minutes != 30 {
			return errCallInput
		}
		if _, err := tx.Exec("UPDATE call_items SET due=? WHERE state='active'", now.Add(time.Duration(r.Minutes)*time.Minute).UnixMilli()); err != nil {
			return err
		}
		return finishCall(tx, "waiting")
	case "return":
		return finishCall(tx, "queued")
	case "missed":
		return finishCall(tx, "missed")
	case "ringing", "answered":
		lease := 60 * time.Second
		if r.Action == "answered" {
			lease = 90 * time.Second
		}
		_, err = tx.Exec("UPDATE call_line SET state=?,expires=?", r.Action, now.Add(lease).UnixMilli())
		return err
	default:
		return errCallConflict
	}
}
