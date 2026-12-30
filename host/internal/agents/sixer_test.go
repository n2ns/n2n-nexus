package agents

import (
	"testing"
	"time"
)

func (h *harness) sixer(sessionID, tool string, args map[string]any) toolReply {
	h.t.Helper()
	return h.call(map[string]any{"client": "sixer", "sessionId": sessionID}, tool, args)
}

// Sixer registers with SessionStart, listens while his pulses come and hands out tasks.
func TestSixerListensAndHandsOutTasks(t *testing.T) {
	h := start(t)
	if r := h.sixer("six", "peers", nil); r.status == 200 {
		t.Fatal("a session that has not registered was accepted")
	}
	monitor := map[string]any{"monitor_id": "run-1", "title": "老六", "cwd": ""}
	eq(t, h.hook("sixer", "SessionStart", "six", monitor)["nexusMonitor"], any(true))
	eq(t, h.hook("sixer", "SessionPulse", "six", monitor)["active"], any(true))
	eq(t, h.status("sixer:six"), "listening")

	h.hook("codex", "SessionStart", "one", map[string]any{"title": "一号"})
	r := h.sixer("six", "peers", nil)
	eq(t, r.status, 200)
	self, _ := r.result["self"].(map[string]any)
	eq(t, self["id"], any("sixer:six"))
	eq(t, self["client"], any("sixer"))
	eq(t, self["title"], any("老六"))
	eq(t, len(r.result["peers"].([]any)), 1)

	r = h.sixer("six", "assign_task", map[string]any{"to": "codex:one", "brief": "look it up"})
	eq(t, r.status, 200)
	report := h.call(map[string]any{"client": "codex", "sessionId": "one"}, "report_task", map[string]any{
		"taskId": r.result["taskId"], "dispatchId": r.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "found it"})
	eq(t, report.status, 200)
	messages, _ := h.sixer("six", "read", nil).result["messages"].([]any)
	eq(t, len(messages), 1)
	contains(t, messages[0].(map[string]any)["text"].(string), "found it")
	eq(t, h.status("sixer:six"), "listening")
}

func TestSixerGoesOfflineWithItsProgram(t *testing.T) {
	h := start(t)
	monitor := map[string]any{"monitor_id": "run-1"}
	h.hook("sixer", "SessionStart", "six", monitor)
	h.hook("sixer", "SessionPulse", "six", monitor)

	// Quiet for hours, but the program runs.
	for at := 30 * time.Second; at < 2*time.Hour; at += 30 * time.Second {
		h.at(at)
		h.hook("sixer", "SessionPulse", "six", monitor)
	}
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("sixer:six"), "listening")

	// It was killed.
	h.at(2*time.Hour + 46*time.Second)
	h.hook("codex", "UserPromptSubmit", "other")
	eq(t, h.status("sixer:six"), "offline")

	// Only the computer slept.
	eq(t, h.hook("sixer", "SessionPulse", "six", monitor)["active"], any(true))
	eq(t, h.status("sixer:six"), "listening")

	h.hook("sixer", "SessionEnd", "six", monitor)
	eq(t, h.status("sixer:six"), "offline")
	eq(t, h.hook("sixer", "SessionPulse", "six", monitor)["active"], any(false))
}
