package store

import (
	"database/sql"
	"errors"

	"nexus/link"
)

// Window is how many calls may wait for the answer of the host, and how many answers
// for the confirmation of a device, before it gets the next. With more, everything
// kept in a long time at once would be too much for the queue of a connection.
const Window = 256

// ErrGiven says that it is too late to take a call back.
var ErrGiven = errors.New("the host has got this call already")

// ErrNoCall says that the relay does not keep this call.
var ErrNoCall = errors.New("the relay does not keep this call")

// ErrNoHost means no active registration has claimed the requested host ID.
var ErrNoHost = errors.New("the relay does not know this host")

// Keep stores a call. One with the same number that is kept already stays as it is,
// whether it still waits or is answered.
func (s *Store) Keep(host string, device int64, requestID string, call []byte) error {
	return s.tx(func(tx *sql.Tx) error {
		// The device may have been revoked since it connected.
		var active, known, answered bool
		err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM devices WHERE id = ?1 AND revoked_at IS NULL),
			EXISTS (SELECT 1 FROM hosts WHERE id = ?3),
			EXISTS (SELECT 1 FROM answers WHERE device = ?1 AND request_id = ?2 AND host = ?3)`, device, requestID, host).Scan(&active, &known, &answered)
		if err != nil {
			return err
		}
		if !active {
			return ErrNoDevice
		}
		if !known {
			return ErrNoHost
		}
		if answered {
			return nil
		}
		_, err = tx.Exec("INSERT INTO calls (host, device, request_id, call) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING", host, device, requestID, call)
		return err
	})
}

// Drop takes back a call that no host has got.
func (s *Store) Drop(host string, device int64, requestID string) error {
	return s.tx(func(tx *sql.Tx) error {
		n, err := affected(tx.Exec("DELETE FROM calls WHERE host = ? AND device = ? AND request_id = ? AND NOT given", host, device, requestID))
		if err != nil || n > 0 {
			return err
		}
		var given bool
		err = tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM calls WHERE device = ?1 AND request_id = ?2 AND host = ?3)
			OR EXISTS (SELECT 1 FROM answers WHERE device = ?1 AND request_id = ?2 AND host = ?3)`, device, requestID, host).Scan(&given)
		switch {
		case err != nil:
			return err
		case given:
			return ErrGiven
		}
		return ErrNoCall
	})
}

// Give returns the first call after the number `after` that has no answer, for the
// host, and that call's number. From then on the call counts as given. It returns
// nil if there is none, or if a Window of the calls up to `after` has no answer yet.
func (s *Store) Give(host string, after int64) (*link.Later, int64, error) {
	later, seq, device := &link.Later{}, int64(0), int64(0)
	err := s.db.QueryRow(`UPDATE calls SET given = 1 WHERE seq = (SELECT min(seq) FROM calls WHERE host = ?3 AND seq > ?1)
		AND (SELECT count(*) FROM calls WHERE host = ?3 AND seq <= ?1) < ?2 RETURNING seq, device, request_id, call`,
		after, Window, host).Scan(&seq, &device, &later.RequestID, (*[]byte)(&later.Call))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err == nil {
		err = s.db.QueryRow("SELECT name FROM devices WHERE id = ?", device).Scan(&later.Device)
	}
	return later, seq, err
}

// Answer puts the answer of the host in the place of the call. It returns the device,
// or ErrNoCall for an answer that came before and for one to a revoked device.
func (s *Store) Answer(host string, answer *link.Later) (int64, error) {
	var device int64
	err := s.tx(func(tx *sql.Tx) error {
		err := tx.QueryRow(`DELETE FROM calls WHERE host = ? AND request_id = ? AND given
			AND device = (SELECT id FROM devices WHERE name = ? AND revoked_at IS NULL) RETURNING device`,
			host, answer.RequestID, answer.Device).Scan(&device)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoCall
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO answers (host, device, request_id, status, body) VALUES (?, ?, ?, ?, ?)",
			host, device, answer.RequestID, answer.Status, []byte(answer.Body))
		return err
	})
	return device, err
}

// NextAnswer returns the first answer for the device after the number `after`, and
// that answer's number. It returns nil if there is none, or if the device has not
// confirmed a Window of those up to `after`.
func (s *Store) NextAnswer(host string, device, after int64) (*link.Later, int64, error) {
	later, seq := &link.Later{}, int64(0)
	err := s.db.QueryRow(`SELECT seq, request_id, status, body FROM answers WHERE host = ?4 AND device = ?1 AND seq > ?2
		AND (SELECT count(*) FROM answers WHERE host = ?4 AND device = ?1 AND seq <= ?2) < ?3 ORDER BY seq LIMIT 1`,
		device, after, Window, host).Scan(&seq, &later.RequestID, &later.Status, (*[]byte)(&later.Body))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return later, seq, err
}

// Confirm deletes an answer that the device has noted.
func (s *Store) Confirm(host string, device int64, requestID string) error {
	_, err := s.db.Exec("DELETE FROM answers WHERE host = ? AND device = ? AND request_id = ?", host, device, requestID)
	return err
}
