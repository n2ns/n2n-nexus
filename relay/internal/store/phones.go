package store

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"nexus/link"
)

// Phones are the registrations of all phones, the revoked ones too, for the other
// relays of the user.
func (s *Store) Phones() ([]link.Device, error) {
	rows, err := s.db.Query("SELECT token_hash, name, created_at, revoked_at FROM devices WHERE kind = ? ORDER BY id", Phone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	phones := []link.Device{}
	for rows.Next() {
		var p link.Device
		if err := rows.Scan(&p.Token, &p.Name, &p.CreatedAt, &p.RevokedAt); err != nil {
			return nil, err
		}
		phones = append(phones, p)
	}
	return phones, rows.Err()
}

// TakePhones registers the phones that another relay knows and this one does not, and
// revokes those that are revoked there. It leaves out what is no registration.
func (s *Store) TakePhones(phones []link.Device) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, p := range phones {
			if raw, err := hex.DecodeString(p.Token); err != nil || len(raw) != 32 || !goodName(p.Name) {
				continue
			}
			var id int64
			var kind string
			var revokedAt *int64
			err := tx.QueryRow("SELECT id, kind, revoked_at FROM devices WHERE token_hash = ?", p.Token).Scan(&id, &kind, &revokedAt)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				err = addPhone(tx, p)
			case err == nil && kind == Phone && revokedAt == nil && p.RevokedAt != nil:
				err = revoke(tx, id, *p.RevokedAt)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func addPhone(tx *sql.Tx, p link.Device) error {
	// Another phone may have the name here: calls and answers go by it.
	name := p.Name
	for n := 2; p.RevokedAt == nil; n++ {
		taken, err := isTaken(tx, name)
		if err != nil {
			return err
		}
		if !taken {
			break
		}
		name = fmt.Sprintf("%s %d", p.Name, n)
	}
	_, err := tx.Exec("INSERT INTO devices (name, kind, token_hash, created_at, revoked_at) VALUES (?, ?, ?, ?, ?)",
		name, Phone, p.Token, p.CreatedAt, p.RevokedAt)
	return err
}
