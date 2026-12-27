package agents

import (
	"fmt"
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

// Stop never waits for messages: it ends the turn at once, whether the
// background wait of that turn came before it or comes after it, and every later
// message wakes the session, however many come one after another.
func TestStopReturnsAtOnceAndEveryLaterMessageWakes(t *testing.T) {
	for _, client := range []string{"claude", "codex", "pi", "antigravity"} {
		t.Run(client, func(t *testing.T) {
			h := start(t, listenWait(time.Minute))
			id := client + ":r"
			h.hook("codex", "SessionStart", "s")
			h.hook(client, "SessionStart", "r")
			for i := range 12 {
				h.hook(client, "UserPromptSubmit", "r")
				var waiting *held
				if i%2 == 0 {
					waiting = h.openHook(client, texts0BackgroundWait(), "r")
				}
				started := time.Now()
				if out := h.hook(client, "Stop", "r", stopInactive); out != nil {
					t.Fatalf("round %d: Stop printed %v", i, out)
				}
				if took := time.Since(started); took > time.Second {
					t.Fatalf("round %d: Stop took %v", i, took)
				}
				if waiting == nil {
					waiting = h.openHook(client, texts0BackgroundWait(), "r")
				}
				h.untilStatus(id, "listening")
				h.send("s", id, fmt.Sprintf("message %d", i), false)
				if out := waiting.wait(t); out.str("wake") == "" {
					t.Fatalf("round %d: not woken: %v", i, out)
				}
				eq(t, h.status(id), "working")
			}
		})
	}
}

func TestRestartDropsPresenceUntilLiveActivity(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "idle-gone")
	h.hook("claude", "UserPromptSubmit", "working-gone")
	h.at(time.Minute)
	h.hook("claude", "PostToolUse", "working-gone")
	eq(t, h.session("claude:working-gone").LastActiveAt, store.ISO(h.t0.Add(time.Minute)))
	h.restart()
	eq(t, h.count("SELECT COUNT(*) FROM session_runtime"), 0)
	for _, id := range []string{"codex:idle-gone", "claude:working-gone"} {
		eq(t, h.status(id), "offline")
		eq(t, h.session(id).HasRuntime, false)
	}
	h.hook("claude", texts0BackgroundWait(), "working-gone", map[string]any{"turn_wait": true})
	eq(t, h.status("claude:working-gone"), "offline")
	h.hook("claude", "PreToolUse", "working-gone", map[string]any{"tool_name": "Bash"})
	eq(t, h.status("claude:working-gone"), "working")
	eq(t, h.status("codex:idle-gone"), "offline")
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
	eq(t, h.session("codex:gone").HasRuntime, false)
	h.restart()
	waiting := h.openHook("codex", texts0BackgroundWait(), "b")
	h.untilStatus("codex:b", "listening")
	h.send("s", "codex:b", "after the restart", false)
	contains(t, h.wokenText("b", waiting.wait(t)), "after the restart")
	// Explicit endings are authoritative within this host lifetime.
	h.hook("codex", "SessionEnd", "ended")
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
	h.hook("codex", "SessionStart", "bw")
	h.hook("codex", "Stop", "bw")
	background := h.openHook("codex", texts0BackgroundWait(), "bw")
	h.untilStatus("codex:bw", "listening")
	started := time.Now()
	h.ag.Close()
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
