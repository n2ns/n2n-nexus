package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/clock"
	"nexus/host/internal/modules"
	"nexus/host/internal/protocol"
)

func TestPhoneLink(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var paired string
	s := New(Options{Contract: contract, Clock: clock.System{}, Modules: modules.New(nil, clock.System{}), LinkClosed: func(int64) {},
		Relays: func() []string { return []string{"wss://b.example", "wss://a.example"} },
		Paired: func(hash string) { paired = hash }})
	received := make(chan any, 8)
	l := s.OpenLink("device:a", func(_ context.Context, frame any) error { received <- frame; return nil })
	defer s.CloseLinks()
	defer l.Close()
	next := func() any {
		t.Helper()
		select {
		case f := <-received:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("no frame")
			return nil
		}
	}
	ask := func(request string, status int, want string) {
		t.Helper()
		if err := l.Receive([]byte(`{"id":7,` + request + `}`)); err != nil {
			t.Fatal(err)
		}
		a := next().(linkAnswer)
		if a.ID != 7 || a.Status != status {
			t.Fatalf("got id %d status %d, want 7 and %d", a.ID, a.Status, status)
		}
		if got, err := json.Marshal(a.Body); err != nil || want != "" && string(got) != want {
			t.Fatalf("body %s, want %s: %v", got, want, err)
		}
	}
	ask(`"relays":true`, 200, `{"relays":["wss://b.example","wss://a.example"]}`)
	ask(`"paired":"`+strings.Repeat("z", 64)+`"`, 400, "")
	if paired != "" {
		t.Fatal("accepted invalid digest")
	}
	ask(`"paired":"`+digest+`"`, 200, `{"ok":true}`)
	if paired != digest {
		t.Fatal("missing pairing confirmation")
	}

	for _, tc := range []struct {
		name, key, delta string
		register         func(WatchFunc)
	}{
		{"watchTurns", "turns", "turnDelta", s.SetTurnWatch},
		{"watchApprovals", "approvals", "approvalDelta", s.SetApprovalWatch},
	} {
		var watch *Watch
		stopped := false
		tc.register(func(w *Watch) (func(), error) {
			watch = w
			w.Snapshot(map[string]any{tc.key: []any{}})
			return func() { stopped = true }, nil
		})
		t.Cleanup(func() {
			if !stopped {
				t.Errorf("%s still active after close", tc.name)
			}
		})
		ask(`"`+tc.name+`":{"unknown":true}`, 400, "")
		ask(`"`+tc.name+`":{}`, 200, `{"`+tc.key+`":[]}`)
		watch.Delta("change")
		if next().(map[string]any)[tc.delta] != "change" {
			t.Errorf("missing %s", tc.delta)
		}
		ask(`"`+tc.name+`":{}`, 400, "")
	}
	s.SetApprove(func(_ bool, id string, allow bool, message string, answers map[string]string) (int, any) {
		if id == "gone" {
			return 410, errorBody("gone")
		}
		if id != "a" || allow || message != "wait" || answers["q"] != "one, two" {
			t.Error("wrong approval")
		}
		return 200, map[string]bool{"ok": true}
	})
	ask(`"approve":{"approval":"a"}`, 400, "")
	ask(`"approve":{"approval":"a","allow":true,"answers":{"q":1}}`, 400, "")
	ask(`"approve":{"approval":"gone","allow":true}`, 410, "")
	ask(`"approve":{"approval":"a","allow":false,"message":"wait","answers":{"q":"one, two"}}`, 200, `{"ok":true}`)
}
