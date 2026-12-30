package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"nexus/link"
)

func TestUpgradeKeepsOnlyAdminLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE devices (id INTEGER PRIMARY KEY);
		CREATE TABLE calls (device INTEGER REFERENCES devices);
		CREATE TABLE answers (device INTEGER REFERENCES devices);
		CREATE TABLE admin_login (id INTEGER PRIMARY KEY, password_hash TEXT);
		CREATE TABLE admin_sessions (token_hash TEXT PRIMARY KEY, expires_at INTEGER);
		INSERT INTO devices VALUES (1);
		INSERT INTO calls VALUES (1);
		INSERT INTO answers VALUES (1);
		PRAGMA user_version = 1;`)
	if err != nil {
		t.Fatal(err)
	}
	old := &Store{db}
	password, err := old.NewPassword()
	if err != nil {
		t.Fatal(err)
	}
	session, err := old.LogIn(password)
	if err != nil || session == "" {
		t.Fatal("cannot sign in before upgrade")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if valid, err := s.HasSession(session); err != nil || !valid {
		t.Fatal("lost admin session")
	}
	if token, err := s.LogIn(password); err != nil || token == "" {
		t.Fatal("lost admin login")
	}
	if devices, err := s.Devices(); err != nil || len(devices) != 0 {
		t.Fatal("old devices remain")
	}
	var count int
	if err := s.db.QueryRow("SELECT (SELECT count(*) FROM calls) + (SELECT count(*) FROM answers)").Scan(&count); err != nil || count != 0 {
		t.Fatal("old requests remain")
	}
}

func TestIndependentHostWindows(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	phone, _, err := s.AddDevice("phone", Phone)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		device, _, err := s.AddDevice(id, Host)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.RememberHost(device.ID, link.Host{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	// Fill both windows of A before queuing the same IDs on B.
	_, err = s.db.Exec(`WITH RECURSIVE ids(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM ids WHERE n < ?)
		INSERT INTO calls (host,device,request_id,call) SELECT 'a', ?, n, '{}' FROM ids`, Window, phone.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO answers (host,device,request_id,status) SELECT host,device,'answer'||request_id,200 FROM calls`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Keep("b", phone.ID, "1", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := s.Drop("b", phone.ID, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep("b", phone.ID, "1", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if call, _, err := s.Give("b", Window); err != nil || call == nil || call.RequestID != "1" {
		t.Fatal("B blocked by A's calls")
	}
	if _, err := s.Answer("b", &link.Later{Device: phone.Name, RequestID: "1", Status: 200}); err != nil {
		t.Fatal(err)
	}
	if answer, _, err := s.NextAnswer("b", phone.ID, Window); err != nil || answer == nil || answer.RequestID != "1" {
		t.Fatal("B blocked by A's answers")
	}
	if call, _, err := s.Give("a", 0); err != nil || call == nil || call.RequestID != "1" {
		t.Fatal("B removed A's call")
	}
}
