package agents

import (
	"testing"
	"time"
)

func TestSessionPulse(t *testing.T) {
	for _, client := range []string{"codex", "claude", "pi", "antigravity"} {
		t.Run(client, func(t *testing.T) {
			h := start(t)
			id := client + ":r"
			offer := map[string]any{"monitor_id": "one"}
			pulse := func(token string, exited bool) any {
				return h.hook(client, "SessionPulse", "r", map[string]any{"monitor_id": token, "exited": exited})["active"]
			}
			eq(t, h.hook(client, "SessionStart", "r", offer)["nexusMonitor"], any(true))
			eq(t, pulse("one", false), any(true))
			eq(t, h.hook(client, "UserPromptSubmit", "r", map[string]any{"monitor_id": "unused"})["nexusMonitor"], nil)
			eq(t, pulse("unused", true), any(false))
			eq(t, h.status(id), "working")
			eq(t, pulse("one", true), any(false))
			eq(t, h.status(id), "offline")
			eq(t, pulse("one", false), any(false))
			eq(t, h.status(id), "offline")

			// Replacing a pending launch and resuming must invalidate old exit reports.
			h.hook(client, "SessionStart", "r", offer)
			eq(t, h.hook(client, "UserPromptSubmit", "r", map[string]any{"monitor_id": "two"})["nexusMonitor"], any(true))
			eq(t, pulse("one", true), any(false))
			eq(t, pulse("two", false), any(true))
			h.hook(client, "SessionStart", "r", map[string]any{"monitor_id": "three"})
			eq(t, pulse("two", true), any(false))
			eq(t, h.status(id), "idle")
			eq(t, pulse("three", true), any(false)) // exited before first heartbeat
			eq(t, h.status(id), "offline")
			h.hook(client, "SessionStart", "r", offer)
			h.hook(client, "SessionEnd", "r")
			eq(t, pulse("one", false), any(false))
		})
	}
}

// The Codex daemon restarts by itself after an upgrade and loads its conversations again.
func TestMonitorDaemonRestart(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	for _, r := range []string{"waiting", "busy"} {
		h.hook("codex", "SessionStart", r, map[string]any{"monitor_id": "m"})
		h.hook("codex", "SessionPulse", r, map[string]any{"monitor_id": "m"})
	}
	h.openHook("codex", texts0BackgroundWait(), "waiting")
	h.untilStatus("codex:waiting", "listening")
	h.hook("codex", "UserPromptSubmit", "busy")
	restarted := map[string]any{"monitor_id": "m", "restarted": true}
	eq(t, h.hook("codex", "SessionPulse", "waiting", restarted)["active"], any(true))
	eq(t, h.status("codex:waiting"), "listening")
	// A turn that was cut off never ends by itself.
	eq(t, h.hook("codex", "SessionPulse", "busy", restarted)["active"], any(false))
	eq(t, h.status("codex:busy"), "offline")
}

func TestMonitorDeadline(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	offer := map[string]any{"monitor_id": "m"}
	for _, r := range []string{"idle", "waiting", "busy", "no-pid"} {
		h.hook("codex", "SessionStart", r, offer)
		if r != "no-pid" {
			h.hook("codex", "SessionPulse", r, offer)
		}
	}
	h.hook("codex", "UserPromptSubmit", "busy")
	w := h.openHook("codex", texts0BackgroundWait(), "waiting")
	h.untilStatus("codex:waiting", "listening")
	h.send("no-pid", "codex:busy", "task", true)
	ttl := ms(timing.SessionExpiryMs)
	h.at(ttl - time.Second)
	n, err := h.ag.OnlineSessions()
	if err != nil {
		t.Fatal(err)
	}
	eq(t, n, 4)
	h.at(ttl)
	announcement := h.hook("codex", "UserPromptSubmit", "no-pid").context()
	contains(t, announcement, "(codex:busy) went offline.")
	eq(t, w.wait(t)["timeout"], any(true))
	for _, r := range []string{"idle", "waiting", "busy"} {
		eq(t, h.status("codex:"+r), "offline")
		eq(t, h.hook("codex", "SessionPulse", r, offer)["active"], any(true))
		eq(t, h.status("codex:"+r), "offline")
	}
	eq(t, h.session("codex:busy").StaleFrom, "working")
	eq(t, h.session("codex:idle").StaleFrom, "idle")
	w = h.openHook("codex", texts0BackgroundWait(), "waiting")
	h.untilStatus("codex:waiting", "listening")
	h.send("no-pid", "codex:waiting", "after reconnect", false)
	if w.wait(t).str("wake") == "" {
		t.Fatal("reconnected waiter was not woken")
	}
	h.hook("codex", "PostToolUse", "busy")
	eq(t, h.status("codex:busy"), "working")
	h.at(2 * ttl)
	h.hook("codex", "UserPromptSubmit", "no-pid")
	eq(t, h.status("codex:busy"), "offline")
}

