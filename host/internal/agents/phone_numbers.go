package agents

import (
	"database/sql"
	"errors"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// The numbers of the phones, the primary phone, and which phone an event is for (phoneNumber and primaryPhone in
// contract/errors.json): the one that the work came from, else the primary one. The host alone knows that, never
// a session. An event keeps the installation, which has its number on every Host.

// target is the phone that an event is for. Without a device it is for the primary phone with main, and for any
// phone without it or while the host has no primary one.
type target struct {
	device string
	main   bool
}

// targetOf is the phone for work that came from a device, "" for a computer.
func targetOf(origin string) target { return target{origin, origin == ""} }

// at is the device that the event goes to, "" for any.
func (t target) at(primary string) string {
	if t.device == "" && t.main {
		return primary
	}
	return t.device
}

func (t target) reaches(device, primary string) bool {
	at := t.at(primary)
	return at == "" || at == device
}

func primaryPhone(q querier) (string, error) {
	var id string
	err := q.QueryRowContext(bg, "SELECT device FROM primary_phone").Scan(&id)
	return id, err
}

// setPrimary makes the device the primary phone, or takes that from it. A choice made before the last change, such as
// one that waited on a phone without a connection, changes nothing. What rings on the one before can ring on the next.
func setPrimary(tx *sql.Tx, device string, r api.PrimaryPhone) error {
	var before string
	var revision int64
	if err := tx.QueryRow("SELECT device,revision FROM primary_phone").Scan(&before, &revision); err != nil {
		return err
	}
	if *r.Primary == (before == device) {
		return nil
	}
	if *r.Revision != revision {
		return errPrimaryChanged
	}
	if !*r.Primary {
		device = ""
	}
	_, err := tx.Exec("UPDATE primary_phone SET device=?,revision=revision+1", device)
	if err != nil {
		return err
	}
	_, err = tx.Exec("UPDATE user_events SET in_call=0,rung=0 WHERE in_call=1 AND for_main=1 AND device='' AND NOT EXISTS(SELECT 1 FROM call_line WHERE state='answered')")
	return err
}

// deviceOf is the device that an event goes to now, "" for any.
func deviceOf(tx *sql.Tx, event string) (string, error) {
	var t target
	if err := tx.QueryRow("SELECT device,for_main FROM user_events WHERE id=?", event).Scan(&t.device, &t.main); err != nil {
		return "", err
	}
	primary, err := primaryPhone(tx)
	return t.at(primary), err
}

// reaches: the event is there and is for this device.
func reaches(tx *sql.Tx, event, device string) (bool, error) {
	at, err := deviceOf(tx, event)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return at == "" || at == device, err
}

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
