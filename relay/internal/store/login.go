package store

import (
	"crypto/rand"
	"database/sql"
	"strings"
	"time"
)

// SessionTime is how long a login to the admin page lasts.
const SessionTime = 12 * time.Hour

// letters leaves out those that look alike. There are 32, so each stands for 5 bits.
const letters = "abcdefghijkmnpqrstuvwxyz23456789"

// NewPassword makes the password of the admin page and ends all sessions. It has 125
// random bits, so its digest needs no salt and no slow function.
func (s *Store) NewPassword() (string, error) {
	bytes := make([]byte, 25)
	_, _ = rand.Read(bytes) // never fails
	var password strings.Builder
	for i, b := range bytes {
		if i > 0 && i%5 == 0 {
			password.WriteByte('-')
		}
		password.WriteByte(letters[int(b)%len(letters)])
	}
	err := s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT OR REPLACE INTO admin_login (id, password_hash) VALUES (1, ?)", digest(plain(password.String()))); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM admin_sessions")
		return err
	})
	return password.String(), err
}

// CloseAdmin takes the admin page away until there is a new password.
func (s *Store) CloseAdmin() error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM admin_login; DELETE FROM admin_sessions")
		return err
	})
}

// AdminOpen reports whether there is a password.
func (s *Store) AdminOpen() (open bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM admin_login)").Scan(&open)
	return open, err
}

// LogIn returns the token of a new session, or "" if the password is wrong.
func (s *Store) LogIn(password string) (string, error) {
	token, now := newToken(), time.Now()
	err := s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM admin_sessions WHERE expires_at <= ?", now.Unix()); err != nil {
			return err
		}
		n, err := affected(tx.Exec("INSERT INTO admin_sessions (token_hash, expires_at) SELECT ?, ? FROM admin_login WHERE password_hash = ?",
			digest(token), now.Add(SessionTime).Unix(), digest(plain(password))))
		if n == 0 {
			token = ""
		}
		return err
	})
	return token, err
}

// HasSession reports whether the token is that of a session.
func (s *Store) HasSession(token string) (found bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM admin_sessions WHERE token_hash = ? AND expires_at > ?)",
		digest(token), time.Now().Unix()).Scan(&found)
	return found, err
}

// LogOut ends a session.
func (s *Store) LogOut(token string) error {
	_, err := s.db.Exec("DELETE FROM admin_sessions WHERE token_hash = ?", digest(token))
	return err
}

// plain is the password as it counts, however it was typed or pasted.
func plain(password string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case 'A' <= c && c <= 'Z':
			return c + 'a' - 'A'
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9':
			return c
		}
		return -1
	}, password)
}
