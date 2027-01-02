package agents

import (
	"database/sql"
	"slices"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// What changes in the events by itself, when its time has come.

// receiveTime is how long the devices have to report a question as received.
const receiveTime = 30 * time.Second

// nextTime is the earliest time at which something changes by itself, 0 for none.
type nextTime int64

func (n *nextTime) by(ms int64) {
	if *n == 0 || ms < int64(*n) {
		*n = nextTime(ms)
	}
}

func (q *eventQueue) stopTimer() {
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
}

// lookAgain sets the timer. It runs without a phone too: a session learns that nobody was reached.
func (a *Agents) lookAgain(next nextTime, now time.Time) {
	a.events.stopTimer()
	if next == 0 {
		return
	}
	a.events.timer = time.AfterFunc(time.UnixMilli(int64(next)).Sub(now), func() {
		a.mu.Lock()
		defer a.unlockAndNotifyPeers()
		a.notifyEvents()
	})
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
	if err := a.advanceCall(tx, now); err != nil {
		return err
	}
	return a.reported(tx, "unreachable", now, unreceived+" AND due<=?", now.Add(-receiveTime).UnixMilli())
}

// eventTimes are the times of what advanceEvents does.
func eventTimes(tx *sql.Tx, now time.Time, next *nextTime) error {
	var due sql.NullInt64
	// A call held back past its time waits for its session to stop.
	if err := tx.QueryRow("SELECT MIN(MAX(due,?)) FROM user_events WHERE held=?", now.Add(15*time.Second).UnixMilli(), callGoesOn).Scan(&due); err != nil {
		return err
	}
	if due.Valid {
		next.by(due.Int64)
	}
	if err := tx.QueryRow("SELECT MIN(due) FROM user_events WHERE " + unreceived).Scan(&due); err != nil {
		return err
	}
	if due.Valid {
		next.by(due.Int64 + receiveTime.Milliseconds())
	}
	if err := tx.QueryRow("SELECT MIN(json_extract(data,'$.reset')) FROM user_events WHERE type=? AND gone=''", quotaEvent).Scan(&due); err != nil {
		return err
	}
	if due.Valid {
		next.by(due.Int64)
	}
	return nil
}

func minutes(n int) int64 { return (time.Duration(n) * time.Minute).Milliseconds() }

// repeats names the events that d gets again now, and asks to be looked at again at the times of the next ones. An
// event that comes to the device for the first time is noted for it. A repeat that the device has not reported as
// received comes again when it is joining.
func repeats(tx *sql.Tx, d *eventDevice, list []*event, now int64, next *nextTime, joining bool) ([]string, error) {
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
	// Put off on one device, an event is put off on all.
	type putOff struct {
		id    string
		until int64
	}
	rows, err = tx.Query("SELECT event_id,MAX(due) FROM event_repeats WHERE kind='later' AND due>? GROUP BY event_id", now)
	offs, err := store.Append([]putOff{}, rows, err, func(rows *sql.Rows) (putOff, error) {
		var p putOff
		return p, rows.Scan(&p.id, &p.until)
	})
	if err != nil {
		return nil, err
	}
	until := map[string]int64{}
	for _, p := range offs {
		until[p.id] = p.until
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
			ms = max(ms, until[e.ID])
			if ms > now {
				next.by(ms)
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
		// A call that goes on with the event comes to its end first.
		if later, was := known[key{e.ID, "later"}]; was && !e.inCall {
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
			if err := note(e.ID, "again", now, false); err != nil {
				return nil, err
			}
		} else if lost, was := known[key{e.ID, "again"}]; joining && was && !lost.done && until[e.ID] == 0 {
			again = append(again, e.ID)
		}
	}
	return again, nil
}

// snooze puts an event off for a device.
func snooze(tx *sql.Tx, d *eventDevice, r api.Snooze, now time.Time) error {
	if !slices.Contains([]int{5, 10, 30}, r.Minutes) {
		return errEventInput
	}
	if mine, err := reaches(tx, r.EventID, d.id); err != nil {
		return err
	} else if !mine {
		return errEventUnknown
	}
	n, err := store.Affected(tx.Exec(`INSERT OR REPLACE INTO event_repeats(event_id,device,kind,due,done)
		SELECT id,?,'later',?,0 FROM user_events WHERE id=? AND gone='' AND held=0`, d.id, now.UnixMilli()+minutes(r.Minutes), r.EventID))
	if err == nil && n == 0 {
		err = errEventUnknown
	}
	if err != nil {
		return err
	}
	// The user has dealt with it for now: no phone goes on ringing for it, and its session is told nothing.
	_, err = tx.Exec(`UPDATE user_events SET in_call=0,rung=1,state=CASE state WHEN 'ringing' THEN 'received' ELSE state END
		WHERE id=? AND (in_call=0 OR NOT EXISTS(SELECT 1 FROM call_line WHERE state='answered'))`, r.EventID)
	return err
}
