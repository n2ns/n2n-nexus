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

func TestAbandonedUploadsDoNotBlockPublication(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := New(st, clock.System{})
	var first, last Upload
	for i := 0; i <= maxUploads; i++ {
		last, err = d.Upload(strings.NewReader("file"))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = last
		}
	}
	if _, err := os.Stat(d.file(first.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old upload remains: %v", err)
	}
	if _, err := d.PublishAttachment(context.Background(), last.ID, "sender", "", "report.txt", ""); err != nil {
		t.Fatal(err)
	}
}

func TestWebMTracks(t *testing.T) {
	// EBML Segment of unknown size, Tracks, then TrackEntry with TrackType.
	const segment = "\x18\x53\x80\x67\xff\x16\x54\xae\x6b"
	const audio = "\xae\x83\x83\x81\x02"
	const video = "\xae\x83\x83\x81\x01"
	for data, want := range map[string]string{
		segment + "\x85" + audio:         "audio/webm",
		segment + "\x8a" + audio + video: "video/webm",
		segment + "\x8a" + audio:         "application/octet-stream",
	} {
		if got := webmType(strings.NewReader(data)); got != want {
			t.Fatalf("%s, want %s", got, want)
		}
	}
}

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
