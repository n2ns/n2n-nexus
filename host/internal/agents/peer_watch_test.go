package agents

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/clock"
)

type peerFrame struct {
	ID        int
	Status    int
	Body      struct{ Peers, Known []profile }
	PeerDelta struct {
		Upsert, Known []profile
		Removed       []string
	}
}

func watchLink(t *testing.T, h *harness, request string) (*api.Link, func() peerFrame) {
	t.Helper()
	srv := h.srv.Config.Handler.(*api.Server)
	frames := make(chan peerFrame, 16)
	l := srv.OpenLink("device:watch", func(ctx context.Context, frame any) error {
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		var f peerFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			return err
		}
		select {
		case frames <- f:
		case <-ctx.Done():
		}
		return nil
	})
	if err := l.Receive([]byte(request)); err != nil {
		t.Fatal(err)
	}
	return l, func() peerFrame {
		t.Helper()
		select {
		case f := <-frames:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("no peer frame")
			return peerFrame{}
		}
	}
}

func TestWatchPeers(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "a")
	h.hook("codex", "SessionEnd", "a")
	h.hook("claude", "SessionStart", "b")
	const request = `{"id":42,"watchPeers":{"ids":["codex:a","codex:unknown"]}}`
	l, next := watchLink(t, h, request)
	first := next()
	eq(t, first.ID, 42)
	eq(t, first.Status, 200)
	eq(t, len(first.Body.Peers), 1)
	eq(t, first.Body.Peers[0], profileOf(h.session("claude:b")))
	eq(t, len(first.Body.Known), 1)
	eq(t, first.Body.Known[0].Status, "offline")

	h.hook("codex", "SessionStart", "a")
	h.hook("codex", "UserPromptSubmit", "a")
	h.at(time.Second)
	// A timestamp change alone must not be sent.
	eq(t, h.codex("a", "peers", nil).status, 200)
	eq(t, h.codex("a", "set_profile", map[string]any{"name": "alice", "title": "work", "label": "test", "note": "review"}).status, 200)
	h.hook("codex", "Stop", "a")
	for i, status := range []string{"idle", "working", "working", "idle"} {
		d := next().PeerDelta
		eq(t, len(d.Upsert), 1)
		eq(t, d.Upsert[0].Status, status)
		eq(t, d.Upsert[0].ID, "codex:a")
		eq(t, len(d.Known), 1)
		eq(t, d.Known[0], d.Upsert[0])
		if d.Removed == nil || len(d.Removed) != 0 {
			t.Fatalf("removed = %#v", d.Removed)
		}
		if i == 2 {
			p := d.Upsert[0]
			eq(t, p.Name, "alice")
			eq(t, p.Title, "work")
			eq(t, p.Label, "test")
			eq(t, p.Note, "review")
		}
	}
	h.hook("codex", "SessionEnd", "a")
	d := next().PeerDelta
	eq(t, len(d.Removed), 1)
	eq(t, d.Removed[0], "codex:a")
	eq(t, d.Known[0].Status, "offline")
	if d.Upsert == nil || len(d.Upsert) != 0 {
		t.Fatalf("upsert = %#v", d.Upsert)
	}

	// Forgetting an already offline profile changes known alone.
	h.hook("codex", "SessionEnd", "a", map[string]any{"leaves": true})
	d = next().PeerDelta
	if d.Known == nil || len(d.Known)+len(d.Removed)+len(d.Upsert) != 0 {
		t.Fatalf("leave: %+v", d)
	}
	l.Close()
	h.hook("codex", "SessionStart", "a")
	l, next = watchLink(t, h, request)
	defer l.Close()
	fresh := next()
	eq(t, fresh.Status, 200)
	eq(t, len(fresh.Body.Peers), 2)
	eq(t, fresh.Body.Known[0].Status, "idle")
}

func TestWatchPeersSilentExpiry(t *testing.T) {
	h := start(t, func(o *Options) {
		c := *o.Contract
		c.Hook.Timing.StaleSessionMs = 250
		o.Contract = &c
		o.Clock = clock.System{}
	})
	l, next := watchLink(t, h, `{"id":1,"watchPeers":{}}`)
	defer l.Close()
	first := next()
	eq(t, first.Status, 200)
	if first.Body.Peers == nil || first.Body.Known == nil {
		t.Fatalf("snapshot: %+v", first)
	}
	h.hook("codex", "SessionStart", "quiet")
	eq(t, next().PeerDelta.Upsert[0].ID, "codex:quiet")
	eq(t, next().PeerDelta.Removed[0], "codex:quiet")
}

// Two links see the same turn but each receives its own known list.
// The first change can already be queued when the snapshot is read.
func TestWatchPeersDuringBackgroundWait(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "a")
	h.hook("claude", "SessionStart", "b")
	first, a := watchLink(t, h, `{"id":1,"watchPeers":{"ids":["codex:a"]}}`)
	defer first.Close()
	second, b := watchLink(t, h, `{"id":2,"watchPeers":{"ids":["claude:b"]}}`)
	defer second.Close()
	wait := h.openHook("claude", "BackgroundWait", "b")
	defer wait.cancel()
	h.untilStatus("claude:b", "listening")
	eq(t, a().Body.Known[0].ID, "codex:a")
	eq(t, b().Body.Known[0].Status, "idle")
	h.send("a", "claude:b", "hello", false)
	wait.wait(t)
	for _, status := range []string{"listening", "working"} {
		left, right := a().PeerDelta, b().PeerDelta
		eq(t, len(left.Upsert), 1)
		eq(t, left.Upsert[0].ID, "claude:b")
		eq(t, left.Upsert[0].Status, status)
		eq(t, right.Upsert[0], left.Upsert[0])
		eq(t, left.Known[0].ID, "codex:a")
		eq(t, right.Known[0], right.Upsert[0])
	}
}
