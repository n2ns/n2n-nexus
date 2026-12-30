package modules

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/clock"
	"nexus/host/internal/store"
)

func TestAttachmentRetention(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	clk := &clock.Settable{}
	clk.Set(time.Now())
	d := New(st, clk)
	var deleted []string
	watcher := &Watcher{Notify: func(c Change) {
		if c.Deleted {
			deleted = append(deleted, c.Key)
		}
	}}
	do(t, d, watcher, Request{Op: "watch", Module: attachmentModule, Key: "meta/"}, nil)
	var ids []string
	for i := range maxFiles + 1 {
		if i == maxFiles {
			// A clock correction must not evict the file just published.
			clk.Set(time.Now().Add(-time.Hour))
		}
		u, err := d.Upload(strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
		if _, err := d.PublishAttachment(context.Background(), u.ID, "s", "sender", "a.txt", ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(deleted) != 1 || deleted[0] != "meta/"+ids[0] {
		t.Fatalf("removed: %v", deleted)
	}
	if _, err := os.Stat(d.file(ids[0])); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retained evicted bytes: %v", err)
	}
	// Reopen on the same store. The next upload also removes abandoned files.
	pending, err := d.Upload(strings.NewReader("unfinished"))
	if err != nil {
		t.Fatal(err)
	}
	next := New(st, clk)
	if _, err := next.Upload(strings.NewReader("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.file(pending.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan remains: %v", err)
	}
	do(t, next, &Watcher{}, Request{Op: "list", Module: attachmentModule, Key: "meta/"}, func(body map[string]any) {
		items := body["items"].([]Item)
		if len(items) != maxFiles {
			t.Fatalf("retained %d", len(items))
		}
		for _, it := range items {
			var file attachment
			if err := json.Unmarshal(it.Value, &file); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(d.file(file.ID)); err != nil {
				t.Fatal(err)
			}
		}
	})
}
