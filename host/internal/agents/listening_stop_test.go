package agents

import (
	"testing"
	"time"

	"github.com/n2ns/n2n-nexus/host/internal/store"
)

func TestAutoTurnLimitWakes(t *testing.T) {
	h := start(t, listenWait(2*time.Second), maxTurns(2))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopInactive)

	for _, n := range []string{"1", "2"} {
		waiting := h.openHook("claude", texts0BackgroundWait(), "r")
		h.untilStatus("claude:r", "listening")
		h.send("s", "claude:r", "ping "+n, false)
		wake := waiting.wait(t).str("wake")
		contains(t, wake, "ping "+n)
		contains(t, wake, "Automatic turn "+n+" of 2 since your user's last prompt; after turn 2, messages wait until your user prompts again.")
		h.claude("r", "read", nil)
		// The woken turn as the client runs it: its prompt (within the wake window), then the end of the turn.
		h.at(ms(timing.WakePromptWindowMs) / 2)
		h.hook("claude", "UserPromptSubmit", "r")
		h.hook("claude", "Stop", "r", stopInactive)
	}

	// The limit is reached: the wait still holds (meeting news would wake it), but the message only waits, unread and not announced.
	capped := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "ping 3", false)
	if out := capped.wait(t); out.str("timeout") != "" || out["timeout"] != true {
		t.Fatal(out)
	}
	eq(t, h.status("claude:r"), "idle")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'claude:r' AND status = 'unread' AND notified_at IS NULL"), 1)

	// A real prompt (no wake just before it) starts counting again and announces the message.
	contains(t, h.hook("claude", "UserPromptSubmit", "r").context(), "ping 3")
	h.claude("r", "read", nil)
	h.hook("claude", "Stop", "r", stopInactive)
	again := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "ping 4", false)
	contains(t, again.wait(t).str("wake"), "Automatic turn 1 of 2")
}

func TestAutoTurnPromptAfterWakeWindowResets(t *testing.T) {
	h := start(t, listenWait(2*time.Second), maxTurns(1))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "Stop", "r", stopInactive)
	waiting := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "ping", false)
	contains(t, waiting.wait(t).str("wake"), "Automatic turn 1 of 1")
	h.claude("r", "read", nil)
	// A prompt later than the wake window is the user's: the count starts again.
	h.at(ms(timing.WakePromptWindowMs) + time.Second)
	h.hook("claude", "UserPromptSubmit", "r")
	h.hook("claude", "Stop", "r", stopInactive)
	again := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "pong", false)
	contains(t, again.wait(t).str("wake"), "Automatic turn 1 of 1")
}

func TestAutoTurnLimitStop(t *testing.T) {
	h := start(t, maxTurns(1))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "r")
	h.send("s", "codex:r", "first", false)
	blocked := h.hook("codex", "Stop", "r", stopInactive)
	eq(t, blocked.str("decision"), "block")
	contains(t, blocked.str("reason"), "Automatic turn 1 of 1")
	h.send("s", "codex:r", "second", false)
	if out := h.hook("codex", "Stop", "r", stopInactive); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("codex:r"), "idle")
}

func TestAutoTurnLimitListeningStop(t *testing.T) {
	h := start(t, maxTurns(1))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.codex("r", "listen", map[string]any{"on": true})
	first := h.openHook("codex", "Stop", "r", stopInactive)
	h.untilStatus("codex:r", "listening")
	h.send("s", "codex:r", "one", false)
	contains(t, first.wait(t).str("reason"), "Automatic turn 1 of 1")
	// The limit is reached: the next listening Stop only waits; the message stays unread and not announced.
	h.send("s", "codex:r", "two", false)
	if out := h.hook("codex", "Stop", "r", stopActive); out != nil {
		t.Fatalf("past the limit the listening Stop was held again: %v", out)
	}
	eq(t, h.status("codex:r"), "idle")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'codex:r' AND status = 'unread' AND notified_at IS NULL"), 1)
}

func TestNoAutoTurnLimit(t *testing.T) {
	h := start(t, maxTurns(0))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "r")
	for i := 0; i < 3; i++ {
		h.send("s", "codex:r", "m", false)
		out := h.hook("codex", "Stop", "r", stopInactive)
		eq(t, out.str("decision"), "block")
		notContains(t, out.str("reason"), "Automatic turn")
		h.codex("r", "read", nil)
	}
}