func TestMonitorDisconnectToken(t *testing.T) {
	h := start(t)
	offer := map[string]any{"monitor_id": "m"}
	for _, r := range []string{"gone", "resumed", "ended", "late"} {
		h.hook("codex", "SessionStart", r, offer)
		h.hook("codex", "SessionPulse", r, offer)
	}
	h.at(ms(timing.SessionExpiryMs) + time.Second)
	eq(t, h.hook("codex", "SessionPulse", "late", offer)["active"], any(true))
	eq(t, h.status("codex:late"), "offline")
	h.hook("codex", "SessionEnd", "ended")
	eq(t, h.hook("codex", "SessionPulse", "ended", offer)["active"], any(false))
	eq(t, h.hook("codex", texts0BackgroundWait(), "ended")["offline"], any(true))
	next := map[string]any{"monitor_id": "new"}
	eq(t, h.hook("codex", "UserPromptSubmit", "resumed", next)["nexusMonitor"], any(true))
	eq(t, h.hook("codex", "SessionPulse", "resumed", map[string]any{"monitor_id": "m", "exited": true})["active"], any(false))
	eq(t, h.status("codex:resumed"), "working")
	h.at(ms(timing.StaleSessionMs))
	eq(t, h.hook("codex", "SessionPulse", "gone", offer)["active"], any(false))
}

func TestMonitorSilentTurnAndRestart(t *testing.T) {
	h := start(t)
	offer := map[string]any{"monitor_id": "m"}
	h.hook("claude", "SessionStart", "r", offer)
	h.hook("claude", "UserPromptSubmit", "r")
	h.hook("claude", "SessionStart", "idle", offer)
	before := h.session("claude:r").LastActiveAt
	for d := time.Duration(0); d <= ms(timing.StaleSessionMs); d += ms(timing.SessionExpiryMs) / 2 {
		h.at(d)
		for _, id := range []string{"r", "idle"} {
			eq(t, h.hook("claude", "SessionPulse", id, offer)["active"], any(true))
		}
	}
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("claude:r"), "working")
	eq(t, h.session("claude:r").LastActiveAt, before)
	eq(t, h.status("claude:idle"), "offline")
	h.restart()
	eq(t, h.hook("claude", "SessionPulse", "r", offer)["active"], any(false))
	eq(t, h.hook("claude", "UserPromptSubmit", "r", offer)["nexusMonitor"], any(true))
}

