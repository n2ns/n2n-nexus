package agents

import "testing"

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
