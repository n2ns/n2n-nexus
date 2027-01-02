package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// The one call that a phone can have for the events (callAction in contract/errors.json).

const (
	claimTime = 30 * time.Second
	ringTime  = 60 * time.Second
	// resumeTime is how long an answered call waits for a lost link.
	resumeTime = 90 * time.Second
)

type activeCall struct {
	ID       string   `json:"id"`
	DeviceID string   `json:"deviceId"`
	State    string   `json:"state"`
	Events   []string `json:"events"`
	At       string   `json:"at"`
	expires  int64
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

// advanceCall takes what is over out of the call, and ends a call whose time has run out.
func (a *Agents) advanceCall(tx *sql.Tx, now time.Time) error {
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
	}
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
		mine := []string{}
		for _, id := range r.EventIDs {
			ok, err := reaches(tx, id, d.id)
			if err != nil {
				return err
			}
			if ok {
				mine = append(mine, id)
			}
		}
		ids, err := json.Marshal(mine)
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
