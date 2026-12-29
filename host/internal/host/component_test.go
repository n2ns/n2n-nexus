package host

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"nexus/host/internal/store"
)

func TestUpgradeWaitsForTaskReceipt(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := Host{store: s}
	_, err = s.DB.Exec(`INSERT INTO tasks(id,status,created_at,updated_at) VALUES('t','running',datetime('now'),datetime('now'));
 INSERT INTO task_dispatches(id,task_id,owner_id,assignee_id,assignee_name,brief,message_id,status,updated_at)
 VALUES('d','t','one','two','name','test','m','accepted',datetime('now'))`)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer close(done)
	got := make(chan struct{})
	h.WatchUpgrade(dir, done, func() { close(got) })
	if err = os.WriteFile(filepath.Join(dir, UpdateRestartFile), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
		t.Fatal("interrupted active task")
	case <-time.After(550 * time.Millisecond):
	}
	if _, err = s.DB.Exec("UPDATE tasks SET status='completed' WHERE id='t'"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("not resumed after completion")
	}
}
