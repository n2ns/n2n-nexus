package agents

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n2ns/n2n-nexus/host/internal/store"
)

func TestBackgroundWaitWakes(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopInactive)
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "wake up", false)
	out := waiting.wait(t)
	contains(t, out.str("wake"), prefix+" 1 new direct message:")
	contains(t, out.str("wake"), "wake up")
	eq(t, h.status("claude:r"), "working")
	// The woken turn's own prompt does not announce again what the wake just announced.
	if out := h.hook("claude", "UserPromptSubmit", "r"); out != nil {
		t.Fatalf("woken prompt repeated the wake: %v", out)
	}
	// The wake showed the message whole and marked it read: a later prompt and read have nothing left.
	h.at(ms(timing.WakePromptWindowMs) + time.Second)
	if out := h.hook("claude", "UserPromptSubmit", "r"); out != nil {
		t.Fatalf("prompt after the wake: %v", out)
	}
	eq(t, len(h.claude("r", "read", nil).result["messages"].([]any)), 0)
}

// The woken turn's prompt adds nothing either when the wake left its message unread (it was cut).
func TestWokenPromptDoesNotCountWhatTheWakeAnnounced(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopInactive)
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	id := h.send("s", "claude:r", strings.Repeat("y", testContract.Hook.Limits.NotifyTextChars+10), false)
	contains(t, waiting.wait(t).str("wake"), texts.ReadRest)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread'", id), 1)
	if out := h.hook("claude", "UserPromptSubmit", "r"); out != nil {
		t.Fatalf("woken prompt repeated the wake: %v", out)
	}
}

// Claude Code compacts an idle conversation on its own and runs SessionStart (source compact)
// without a Stop after it: the conversation's background wait stays open and still wakes it.
func TestCompactingAnIdleSessionKeepsItsBackgroundWait(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopInactive)
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.hook("claude", "SessionStart", "r", map[string]any{"source": "compact"})
	eq(t, h.status("claude:r"), "listening")
	h.send("s", "claude:r", "after the compaction", false)
	contains(t, waiting.wait(t).str("wake"), "after the compaction")
}

func texts0BackgroundWait() string { return testContract.Hook.BackgroundWaitEvent }

func TestBackgroundWaitWhileTurnEnds(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "r")
	h.send("s", "codex:r", "before the turn ended", false)
	waiting := h.openHook("codex", texts0BackgroundWait(), "r") // started alongside Stop
	h.until("wait registered", func() bool { h.ag.mu.Lock(); defer h.ag.mu.Unlock(); return len(h.ag.backgroundWaits("codex:r")) == 1 })
	eq(t, h.status("codex:r"), "working")

	// Stop announces the unread message itself; the wait must not repeat it.
	eq(t, h.hook("codex", "Stop", "r", stopInactive).str("decision"), "block")
	h.codex("r", "read", nil)
	if out := h.hook("codex", "Stop", "r", stopActive); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("codex:r"), "listening")
	h.send("s", "codex:r", "after", false)
	text := h.wokenText("r", waiting.wait(t))
	contains(t, text, "after")
	notContains(t, text, "before the turn ended")
	notContains(t, text, "mcp__n2n-nexus__reply") // the Claude Code tool name is for Claude sessions only
}

func TestBackgroundWaitEnds(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r")

	cancelled := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.hook("claude", "UserPromptSubmit", "r")
	if out := cancelled.wait(t); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("claude:r"), "working")

	h.hook("claude", "Stop", "r")
	timedOut := h.openHook("claude", texts0BackgroundWait(), "r")
	eq(t, timedOut.wait(t)["timeout"], any(true))
	eq(t, h.status("claude:r"), "idle")

	gone := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	gone.cancel()
	h.untilStatus("claude:r", "idle")
}

