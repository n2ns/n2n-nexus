package agents

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"nexus/host/internal/api"
)

// The devices that watch the events: what each was sent, what it is sent next and what it asks for.

// atComputerFor: the user typed at a computer at most this long ago.
const atComputerFor = 10 * time.Minute

type primaryState struct {
	Primary  bool  `json:"primary"`
	Revision int64 `json:"revision"`
}

type eventDevice struct {
	*api.Watch
	id     string
	phone  api.PhoneState
	limits api.Limits
	// events, atComputer, primary and call are what the device was sent last.
	events     map[string][]byte
	atComputer bool
	primary    primaryState
	call       []byte
}

type eventQueue struct {
	devices map[string]*eventDevice
	timer   *time.Timer
	// wake are the sessions to wake with what they were told in the running transaction.
	wake []string
}

func (q *eventQueue) busy() bool {
	for _, d := range q.devices {
		if *d.phone.Busy {
			return true
		}
	}
	return false
}

// dnd: a phone that can get what is for device, "" for any, has do not disturb on.
func (q *eventQueue) dnd(device string) bool {
	for _, d := range q.devices {
		if *d.phone.DND && (device == "" || device == d.id) {
			return true
		}
	}
	return false
}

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
	if err := a.storage.tx(func(tx *sql.Tx) error {
		if err := a.storage.keepLimits(tx, w.DeviceID, w.Limits); err != nil {
			return err
		}
		return keepNumber(tx, w.DeviceID, w.Number)
	}); err != nil {
		return nil, err
	}
	// What has run out while the device was away, such as its call, is over before it is here again.
	a.notifyEvents()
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

// updateEvents sends each device what has changed for it, joining the whole list, and sees to what changes by itself.
func (a *Agents) updateEvents(joining *eventDevice) error {
	q := &a.events
	now := a.o.Clock.Now()
	var next nextTime
	views := map[*eventDevice]*eventView{}
	var call []byte
	var primary string
	var revision int64
	q.wake = nil
	err := a.storage.tx(func(tx *sql.Tx) error {
		if err := a.advanceEvents(tx, now); err != nil {
			return err
		}
		list, err := a.listEvents(tx)
		if err != nil {
			return err
		}
		if err := tx.QueryRow("SELECT device,revision FROM primary_phone").Scan(&primary, &revision); err != nil {
			return err
		}
		for _, d := range q.devices {
			if views[d], err = d.view(tx, list, now.UnixMilli(), &next, primary, d == joining); err != nil {
				return err
			}
		}
		c, err := currentCall(tx)
		if err != nil {
			return err
		}
		if c != nil {
			if c.State != "answered" || q.devices[c.DeviceID] == nil {
				next.by(c.expires)
			}
			if call, err = json.Marshal(c); err != nil {
				return err
			}
		}
		return eventTimes(tx, now, &next)
	})
	if err != nil {
		return err
	}
	atComputer := a.atComputer(now)
	if atComputer && len(q.devices) > 0 {
		next.by(a.storage.typed.Add(atComputerFor).UnixMilli())
	}
	for d, v := range views {
		d.send(v, call, atComputer, primaryState{d.id == primary, revision}, d == joining)
	}
	a.lookAgain(next, now)
	a.waiters.wake(q.wake...)
	return nil
}

// eventView is the list as one device sees it now.
type eventView struct {
	ids    []string // in the order of the list
	events map[string][]byte
	// again are the events to repeat, gone those that it has been sent and why they are not there any more.
	again []string
	gone  map[string]string
}

func (d *eventDevice) view(tx *sql.Tx, list []*event, now int64, next *nextTime, primary string, joining bool) (*eventView, error) {
	v := &eventView{events: map[string][]byte{}, gone: map[string]string{}}
	var visible []*event
	for _, e := range list {
		if !e.reaches(d.id, primary) {
			continue
		}
		if e.Type == commandEvent {
			if d.limits.Command == 0 {
				continue
			}
			if at := e.since + minutes(d.limits.Command); at > now {
				next.by(at)
				continue
			}
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		visible = append(visible, e)
		v.ids = append(v.ids, e.ID)
		v.events[e.ID] = raw
	}
	var err error
	if v.again, err = repeats(tx, d, visible, now, next, joining); err != nil {
		return nil, err
	}
	for id := range d.events {
		if v.events[id] != nil {
			continue
		}
		var reason string
		if err := tx.QueryRow("SELECT gone FROM user_events WHERE id=?", id).Scan(&reason); errors.Is(err, sql.ErrNoRows) {
			reason = goneEnded
		} else if err != nil {
			return nil, err
		}
		v.gone[id] = cmp.Or(reason, goneTakenBack)
	}
	return v, nil
}

// send brings the device from what it was sent last to v.
func (d *eventDevice) send(v *eventView, call []byte, atComputer bool, primary primaryState, joining bool) {
	body := map[string]any{}
	if joining {
		events := []json.RawMessage{}
		for _, id := range v.ids {
			events = append(events, v.events[id])
		}
		body["events"], body["atComputer"], body["primaryPhone"] = events, atComputer, primary
		if call != nil {
			body["call"] = json.RawMessage(call)
		}
		d.Snapshot(body)
		body = map[string]any{}
	} else {
		var upsert []json.RawMessage
		for _, id := range v.ids {
			if !bytes.Equal(d.events[id], v.events[id]) {
				upsert = append(upsert, v.events[id])
			}
		}
		if upsert != nil {
			body["upsert"] = upsert
		}
		var removed []map[string]string
		for id, reason := range v.gone {
			removed = append(removed, map[string]string{"id": id, "reason": reason})
		}
		if removed != nil {
			body["removed"] = removed
		}
		if atComputer != d.atComputer {
			body["atComputer"] = atComputer
		}
		if primary != d.primary {
			body["primaryPhone"] = primary
		}
		if !bytes.Equal(call, d.call) {
			body["call"] = nil
			if call != nil {
				body["call"] = json.RawMessage(call)
			}
		}
	}
	if len(v.again) > 0 {
		body["repeat"] = v.again
	}
	if len(body) > 0 {
		d.Delta(body)
	}
	d.events, d.atComputer, d.primary, d.call = v.events, atComputer, primary, call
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
	// The primary phone has changed since the user chose.
	errPrimaryChanged = eventRefusal{409, "primary_changed"}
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
			return snooze(tx, d, *r.Snooze, now)
		case r.Primary != nil:
			return setPrimary(tx, d.id, *r.Primary)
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
		if refused == errLineBusy || refused == errEventTaken || refused == errPrimaryChanged {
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
	if mine, err := reaches(tx, r.EventID, d.id); err != nil || !mine {
		return cmp.Or(err, error(errEventUnknown))
	}
	switch r.State {
	case "received":
		if _, err := tx.Exec("UPDATE event_repeats SET done=1 WHERE event_id=? AND device=? AND kind IN ('sent','again')", r.EventID, d.id); err != nil {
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
