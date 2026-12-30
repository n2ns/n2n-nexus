package agents

import (
	"slices"
	"testing"
)

// A direct client drops a wake that it has not confirmed when its link ends and
// counts on getting it again. That must also hold when the host itself was
// killed, which on Windows is how installing another version ends it.
func TestUnconfirmedWakeSurvivesAKilledHost(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("web", "SessionStart", "w")
	h.exec(`INSERT INTO agent_notices (session_id, text, created_at) VALUES ('web:w', 'a notice', 'x')`)
	h.meeting("m", map[string]string{"web:w": "active"})
	h.postInMeeting("m", "codex:s", "meeting news")
	h.send("s", "web:w", "ping", false)

	wait := func() hookOutput { return h.openHook("web", texts0BackgroundWait(), "w").wait(t) }
	has := func(out hookOutput, texts ...string) {
		t.Helper()
		for _, text := range texts {
			contains(t, out.str("wake"), text)
		}
	}
	first := wait()
	has(first, "ping", "a notice", "meeting news")

	h.restart() // without LinkClosed, as after a kill
	h.hook("web", "SessionStart", "w", map[string]any{"source": "resume"})
	second := wait()
	has(second, "ping", "a notice", "meeting news")
	ids := func(out hookOutput) []any { list, _ := out["messageIds"].([]any); return list }
	if len(ids(first)) != 2 || !slices.Equal(ids(first), ids(second)) {
		t.Fatalf("the client cannot tell that it is the same: %v, then %v", ids(first), ids(second))
	}

	// What was confirmed stays delivered.
	h.hook("web", testContract.Hook.WakeResultEvent, "w", wakeResult(second.str("dispatchId"), true))
	h.restart()
	h.hook("web", "SessionStart", "w", map[string]any{"source": "resume"})
	if out := wait(); out["wake"] != nil {
		t.Fatalf("it came again: %v", out)
	}

	// So does what an event of the session followed.
	h.send("s", "web:w", "pong", false)
	has(wait(), "pong")
	h.hook("web", "UserPromptSubmit", "w")
	h.restart()
	h.hook("web", "SessionStart", "w", map[string]any{"source": "resume"})
	if out := wait(); out["wake"] != nil {
		t.Fatalf("it came again: %v", out)
	}
}
