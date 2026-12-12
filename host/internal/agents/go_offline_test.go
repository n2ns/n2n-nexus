package agents

import (
	"testing"
	"time"
)

func TestGoOfflineEndsTheSessionAtItsStop(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "w")
	h.hook("antigravity", "SessionStart", "r")
	h.hook("antigravity", "Stop", "r", stopInactive)
	// r's message waiter: an Antigravity wait outlives turns, so it is open while r works.
	waiting := h.openHook("antigravity", texts0BackgroundWait(), "r")
	h.until("wait registered", func() bool { return h.antigravityWaits("antigravity:r") == 1 })
	h.hook("antigravity", "UserPromptSubmit", "r")
	if out := h.antigravity("r", "go_offline", nil); out.status != 200 || out.result["offlineAtTurnEnd"] != true {
		t.Fatalf("go_offline: %+v", out)
	}
	// The tool call's own PostToolUse keeps the turn going: still online.
	h.hook("antigravity", "PostToolUse", "r")
	eq(t, h.status("antigravity:r"), "working")
	h.send("w", "antigravity:r", "are you there?", true)
	// The Stop ends the session as SessionEnd does, without holding the turn for the message.
	if out := h.hook("antigravity", "Stop", "r", stopInactive); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("antigravity:r"), "offline")
	// The waiter is told, and exits.
	if out := waiting.wait(t); out["offline"] != true || len(out) != 1 {
		t.Fatal(out)
	}
	if out := h.hook("antigravity", texts0BackgroundWait(), "r"); out["offline"] != true {
		t.Fatal(out)
	}
	// w, which asked to be told, hears that r went offline.
	contains(t, h.hook("codex", "UserPromptSubmit", "w").context(), "went offline.")
	// Any later activity brings it back, and its next Stop is an ordinary one.
	h.hook("antigravity", "UserPromptSubmit", "r")
	eq(t, h.status("antigravity:r"), "working")
	h.hook("antigravity", "Stop", "r", stopInactive)
	if s := h.status("antigravity:r"); s == "offline" {
		t.Fatal("offline again after an ordinary Stop")
	}
}

func TestGoOfflineIsForgottenOnTheNextPrompt(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "r")
	h.claude("r", "go_offline", nil)
	// The user prompts again before the turn ended: the request lapses.
	h.hook("claude", "UserPromptSubmit", "r")
	h.hook("claude", "Stop", "r")
	if s := h.status("claude:r"); s == "offline" {
		t.Fatal("went offline although the user prompted again")
	}
}

func TestBackgroundWaitAfterSessionEndSaysOffline(t *testing.T) {
	h := start(t, listenWait(time.Second))
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "SessionEnd", "r")
	if out := h.hook("codex", texts0BackgroundWait(), "r"); out["offline"] != true {
		t.Fatal(out)
	}
}

func TestSessionEndTellsAWaitingBackgroundWaitOffline(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "Stop", "r")
	waiting := h.openHook("codex", texts0BackgroundWait(), "r")
	h.untilStatus("codex:r", "listening")
	h.hook("codex", "SessionEnd", "r")
	if out := waiting.wait(t); out["offline"] != true || len(out) != 1 {
		t.Fatal(out)
	}
}
