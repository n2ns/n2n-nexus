package store

import (
	"path/filepath"
	"testing"

	"nexus/link"
)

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