func TestListeningStopDeliversBeforeBackgroundWait(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "UserPromptSubmit", "r")
	h.claude("r", "listen", map[string]any{"on": true})
	background := h.openHook("claude", texts0BackgroundWait(), "r") // registered first
	h.until("wait registered", func() bool { h.ag.mu.Lock(); defer h.ag.mu.Unlock(); return len(h.ag.backgroundWaits("claude:r")) == 1 })
	listening := h.openHook("claude", "Stop", "r", stopInactive)
	h.untilStatus("claude:r", "listening")
	h.until("listening stop held", func() bool { h.ag.mu.Lock(); defer h.ag.mu.Unlock(); return h.ag.listeningStop("claude:r") })
	h.send("s", "claude:r", "for the listening stop", false)
	stop := listening.wait(t)
	eq(t, stop.str("decision"), "block")
	contains(t, stop.str("reason"), "for the listening stop")
	eq(t, background.wait(t)["timeout"], any(true)) // it did not take the message

	// The next listening Stop times out; the client's next background wait delivers what arrives then.
	h.hook("claude", "Stop", "r", stopActive)
	again := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "for the background wait", false)
	out := again.wait(t)
	contains(t, out.str("wake"), "for the background wait")
	notContains(t, out.str("wake"), "for the listening stop")
}

func TestListenOnLeavesListeningWhenNothingWaits(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "r")
	h.codex("r", "listen", map[string]any{"on": true})
	if out := h.hook("codex", "Stop", "r", stopActive); out != nil { // listening Stop times out
		t.Fatal(out)
	}
	eq(t, h.status("codex:r"), "idle")
	background := h.openHook("codex", texts0BackgroundWait(), "r")
	h.untilStatus("codex:r", "listening")
	eq(t, background.wait(t)["timeout"], any(true))
	eq(t, h.status("codex:r"), "idle") // the client asks no more: it can go stale
}

func TestBackgroundWaitCountsAsActivity(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "Stop", "r", stopInactive)
	later := ms(timing.StaleSessionMs) + time.Second
	h.at(later)
	background := h.openHook("codex", texts0BackgroundWait(), "r")
	eq(t, background.wait(t)["timeout"], any(true))
	eq(t, h.session("codex:r").LastActiveAt, store.ISO(h.t0.Add(later)))
	eq(t, h.status("codex:r"), "idle")
	h.hook("claude", "SessionStart", "other") // any event expires stale sessions before the next wait
	eq(t, h.status("codex:r"), "idle")
}

func TestBackgroundWaitDoesNotKeepAWorkingSessionAlive(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "UserPromptSubmit", "r")
	h.hook("codex", "PostToolUse", "r") // working; the Stop that ends the turn is lost (host down at the time)
	stale := ms(timing.StaleSessionMs)
	h.at(stale / 2)
	if out := h.hook("codex", texts0BackgroundWait(), "r"); out["timeout"] != true { // the client's --wait asks again
		t.Fatal(out)
	}
	eq(t, h.status("codex:r"), "working")
	// The wait is not the session's own activity: without a real event the session goes stale.
	h.at(stale + time.Second)
	if out := h.hook("codex", texts0BackgroundWait(), "r"); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("codex:r"), "offline")
	h.restart()
	if out := h.hook("codex", texts0BackgroundWait(), "r"); out != nil {
		t.Fatalf("expired working session resumed waiting: %v", out)
	}
	eq(t, h.status("codex:r"), "offline")
}

// A session's own event ends its background wait before the expiry check runs:
// what that check finds reaches the event itself, not a wake nobody asked for.
func TestOwnEventEndsTheBackgroundWaitBeforeTheExpiryCheck(t *testing.T) {
	h := start(t, listenWait(time.Minute), maxTurns(1))
	h.hook("codex", "SessionStart", "w")
	h.hook("claude", "SessionStart", "t")
	h.hook("claude", "UserPromptSubmit", "t") // working, then never heard of again
	h.send("w", "claude:t", "task", true)
	h.hook("codex", "Stop", "w", stopActive)
	waiting := h.openHook("codex", texts0BackgroundWait(), "w")
	h.untilStatus("codex:w", "listening")
	h.at(ms(timing.StaleSessionMs) + time.Second)
	// w's own prompt is the first event to find t stale.
	ctx := h.hook("codex", "UserPromptSubmit", "w").context()
	if out := waiting.wait(t); out != nil {
		t.Fatalf("the session's own prompt woke its background wait: %v", out)
	}
	contains(t, ctx, "claude@proj#t (claude:t) went offline.")
	h.ag.mu.Lock()
	turns := h.ag.autoTurns["codex:w"]
	h.ag.mu.Unlock()
	eq(t, turns, 0) // the user's prompt is no automatic turn
}

