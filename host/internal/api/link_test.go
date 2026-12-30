package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"testing"
	"time"

	"nexus/host/internal/clock"
	"nexus/host/internal/protocol"
)

// The rate limits count the requests of a device together, on whatever link
// they come, and those of another device apart.
func TestLinksOfOneAddressShareItsLimits(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, RateLimit: 0.001, RateBurst: 1, Logger: log.New(io.Discard, "", 0)})
	ask := func(address, frame string) int {
		t.Helper()
		answers := make(chan any, 1)
		l := srv.OpenLink(address, func(_ context.Context, frame any) error {
			answers <- frame
			return nil
		})
		defer l.Close()
		if err := l.Receive([]byte(frame)); err != nil {
			t.Fatal(err)
		}
		select {
		case a := <-answers:
			return a.(linkAnswer).Status
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
			return 0
		}
	}
	for frame, allowed := range map[string]int{`{"id":1,"call":{"tool":"no_such_tool"}}`: 404, `{"id":1,"hook":{"client":"web","input":{}}}`: 200} {
		for range AddressLimitFactor {
			if status := ask("device:a", frame); status != allowed {
				t.Fatalf("%s: %d, want %d", frame, status, allowed)
			}
		}
		if status := ask("device:a", frame); status != 429 {
			t.Fatalf("%s past the limit: %d", frame, status)
		}
		if status := ask("device:b", frame); status != allowed {
			t.Fatalf("%s of another device: %d", frame, status)
		}
	}
	// A call that was left waits instead of being refused, until its connection ends.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if status, body := srv.CallLater(ctx, "device:a", json.RawMessage(`{"tool":"no_such_tool"}`)); status != 0 {
		t.Fatalf("answered %d %v", status, body)
	}
}

// Any well-formed name of its own makes a program a direct client, on a link
// and over HTTP. The names of the hook clients are not for a link, and a
// caller of theirs needs what their adapter sends.
func TestDirectClientNames(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, Logger: log.New(io.Discard, "", 0)})
	answers := make(chan any, 1)
	l := srv.OpenLink("device:a", func(_ context.Context, frame any) error {
		answers <- frame
		return nil
	})
	defer l.Close()
	for name, status := range map[string]int{
		"acme": 200, "a": 200, "ai-worker-2": 200, "web": 200, "a1234567890123456789012345678901": 200,
		"claude": 400, "codex": 400, "pi": 400, "antigravity": 400,
		"": 400, "Acme": 400, "1acme": 400, "-acme": 400, "ac me": 400, "acme:x": 400, "acme\n": 400, "a12345678901234567890123456789012": 400,
	} {
		raw, _ := json.Marshal(map[string]any{"id": 1, "hook": map[string]any{"client": name, "input": map[string]any{"session_id": "s"}}})
		if err := l.Receive(raw); err != nil {
			t.Fatal(err)
		}
		if got := (<-answers).(linkAnswer).Status; got != status {
			t.Errorf("a hook event of %q on a link: %d, want %d", name, got, status)
		}
		caller, _ := json.Marshal(map[string]any{"client": name, "sessionId": "s"})
		if got := srv.parseCaller(caller); (got != nil) != (status == 200 || name == "codex" || name == "antigravity") {
			t.Errorf("caller of %q: %v", name, got)
		}
	}
	if err := l.Receive([]byte(`{"id":1,"call":{"tool":"peers","caller":{"client":"codex","sessionId":"s"}}}`)); err != nil {
		t.Fatal(err)
	}
	if got := (<-answers).(linkAnswer).Status; got != 400 {
		t.Errorf("a call of a hook client on a link: %d", got)
	}
}
