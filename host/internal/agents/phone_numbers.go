package agents

import (
	"database/sql"
	"errors"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// The phone numbers of the installations, and the events that are for one of them alone (phoneNumber in
// contract/errors.json). An event keeps the installation, which has its number on every Host.

// keepNumber registers the number of a device. One that gives none keeps the number it has.
func keepNumber(tx *sql.Tx, device, number string) error {
	if number == "" {
		return nil
	}
	taken, err := store.Exists(tx.QueryRow("SELECT 1 FROM event_devices WHERE number=? AND id!=?", number, device))
	if err != nil {
		return err
	}
	if taken {
		return api.ErrNumberTaken
	}
	_, err = tx.Exec("UPDATE event_devices SET number=? WHERE id=?", number, device)
	return err
}

// deviceOf is the device with the number, "" without a number.
func (a *conversationStore) deviceOf(number string) (string, error) {
	if number == "" {
		return "", nil
	}
	var id string
	err := a.db().QueryRowContext(bg, "SELECT id FROM event_devices WHERE number=?", number).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", api.Errorf("No phone with the number %s is known here. Ask your user for the number that the phone shows, or leave number out to call them on any phone.", number)
	}
	return id, err
}

// concerns: the event is for the user on any phone, or for this one.
func (e *event) concerns(d *eventDevice) bool { return e.device == "" || e.device == d.id }

// forDevice is the same as a condition on user_events; its parameter is the ID of the device.
const forDevice = "device IN ('',?)"

// redirect sends an open question to another device, where it comes anew. "" leaves it where it is.
func redirect(tx *sql.Tx, id, device string, now time.Time) (bool, error) {
	if device == "" {
		return false, nil
	}
	n, err := store.Affected(tx.Exec(`UPDATE user_events SET device=?1,at=MAX(?2,at+1),due=?2,seen=0,rung=0,in_call=0,state='',state_at=0,told=''
		WHERE id=?3 AND device!=?1`, device, now.UnixMilli(), id))
	return n > 0, err
}