func TestMonitorCannotMaskLostStop(t *testing.T) {
	h := start(t)
	token := map[string]any{"monitor_id": "m"}
	for _, id := range []string{"lost", "next", "standby", "continued"} {
		h.hook("claude", "SessionStart", id, token)
		h.hook("claude", "UserPromptSubmit", id)
		h.hook("claude", "SessionPulse", id, token)
		h.hook("claude", texts0BackgroundWait(), id, map[string]any{"turn_wait": id == "standby"})
	}
	h.hook("claude", "UserPromptSubmit", "next", map[string]any{"prompt_id": "new"})
	h.hook("claude", texts0BackgroundWait(), "next", map[string]any{"prompt_id": "old"})
	h.hook("codex", "SessionStart", "sender")
	h.send("sender", "claude:continued", "continue", false)
	h.hook("claude", "Stop", "continued")
	h.hook("claude", "PostToolUse", "continued")
	h.hook("claude", texts0BackgroundWait(), "continued")
	for d := time.Duration(0); d <= ms(timing.StaleSessionMs); d += ms(timing.SessionExpiryMs) / 2 {
		h.at(d)
		for _, id := range []string{"lost", "next", "standby", "continued"} {
			h.hook("claude", "SessionPulse", id, token)
		}
	}
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("claude:lost"), "offline")
	eq(t, h.status("claude:standby"), "working")
	eq(t, h.status("claude:next"), "working")
	eq(t, h.status("claude:continued"), "working")
}

func TestMonitorHeldStopContinuesTurn(t *testing.T) {
	h := start(t)
	token := map[string]any{"monitor_id": "m"}
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r", token)
	h.hook("codex", "SessionPulse", "r", token)
	h.send("s", "codex:r", "continue", false)
	eq(t, h.hook("codex", "Stop", "r", stopInactive).str("decision"), "block")
	h.hook("codex", texts0BackgroundWait(), "r")
	for d := time.Duration(0); d <= ms(timing.StaleSessionMs); d += ms(timing.SessionExpiryMs) / 2 {
		h.at(d)
		h.hook("codex", "SessionPulse", "r", token)
	}
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("codex:r"), "working")
}

func TestMonitorResumeAfterRestartAndLongOutage(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{true: "restart", false: "outage"}[restart], func(t *testing.T) {
			h := start(t, listenWait(time.Minute))
			offer := map[string]any{"monitor_id": "original"}
			resume := map[string]any{"monitor_id": "original", "resume": true}
			for _, id := range []string{"waiting", "busy", "ended", "new"} {
				h.hook("codex", "SessionStart", id, offer)
				h.hook("codex", "SessionPulse", id, offer)
			}
			h.hook("codex", "UserPromptSubmit", "busy")
			if restart {
				h.restart()
			} else {
				h.at(ms(timing.StaleSessionMs) + time.Minute)
			}
			for _, id := range []string{"waiting", "busy"} {
				out := h.hook("codex", "SessionPulse", id, resume)
				eq(t, out["retry"], any(true))
				eq(t, out["active"], any(false))
				eq(t, h.status("codex:"+id), "offline")
			}
			wait := h.openHook("codex", texts0BackgroundWait(), "waiting")
			h.untilStatus("codex:waiting", "listening")
			if !restart {
				wrong := map[string]any{"monitor_id": "wrong", "resume": true}
				eq(t, h.hook("codex", "SessionPulse", "waiting", wrong)["active"], any(false))
			}
			eq(t, h.hook("codex", "SessionPulse", "waiting", resume)["active"], any(true))
			h.hook("codex", "PostToolUse", "busy")
			eq(t, h.hook("codex", "SessionPulse", "busy", resume)["active"], any(true))
			eq(t, h.status("codex:busy"), "working")
			h.hook("codex", "SessionEnd", "ended")
			eq(t, h.hook("codex", "SessionPulse", "ended", resume)["retry"], nil)
			h.hook("codex", "SessionStart", "new", map[string]any{"monitor_id": "next"})
			eq(t, h.hook("codex", "SessionPulse", "new", resume)["active"], any(false))
			exit := map[string]any{"monitor_id": "original", "resume": true, "exited": true}
			for _, id := range []string{"waiting", "busy", "new"} {
				h.hook("codex", "SessionPulse", id, exit)
			}
			eq(t, wait.wait(t)["offline"], any(true))
			eq(t, h.status("codex:busy"), "offline")
			eq(t, h.status("codex:new"), "idle")
		})
	}
}

