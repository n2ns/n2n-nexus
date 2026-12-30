package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"testing"
	"time"

	"nexus/host/internal/clock"
	"nexus/host/internal/modules"
	"nexus/host/internal/protocol"
)

// The rate limits count the requests of a device together, on whatever link
// they come, and those of another device apart.
func TestLinksOfOneAddressShareItsLimits(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, RateLimit: 0.001, RateBurst: 1, Logger: log.New(io.Discard, "", 0), Modules: modules.New(nil, clock.System{})})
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
