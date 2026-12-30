package agents

import (
	"testing"
	"time"
)

func TestLeftBehind(t *testing.T) {
	h := start(t)
	directSession(t, h)
	const id = direct + ":app"
	deadline := func() time.Time {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return h.ag.disconnected[id]
	}
	h.ag.LinkClosed(h.link.Load())
	h.clk.Set(h.t0.Add(2 * time.Minute))
	h.ag.LeftBehind(id)
	if !deadline().Equal(h.clk.Now().Add(time.Minute)) {
		t.Fatal("missing one-minute grace after a delayed call")
	}
	h.link.Add(1)
	h.hook(direct, "SessionStart", "app")
	h.ag.LeftBehind(id)
	if !deadline().IsZero() {
		t.Fatal("a delayed call put the reconnected session on a deadline")
	}
}
