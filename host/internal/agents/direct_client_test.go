package agents

import (
	"testing"
	"time"
)

// direct is a program the host has never heard of, which calls it itself under a name of its own.
const direct = "acme"

func (h *harness) direct(sessionID, tool string, args map[string]any) toolReply {
	h.t.Helper()
	return h.call(map[string]any{"client": direct, "sessionId": sessionID}, tool, args)
}

// confirm reports the wake as delivered and ends the turn it began.
func (h *harness) confirm(sessionID string, wake hookOutput) {
	h.t.Helper()
	h.hook(direct, "WakeResult", sessionID, map[string]any{"dispatch_id": wake.str("dispatchId"), "ok": true})
	h.hook(direct, "Stop", sessionID, map[string]any{"stop_hook_active": true})
}

// A direct client listens and gets its messages with BackgroundWait alone: it sends no SessionPulse.
func TestDirectClientListensAndIsWokenByItsWait(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	if r := h.direct("app", "peers", nil); r.status == 200 {
		t.Fatal("a session that has not registered was accepted")
	}
	h.hook("codex", "SessionStart", "one", map[string]any{"title": "One"})
	h.hook(direct, "SessionStart", "app", map[string]any{"title": "App", "cwd": ""})
	eq(t, h.status(direct+":app"), "idle")
	wait := h.openHook(direct, "BackgroundWait", "app")
	h.untilStatus(direct+":app", "listening")

	id := h.send("one", direct+":app", "hello", false)
	wake := wait.wait(t)
	contains(t, wake.str("wake"), "hello")
	eq(t, wake["messageIds"].([]any)[0], any(id))
	eq(t, h.status(direct+":app"), "working")
	h.confirm("app", wake)

	// It assigns work and is woken with the report.
	wait = h.openHook(direct, "BackgroundWait", "app")
	h.untilStatus(direct+":app", "listening")
	self, _ := h.direct("app", "peers", nil).result["self"].(map[string]any)
	eq(t, self["client"], any(direct))
	eq(t, self["title"], any("App"))
	r := h.direct("app", "assign_task", map[string]any{"to": "codex:one", "brief": "look it up"})
	eq(t, r.status, 200)
	report := h.codex("one", "report_task", map[string]any{
		"taskId": r.result["taskId"], "dispatchId": r.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "found it"})
	eq(t, report.status, 200)
	wake = wait.wait(t)
	contains(t, wake.str("wake"), "found it")
	h.confirm("app", wake)

	h.hook(direct, "SessionEnd", "app")
	eq(t, h.status(direct+":app"), "offline")
}