// A message that only a tool call announced during a turn its Stop continued
// (the context may have been a sub-agent's) is offered again when that turn ends.
func TestContinuedTurnOffersToolAnnouncedMessagesAgain(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "UserPromptSubmit", "r")
	h.send("s", "claude:r", "first", false)
	eq(t, h.hook("claude", "Stop", "r", stopInactive).str("decision"), "block") // the turn continues
	id := h.send("s", "claude:r", "second", false)
	contains(t, h.hook("claude", "PostToolUse", "r").context(), "second")
	// The Stop of a continued turn holds nothing; the background wait delivers the message as new.
	if out := h.hook("claude", "Stop", "r", stopActive); out != nil {
		t.Fatal(out)
	}
	wake := h.openHook("claude", texts0BackgroundWait(), "r").wait(t).str("wake")
	contains(t, wake, prefix+" 1 new direct message:")
	contains(t, wake, "second")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'read'", id), 1)
}

func TestContinuedTurnOffersToolAnnouncedMessagesAgainWhileListening(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.claude("r", "listen", map[string]any{"on": true})
	h.hook("claude", "UserPromptSubmit", "r")
	h.send("s", "claude:r", "first", false)
	eq(t, h.hook("claude", "Stop", "r", stopInactive).str("decision"), "block")
	h.send("s", "claude:r", "second", false)
	contains(t, h.hook("claude", "PostToolUse", "r").context(), "second")
	held := h.hook("claude", "Stop", "r", stopActive)
	eq(t, held.str("decision"), "block")
	contains(t, held.str("reason"), "second")
	// Shown whole in the text that drives the turn: read, so the next Stop only waits.
	if out := h.hook("claude", "Stop", "r", stopActive); out != nil {
		t.Fatal(out)
	}
}

// Offered again once: a message that is still unread after that (cut in the
// wake) is not offered a second time.
func TestToolAnnouncedMessageIsOfferedAgainOnce(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "UserPromptSubmit", "r")
	h.send("s", "claude:r", "first", false)
	eq(t, h.hook("claude", "Stop", "r", stopInactive).str("decision"), "block")
	big := strings.Repeat("y", testContract.Hook.Limits.NotifyTextChars+10)
	id := h.send("s", "claude:r", big, false)
	contains(t, h.hook("claude", "PostToolUse", "r").context(), texts.ReadRest)
	h.hook("claude", "Stop", "r", stopActive)
	contains(t, h.openHook("claude", texts0BackgroundWait(), "r").wait(t).str("wake"), texts.ReadRest)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread' AND notified_at IS NOT NULL", id), 1)
	// The woken turn: its prompt, a Stop that holds once for the unread message (as for any), and its end.
	h.hook("claude", "UserPromptSubmit", "r")
	contains(t, h.hook("claude", "Stop", "r", stopInactive).str("reason"), fmt.Sprintf(texts.EarlierUnread, 1))
	if out := h.hook("claude", "Stop", "r", stopActive); out != nil {
		t.Fatal(out)
	}
	if out := h.openHook("claude", texts0BackgroundWait(), "r").wait(t); out["timeout"] != true {
		t.Fatalf("offered a second time: %v", out)
	}
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread' AND notified_at IS NOT NULL", id), 1)
}

func TestBackgroundWaitUnknownSession(t *testing.T) {
	h := start(t)
	if out := h.hook("claude", texts0BackgroundWait(), "nobody"); out != nil {
		t.Fatal(out)
	}
	eq(t, h.count("SELECT COUNT(*) FROM agent_sessions"), 0)
}
