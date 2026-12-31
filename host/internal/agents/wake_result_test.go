package agents

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/store"
)

// logTo makes the host log into buf from now on.
func (h *harness) logTo(buf *bytes.Buffer) {
	h.ag.mu.Lock()
	defer h.ag.mu.Unlock()
	h.ag.o.Logger = log.New(buf, "", 0)
}

// wakeResult reports a delivery as a background wait does.
func wakeResult(dispatchID string, ok bool) map[string]any {
	return map[string]any{"dispatch_id": dispatchID, "ok": ok, "cwd": nil}
}

// wokenSession starts codex:s and claude:r (idle) and returns
// the wake a background wait of r gets for a message from s and a notice.
func wokenSession(t *testing.T, h *harness) hookOutput {
	t.Helper()
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopActive)
	eq(t, h.status("claude:r"), "idle")
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	// A notice stored without waking anyone: the message below wakes the wait with both.
	// With the lock, because the wait looks for messages once more after it is listening.
	h.ag.mu.Lock()
	_, err := h.ag.storage.db().Exec("INSERT INTO agent_notices (session_id, text, created_at) VALUES ('claude:r', 'a notice for r', '2026-01-01T00:00:00.000Z')")
	h.ag.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	h.send("s", "claude:r", "ping", false)
	out := waiting.wait(t)
	contains(t, out.str("wake"), "ping")
	contains(t, out.str("wake"), "a notice for r")
	if out.str("dispatchId") == "" {
		t.Fatalf("wake without dispatchId: %v", out)
	}
	eq(t, h.status("claude:r"), "working")
	eq(t, h.notifiedCount(), 2)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'claude:r' AND status = 'read'"), 1) // shown whole in the wake
	return out
}

func (h *harness) notifiedCount() int {
	return h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'claude:r' AND notified_at IS NOT NULL") +
		h.count("SELECT COUNT(*) FROM agent_notices WHERE session_id = 'claude:r' AND notified_at IS NOT NULL")
}

func (h *harness) agentState(id string) (autoTurns int, woken, pending bool) {
	h.ag.mu.Lock()
	defer h.ag.mu.Unlock()
	_, woken = h.ag.delivery.wokenAt[id]
	return h.ag.delivery.autoTurns[id], woken, h.ag.delivery.dispatches[id] != nil
}

func TestWakeResultFailedUndoesTheWake(t *testing.T) {
	h := start(t, listenWait(5*time.Second), maxTurns(2))
	out := wokenSession(t, h)
	contains(t, out.str("wake"), "Automatic turn 1 of 2")
	turns, woken, pending := h.agentState("claude:r")
	eq(t, turns, 1)
	eq(t, woken, true)
	eq(t, pending, true)
	before := h.session("claude:r").LastActiveAt
	var logged bytes.Buffer
	h.logTo(&logged)

	h.at(time.Minute)
	if res := h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), false)); res != nil {
		t.Fatalf("WakeResult output: %v", res)
	}
	eq(t, h.status("claude:r"), "idle")
	// The failed wake is in the host log, with the session, the wake and what is delivered again.
	eq(t, strings.Count(logged.String(), "\n"), 1)
	contains(t, logged.String(), "wake "+out.str("dispatchId")+" of claude:r was not delivered")
	contains(t, logged.String(), "1 message(s) and 1 notice(s)")
	eq(t, h.notifiedCount(), 0)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'claude:r' AND status = 'unread' AND read_at IS NULL"), 1)
	turns, woken, pending = h.agentState("claude:r")
	eq(t, turns, 0)
	eq(t, woken, false)
	eq(t, pending, false)
	eq(t, h.session("claude:r").LastActiveAt, before) // a report, not activity

	// The next background wait delivers the same message and notice again, as the first automatic turn.
	again := h.openHook("claude", texts0BackgroundWait(), "r").wait(t)
	contains(t, again.str("wake"), "ping")
	contains(t, again.str("wake"), "a notice for r")
	contains(t, again.str("wake"), "Automatic turn 1 of 2")
}

func TestWakeResultFailedAfterRealEventChangesNothing(t *testing.T) {
	h := start(t, listenWait(5*time.Second), maxTurns(2))
	out := wokenSession(t, h)
	h.hook("claude", "UserPromptSubmit", "r") // the woken turn started
	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), false))
	eq(t, h.status("claude:r"), "working")
	eq(t, h.notifiedCount(), 2)
	turns, _, pending := h.agentState("claude:r")
	eq(t, turns, 1)
	eq(t, pending, false)
}

func TestWakeResultDelivered(t *testing.T) {
	h := start(t, listenWait(5*time.Second), maxTurns(2))
	out := wokenSession(t, h)
	var logged bytes.Buffer
	h.logTo(&logged)
	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), true))
	_, _, pending := h.agentState("claude:r")
	eq(t, pending, false)
	// A later failure report for the same wake is ignored: it was settled.
	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), false))
	eq(t, h.status("claude:r"), "working")
	eq(t, logged.String(), "") // a delivered wake and an ignored report log nothing
	eq(t, h.notifiedCount(), 2)
	turns, _, _ := h.agentState("claude:r")
	eq(t, turns, 1)
}

func TestWakeResultUnknownDispatchIgnored(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	out := wokenSession(t, h)
	// A background wait held meanwhile (it does not deliver while the session is working).
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.until("wait registered", func() bool { h.ag.mu.Lock(); defer h.ag.mu.Unlock(); return len(h.ag.waiters["claude:r"]) == 1 })

	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult("not-this-one", false))
	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult("", false))
	eq(t, h.status("claude:r"), "working")
	eq(t, h.notifiedCount(), 2)
	_, _, pending := h.agentState("claude:r")
	eq(t, pending, true)

	// The matching report undoes the wake, and the held wait (not cancelled by the reports) delivers it again.
	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), false))
	redelivered := waiting.wait(t)
	contains(t, redelivered.str("wake"), "ping")
	contains(t, redelivered.str("wake"), "a notice for r")
	if redelivered.str("dispatchId") == out.str("dispatchId") {
		t.Fatal("a new wake reused the dispatchId")
	}
	eq(t, h.status("claude:r"), "working")
}

func TestFailedWakeDoesNotRedeliverAnExpiredAssignment(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopActive)
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	at := store.ISO(h.t0)
	if _, err := h.ag.storage.db().Exec("INSERT INTO tasks (id, status, ttl, created_at, updated_at) VALUES ('t', 'pending', 100, ?, ?)", at, at); err != nil {
		t.Fatal(err)
	}
	sent := h.codex("s", "assign_task", map[string]any{"taskId": "t", "to": "claude:r", "brief": "short-lived assignment"})
	eq(t, sent.status, 200)
	first := waiting.wait(t)
	contains(t, first.str("wake"), "short-lived assignment")
	second := h.openHook("claude", texts0BackgroundWait(), "r")
	h.until("another background wait", func() bool {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return len(h.ag.waiters["claude:r"]) > 0
	})
	h.at(100 * time.Millisecond)
	h.hook("claude", testContract.Hook.WakeResultEvent, "r", wakeResult(first.str("dispatchId"), false))
	h.send("s", "claude:r", "fresh work", false)
	out := second.wait(t)
	contains(t, out.str("wake"), "fresh work")
	if strings.Contains(out.str("wake"), "short-lived assignment") {
		t.Fatal("expired assignment redelivered to the waiting client")
	}
}
