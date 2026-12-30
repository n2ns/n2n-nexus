package agents

import (
	"testing"
	"time"
)

func TestPiInterruptOnlyEndsItsOwnTurn(t *testing.T) {
	h := start(t)
	first := map[string]any{"prompt_id": "first"}
	second := map[string]any{"prompt_id": "second"}
	h.hook("pi", "SessionStart", "p")
	h.hook("pi", "UserPromptSubmit", "p", first)
	h.hook("pi", "UserPromptSubmit", "p", second)
	h.hook("pi", "Interrupt", "p", first)
	eq(t, h.status("pi:p"), "working")
	h.hook("pi", "Interrupt", "p")
	eq(t, h.status("pi:p"), "working")
	h.hook("pi", "Interrupt", "p", second)
	eq(t, h.status("pi:p"), "idle")

	h.hook("pi", "UserPromptSubmit", "p", first)
	h.hook("pi", "SessionEnd", "p")
	h.hook("pi", "Interrupt", "p", first)
	eq(t, h.status("pi:p"), "offline")
}

// What waited when the user interrupted stays for their next prompt; what comes later wakes the session.
func TestPiInterruptHoldsWhatWaited(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	first := map[string]any{"prompt_id": "first"}
	h.hook("codex", "SessionStart", "s")
	h.hook("pi", "SessionStart", "p")
	h.hook("pi", "UserPromptSubmit", "p", first)
	h.send("s", "pi:p", "before the interrupt", false)
	h.hook("pi", "Interrupt", "p", first)
	wait := h.openHook("pi", texts0BackgroundWait(), "p", first)
	h.untilStatus("pi:p", "listening")
	h.send("s", "pi:p", "after the interrupt", false)
	wake := wait.wait(t).str("wake")
	contains(t, wake, "after the interrupt")
	notContains(t, wake, "before the interrupt")
	h.hook("pi", "UserPromptSubmit", "p", map[string]any{"prompt_id": "woken"})
	h.hook("pi", "Stop", "p", stopInactive)
	contains(t, h.hook("pi", "UserPromptSubmit", "p", map[string]any{"prompt_id": "second"}).context(), "before the interrupt")
}

// The host no longer knows the turn after a restart, but it knows when pi has started anew since.
func TestPiInterruptAfterAHostRestart(t *testing.T) {
	first := map[string]any{"prompt_id": "first"}
	h := start(t)
	h.hook("pi", "SessionStart", "p")
	h.hook("pi", "UserPromptSubmit", "p", first)
	h.restart()
	h.hook("pi", "PostToolUse", "p")
	eq(t, h.status("pi:p"), "working")
	h.hook("pi", "Interrupt", "p", first)
	eq(t, h.status("pi:p"), "idle")

	h.hook("pi", "UserPromptSubmit", "p", first)
	h.restart()
	h.hook("pi", "SessionStart", "p", map[string]any{"source": "reload"})
	h.hook("pi", "PostToolUse", "p")
	h.hook("pi", "Interrupt", "p", first)
	eq(t, h.status("pi:p"), "working")
}

// A host that keeps what waited says so with each Interrupt; an older one answers nothing, and pi then opens no wait.
func TestPiInterruptSaysThatTheHostHolds(t *testing.T) {
	h := start(t)
	h.hook("pi", "SessionStart", "p")
	h.hook("pi", "UserPromptSubmit", "p", map[string]any{"prompt_id": "first"})
	for _, turn := range []string{"late", "first", "first"} {
		if out := h.hook("pi", "Interrupt", "p", map[string]any{"prompt_id": turn}); out["holds"] != true {
			t.Fatalf("Interrupt of %s: %v", turn, out)
		}
	}
	h.hook("codex", "SessionStart", "c")
	if out := h.hook("codex", "Interrupt", "c"); out != nil {
		t.Fatalf("Codex got %v", out)
	}
}