// ---------------------------------------------------------------------------
// Listen mode
// ---------------------------------------------------------------------------

func TestListeningStopWakes(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.claude("r", "listen", map[string]any{"on": true})
	started := time.Now()
	waiting := h.openHook("claude", "Stop", "r", stopInactive)
	h.untilStatus("claude:r", "listening")
	h.send("s", "claude:r", "wake up", false)
	out := waiting.wait(t)
	if time.Since(started) >= listenMS*time.Millisecond {
		t.Fatalf("took %v", time.Since(started))
	}
	eq(t, out.str("decision"), "block")
	contains(t, out.str("reason"), prefix+" 1 new direct message:")
	contains(t, out.str("reason"), "wake up")
	eq(t, h.status("claude:r"), "working")
}

func TestListeningStopTimesOut(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.codex("r", "listen", map[string]any{"on": true})
	if out := h.hook("codex", "Stop", "r"); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("codex:r"), "idle")

	h.send("s", "codex:r", "old news", false)
	h.hook("codex", "UserPromptSubmit", "r")
	started := time.Now()
	if out := h.hook("codex", "Stop", "r", stopActive); out != nil {
		t.Fatal(out)
	}
	if time.Since(started) < (listenMS-20)*time.Millisecond {
		t.Fatalf("returned after %v", time.Since(started))
	}
	eq(t, h.status("codex:r"), "idle")
}

func TestListeningStopReturnsPendingAtOnce(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.claude("r", "listen", map[string]any{"on": true})
	h.send("s", "claude:r", "during continuation", false)
	out := h.hook("claude", "Stop", "r", stopActive)
	contains(t, out.str("reason"), "during continuation")
	eq(t, h.status("claude:r"), "working")
}

func TestListeningStopWokenByNotice(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "watcher")
	h.hook("codex", "SessionStart", "target")
	h.send("watcher", "codex:target", "do it", true)
	h.codex("watcher", "listen", map[string]any{"on": true})
	waiting := h.openHook("codex", "Stop", "watcher")
	h.untilStatus("codex:watcher", "listening")
	h.codex("target", "read", nil)
	if out := h.hook("codex", "Stop", "target"); out != nil {
		t.Fatal(out)
	}
	out := waiting.wait(t)
	eq(t, out.str("decision"), "block")
	if out.str("reason") != prefix+" Notices:\n- codex@proj#rget (codex:target) finished its turn." {
		t.Fatal(out.str("reason"))
	}
}

func TestListeningStopClientDisconnects(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("claude", "SessionStart", "r")
	h.claude("r", "listen", map[string]any{"on": true})
	waiting := h.openHook("claude", "Stop", "r")
	h.untilStatus("claude:r", "listening")
	waiting.cancel()
	h.untilStatus("claude:r", "idle")
}

func TestListeningStopEndsOnSessionEnd(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("claude", "SessionStart", "se")
	h.hook("codex", "SessionStart", "sender")
	h.claude("se", "listen", map[string]any{"on": true})
	waiting := h.openHook("claude", "Stop", "se")
	h.untilStatus("claude:se", "listening")
	if out := h.hook("claude", "SessionEnd", "se"); out != nil {
		t.Fatal(out)
	}
	if out := waiting.wait(t); out != nil {
		t.Fatal(out)
	}
	h.send("sender", "claude:se", "after the end", false)
	eq(t, h.status("claude:se"), "offline")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'claude:se' AND notified_at IS NULL"), 1)
}

func TestListenOffEndsWait(t *testing.T) {
	h := start(t, listenWait(30*time.Second))
	h.hook("claude", "SessionStart", "off")
	h.claude("off", "listen", map[string]any{"on": true})
	waiting := h.openHook("claude", "Stop", "off")
	h.untilStatus("claude:off", "listening")
	started := time.Now()
	eq(t, h.claude("off", "listen", map[string]any{"on": false}).result["listening"], any(false))
	if out := waiting.wait(t); out != nil {
		t.Fatal(out)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("took %v", time.Since(started))
	}
	eq(t, h.status("claude:off"), "idle")
}

