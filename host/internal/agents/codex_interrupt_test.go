package agents

import (
	"testing"
	"time"
)

func turn(id string) map[string]any { return map[string]any{"prompt_id": id} }

// Codex sends Interrupt and no Stop when the user presses Esc.
func TestCodexInterruptEndsTheTurnAndLeavesTheWait(t *testing.T) {
	for _, waitFirst := range []bool{true, false} {
		h := start(t, listenWait(time.Minute))
		h.hook("codex", "SessionStart", "s")
		h.hook("codex", "SessionStart", "r")
		h.hook("codex", "UserPromptSubmit", "r", turn("one"))
		h.send("s", "codex:r", "before the interrupt", false)
		// Both hooks of the event run at once, so either can reach the host first.
		var wait *held
		if waitFirst {
			wait = h.openHook("codex", texts0BackgroundWait(), "r")
			h.until("the wait is held", func() bool { h.ag.mu.Lock(); defer h.ag.mu.Unlock(); return len(h.ag.waiters["codex:r"]) == 1 })
		}
		h.hook("codex", "Interrupt", "r", turn("one"))
		if !waitFirst {
			eq(t, h.status("codex:r"), "idle")
			wait = h.openHook("codex", texts0BackgroundWait(), "r")
		}
		h.untilStatus("codex:r", "listening")
		// What the user stopped is not started again; what comes now wakes the conversation.
		h.send("s", "codex:r", "after the interrupt", false)
		text := h.wokenText("r", wait.wait(t))
		contains(t, text, "after the interrupt")
		notContains(t, text, "before the interrupt")
		h.hook("codex", "Stop", "r", stopInactive)
		contains(t, h.hook("codex", "UserPromptSubmit", "r", turn("three")).context(), "before the interrupt")
	}
}

func TestCodexInterruptWithAStop(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	stop := map[string]any{"prompt_id": "one", "stop_hook_active": false}

	// The Stop after the Interrupt holds nothing, not even what arrived between the two.
	h.hook("codex", "UserPromptSubmit", "r", turn("one"))
	h.hook("codex", "Interrupt", "r", turn("one"))
	h.send("s", "codex:r", "between", false)
	if out := h.hook("codex", "Stop", "r", stop); out != nil {
		t.Fatalf("the Stop of an interrupted turn printed %v", out)
	}
	eq(t, h.status("codex:r"), "idle")
	wait := h.openHook("codex", texts0BackgroundWait(), "r")
	contains(t, h.wokenText("r", wait.wait(t)), "between")

	// The Stop came first and the wait after it has started a turn: the late Interrupt is not about that one.
	h.hook("codex", "UserPromptSubmit", "r", turn("one"))
	h.hook("codex", "Stop", "r", stop)
	wait = h.openHook("codex", texts0BackgroundWait(), "r")
	h.untilStatus("codex:r", "listening")
	h.send("s", "codex:r", "next", false)
	wake := wait.wait(t)
	h.hook("codex", "Interrupt", "r", turn("one"))
	eq(t, h.status("codex:r"), "working")
	contains(t, h.wokenText("r", wake), "next")

	// A Stop that held the turn is no end of it.
	h.hook("codex", "UserPromptSubmit", "r", turn("one"))
	h.send("s", "codex:r", "held", false)
	eq(t, h.hook("codex", "Stop", "r", stop).str("decision"), "block")
	h.hook("codex", "Interrupt", "r", turn("one"))
	eq(t, h.status("codex:r"), "idle")

	// Late, after the next prompt.
	h.hook("codex", "UserPromptSubmit", "r", turn("two"))
	h.hook("codex", "Interrupt", "r", turn("one"))
	eq(t, h.status("codex:r"), "working")
}

// `codex queue` succeeds also when Codex holds its queue back, as it does after Esc until the user's next turn.
func TestInterruptedCodexCountsAsWorkingOnceTheQueuedTurnBegins(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "UserPromptSubmit", "r", turn("one"))
	h.hook("codex", "Interrupt", "r", turn("one"))
	wait := h.openHook("codex", texts0BackgroundWait(), "r")
	h.untilStatus("codex:r", "listening")
	h.send("s", "codex:r", "after the interrupt", false)
	out := wait.wait(t)
	h.hook("codex", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), true))
	eq(t, h.status("codex:r"), "idle")
	contains(t, h.hook("codex", "UserPromptSubmit", "r", turn("two")).context(), "after the interrupt")
	eq(t, h.status("codex:r"), "working")
}

// The host restarts while a stopped conversation waits: what the user stopped is still held, and a wake
// that Codex holds back still does not count as a turn.
func TestInterruptOutlivesTheHost(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.meeting("m", map[string]string{"codex:r": "active"})
	h.hook("codex", "UserPromptSubmit", "r", turn("one"))
	h.send("s", "codex:r", "before the interrupt", false)
	h.postInMeeting("m", "codex:s", "old meeting news")
	h.hook("codex", "Interrupt", "r", turn("one"))
	h.restart()

	h.hook("codex", "SessionStart", "s")
	wait := h.openHook("codex", texts0BackgroundWait(), "r")
	h.untilStatus("codex:r", "listening")
	h.postInMeeting("m", "codex:s", "new meeting news")
	h.send("s", "codex:r", "after the interrupt", false)
	out := wait.wait(t)
	h.hook("codex", testContract.Hook.WakeResultEvent, "r", wakeResult(out.str("dispatchId"), true))
	eq(t, h.status("codex:r"), "idle")
	h.restart()
	text := h.hook("codex", "UserPromptSubmit", "r", turn("two")).context()
	contains(t, text, "before the interrupt")
	contains(t, text, "old meeting news")

	// The prompt has ended the interruption, also for the next host.
	h.hook("codex", "Stop", "r", stopActive)
	h.restart()
	h.hook("codex", "SessionStart", "s")
	wait = h.openHook("codex", texts0BackgroundWait(), "r")
	h.untilStatus("codex:r", "listening")
	h.send("s", "codex:r", "later", false)
	h.hook("codex", testContract.Hook.WakeResultEvent, "r", wakeResult(wait.wait(t).str("dispatchId"), true))
	eq(t, h.status("codex:r"), "working")
}