func TestSharedMonitorCannotKeepAnAbandonedTurnAlive(t *testing.T) {
	h := start(t)
	token := map[string]any{"monitor_id": "original"}
	h.hook("codex", "SessionStart", "r", token)
	h.hook("codex", "UserPromptSubmit", "r")
	h.hook("codex", "SessionPulse", "r", map[string]any{"monitor_id": "original", "shared": true})
	// The other conversation has gone away, but the process may still be shared.
	for d := time.Duration(0); d <= ms(timing.StaleSessionMs); d += ms(timing.SessionExpiryMs) / 2 {
		h.at(d)
		h.hook("codex", "SessionPulse", "r", token)
	}
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.hook("codex", "SessionStart", "observer")
	eq(t, h.status("codex:r"), "offline")
	token["resume"] = true
	eq(t, h.hook("codex", "SessionPulse", "r", token)["retry"], nil)
	h.hook("codex", "PostToolUse", "r")
	eq(t, h.hook("codex", "SessionPulse", "r", token)["active"], any(false))
}

func TestMonitorExitBeforeFirstReconnectPulse(t *testing.T) {
	h := start(t)
	token := map[string]any{"monitor_id": "original"}
	exit := map[string]any{"monitor_id": "original", "resume": true, "exited": true}
	for _, id := range []string{"busy", "prompt", "new", "ended", "plain"} {
		h.hook("codex", "SessionStart", id, token)
		h.hook("codex", "SessionPulse", id, token)
	}
	h.at(ms(timing.StaleSessionMs) + time.Minute)
	h.hook("codex", "PostToolUse", "busy")
	h.hook("codex", "SessionPulse", "busy", map[string]any{"monitor_id": "wrong", "resume": true, "exited": true})
	h.hook("codex", "SessionPulse", "busy", map[string]any{"monitor_id": "original", "exited": true})
	eq(t, h.status("codex:busy"), "working")
	h.hook("codex", "SessionPulse", "busy", exit)
	eq(t, h.status("codex:busy"), "offline")
	eq(t, h.session("codex:busy").StaleFrom, "")

	next := map[string]any{"monitor_id": "next"}
	h.hook("codex", "UserPromptSubmit", "prompt", next)
	h.hook("codex", "UserPromptSubmit", "plain")
	h.hook("codex", "SessionStart", "new", next)
	h.hook("codex", "SessionEnd", "ended")
	h.hook("codex", "PostToolUse", "ended")
	for _, id := range []string{"prompt", "plain", "new", "ended"} {
		h.hook("codex", "SessionPulse", id, exit)
	}
	eq(t, h.status("codex:prompt"), "working")
	eq(t, h.status("codex:plain"), "working")
	eq(t, h.status("codex:new"), "idle")
	eq(t, h.status("codex:ended"), "working")

	h.restart()
	h.hook("codex", "PostToolUse", "busy")
	h.hook("codex", "SessionPulse", "busy", exit)
	eq(t, h.status("codex:busy"), "working")
}

func TestMeetingMemberWithSilentMonitoredTurn(t *testing.T) {
	h := startMeetingDelivery(t)
	offer := map[string]any{"monitor_id": "m"}
	h.hook("codex", "UserPromptSubmit", "a", offer)
	h.meetingTool("a", "start_meeting", map[string]any{"topic": "Review", "seat": "none"})
	for d := time.Duration(0); d <= ms(timing.StaleSessionMs); d += ms(timing.SessionExpiryMs) / 2 {
		h.at(d)
		eq(t, h.hook("codex", "SessionPulse", "a", offer)["active"], any(true))
	}
	h.at(ms(timing.StaleSessionMs) + time.Second)
	h.hook("codex", "UserPromptSubmit", "b")
	eq(t, h.status("codex:a"), "working")
	result := h.meetingTool("b", "list_meetings", map[string]any{})
	meeting := result["meetings"].([]any)[0].(map[string]any)
	member := meeting["members"].([]any)[0].(map[string]any)
	eq(t, member["status"], any("working"))
}