func TestRestartResetsListening(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "r")
	h.codex("r", "listen", map[string]any{"on": true})
	h.stop()
	// Leave the row listening, as a host that crashed during a wait would.
	st, err := store.Open(h.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("UPDATE agent_sessions SET status = 'listening' WHERE id = 'codex:r'"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	h.open()
	eq(t, h.status("codex:r"), "idle")
	eq(t, h.session("codex:r").Listening, true)
	// Idle again, it can go stale.
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("codex:r"), "offline")
}

func TestRestartPreservesActivityAndOriginalExpiry(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "idle-gone")
	h.hook("claude", "UserPromptSubmit", "working-gone")
	h.at(ms(timing.StaleSessionMs) - time.Minute)
	h.restart()
	for _, id := range []string{"codex:idle-gone", "claude:working-gone"} {
		eq(t, h.session(id).LastActiveAt, store.ISO(h.t0))
	}
	h.hook("pi", "SessionStart", "live")
	eq(t, h.status("codex:idle-gone"), "idle") // not expired early
	eq(t, h.status("claude:working-gone"), "working")
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.restart() // restarting again must not postpone the original deadline
	h.hook("pi", "PostToolUse", "live")
	eq(t, h.status("codex:idle-gone"), "offline")
	eq(t, h.status("claude:working-gone"), "offline")
	eq(t, h.status("pi:live"), "working")
}

// A host that was stopped for longer than the stale limit: every session whose
// client kept asking for its background wait waits again, even if another
// event expired it before it reconnected. No restart renews absent sessions.
func TestRestartAfterALongStopKeepsTheWaitingSessions(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "a")
	h.hook("codex", "SessionStart", "b")
	h.hook("codex", "SessionStart", "gone")
	h.hook("codex", "SessionStart", "ended")
	h.hook("codex", "SessionEnd", "ended")
	h.hook("codex", "Stop", "a", stopInactive)
	h.hook("codex", "Stop", "b", stopInactive)
	h.stop()
	h.at(ms(timing.StaleSessionMs) + time.Minute)
	h.open()
	h.openHook("codex", texts0BackgroundWait(), "a")
	h.untilStatus("codex:a", "listening")
	eq(t, h.status("codex:b"), "offline") // no evidence yet that this client survived
	eq(t, h.status("codex:gone"), "offline")
	eq(t, h.session("codex:gone").LastActiveAt, store.ISO(h.t0))
	h.restart() // retain the distinction between timed-out and explicitly ended
	waiting := h.openHook("codex", texts0BackgroundWait(), "b")
	h.untilStatus("codex:b", "listening")
	h.send("s", "codex:b", "after the restart", false)
	contains(t, h.wokenText("b", waiting.wait(t)), "after the restart")
	// An ended session does not resume: the host tells its wait so, and the wait ends.
	if out := h.hook("codex", texts0BackgroundWait(), "ended"); out["offline"] != true || len(out) != 1 {
		t.Fatalf("ended session resumed waiting: %v", out)
	}
	eq(t, h.status("codex:ended"), "offline")
	eq(t, h.status("codex:gone"), "offline")
	// SessionEnd after expiry also prevents a late wait from reviving it.
	h.hook("codex", "SessionEnd", "gone")
	if out := h.hook("codex", texts0BackgroundWait(), "gone"); out["offline"] != true || len(out) != 1 {
		t.Fatalf("session ended after expiry resumed waiting: %v", out)
	}
}

func TestCloseEndsHeldWaits(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("claude", "SessionStart", "sd")
	h.claude("sd", "listen", map[string]any{"on": true})
	h.hook("codex", "SessionStart", "bw")
	h.hook("codex", "Stop", "bw")
	listening := h.openHook("claude", "Stop", "sd")
	background := h.openHook("codex", texts0BackgroundWait(), "bw")
	h.untilStatus("claude:sd", "listening")
	h.untilStatus("codex:bw", "listening")
	started := time.Now()
	h.ag.Close()
	if out := listening.wait(t); out != nil {
		t.Fatal(out)
	}
	if out := background.wait(t); out["timeout"] != true {
		t.Fatal(out)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("took %v", time.Since(started))
	}
	// A wait asked for after Close ends at once.
	started = time.Now()
	if out := h.hook("codex", texts0BackgroundWait(), "bw"); out["timeout"] != true {
		t.Fatal(out)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("took %v", time.Since(started))
	}
}
