package agents

import (
	"slices"
	"testing"
	"time"
)

var confirmed = map[string]any{"confirm": true}

// readConfirmed is read by a direct client that confirms the answer.
func (h *harness) readConfirmed(sessionID string) map[string]any {
	h.t.Helper()
	status, payload, err := h.post(h.t.Context(), "/api/tools/call", map[string]any{"tool": "read", "args": map[string]any{},
		"caller": map[string]any{"client": direct, "sessionId": sessionID}, "confirm": true})
	if err != nil || status != 200 {
		h.t.Fatalf("read: %d %v %v", status, payload, err)
	}
	return payload["result"].(map[string]any)
}

// directSession registers codex:s and the direct session app, which works.
func directSession(t *testing.T, h *harness) {
	t.Helper()
	h.hook("codex", "SessionStart", "s")
	h.hook(direct, "SessionStart", "app")
	h.hook(direct, "UserPromptSubmit", "app")
}

// news ends the turn of app and returns what a wait finds then, nil for nothing.
func (h *harness) news() hookOutput {
	h.t.Helper()
	h.hook(direct, "Stop", "app", stopActive)
	return h.openHook(direct, "BackgroundWait", "app").wait(h.t)
}

// Each way of losing the answers of a direct client: its link ends, it starts
// anew before the host knows that, it leaves, or the host is killed.
var losses = map[string]func(h *harness){
	"link":    func(h *harness) { h.ag.LinkClosed([]string{direct + ":app"}) },
	"restart": func(h *harness) { h.hook(direct, "SessionStart", "app") },
	"leaves":  func(h *harness) { h.hook(direct, "SessionEnd", "app"); h.hook(direct, "SessionStart", "app") },
	"killed":  func(h *harness) { h.restart(); h.hook(direct, "SessionStart", "app") },
}

func TestReadThatIsNotConfirmedComesAgain(t *testing.T) {
	for name, lose := range losses {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			directSession(t, h)
			first := h.send("s", direct+":app", "kept", false)
			got := h.readConfirmed("app")
			eq(t, len(got["messages"].([]any)), 1)
			h.hook(direct, "WakeResult", "app", wakeResult(got["dispatchId"].(string), true))
			lost := h.send("s", direct+":app", "lost", false)
			eq(t, len(h.readConfirmed("app")["messages"].([]any)), 1)
			if again := h.readConfirmed("app"); len(again["messages"].([]any)) != 0 || again["dispatchId"] != nil {
				t.Fatalf("read again: %v", again)
			}
			lose(h)
			wake := h.news()
			if !slices.Equal(wake["messageIds"].([]any), []any{lost}) {
				t.Fatalf("came again: %v, want %s and not %s", wake["messageIds"], lost, first)
			}
		})
	}
}

// The output of an event brings messages, notices and meeting news.
func TestHookOutputThatIsNotConfirmedComesAgain(t *testing.T) {
	for _, event := range []string{"UserPromptSubmit", "PostToolUse", "Stop"} {
		for name, lose := range losses {
			t.Run(event+" "+name, func(t *testing.T) {
				h := start(t)
				directSession(t, h)
				h.meeting("m", map[string]string{direct + ":app": "active"})
				tell := func(text string) {
					h.exec("INSERT INTO agent_notices (session_id, text, created_at) VALUES ('"+direct+":app', ?, 'x')", "notice "+text)
					h.postInMeeting("m", "codex:s", "news "+text)
					h.send("s", direct+":app", "message "+text, false)
				}
				ids := func(out hookOutput) []any {
					t.Helper()
					if out.str("dispatchId") == "" || len(out["messageIds"].([]any)) != 2 || len(out["noticeIds"].([]any)) != 1 || len(out["messages"].([]any)) != 1 {
						t.Fatalf("%s: %v", event, out)
					}
					return append(out["messageIds"].([]any), out["noticeIds"].([]any)...)
				}
				tell("one")
				h.hook(direct, "WakeResult", "app", wakeResult(h.hook(direct, event, "app", confirmed).str("dispatchId"), true))
				tell("two")
				lost := ids(h.hook(direct, event, "app", confirmed))
				lose(h)
				if wake := h.news(); !slices.Equal(ids(wake), lost) {
					t.Fatalf("came again: %v, want %v", wake, lost)
				}
			})
		}
	}
}

// Who does not ask to confirm keeps what it had: the answer counts as delivered. A hook client cannot ask.
func TestAnswersWithoutConfirmation(t *testing.T) {
	h := start(t)
	directSession(t, h)
	h.send("s", direct+":app", "one", false)
	if out := h.hook(direct, "UserPromptSubmit", "app"); out["dispatchId"] != nil || out["messageIds"] != nil {
		t.Fatalf("an old client got %v", out)
	}
	h.ag.LinkClosed([]string{direct + ":app"})
	if wake := h.news(); wake["wake"] != nil {
		t.Fatalf("came again: %v", wake)
	}
	h.hook("claude", "SessionStart", "c")
	h.send("s", "claude:c", "two", false)
	if out := h.hook("claude", "UserPromptSubmit", "c", confirmed); out["dispatchId"] != nil || out["messageIds"] != nil {
		t.Fatalf("a hook client got %v", out)
	}
}

// A wake can cross an event of its session on the way: that event does not say
// that the wake has arrived, and taking the wake back does not end the turn.
func TestWakeOfADirectClientWaitsForItsConfirmation(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook(direct, "SessionStart", "app")
	id := h.send("s", direct+":app", "ping", false)
	wake := h.openHook(direct, "BackgroundWait", "app").wait(t)
	h.hook(direct, "UserPromptSubmit", "app")
	h.hook(direct, "WakeResult", "app", wakeResult(wake.str("dispatchId"), false))
	eq(t, h.status(direct+":app"), "working")
	if again := h.news(); !slices.Equal(again["messageIds"].([]any), []any{id}) {
		t.Fatalf("came again: %v", again)
	}
}

// What was read in the meantime is not taken back with an earlier wake.
func TestUndoneWakeKeepsLaterReading(t *testing.T) {
	h := start(t, listenWait(time.Second))
	directSession(t, h)
	h.meeting("m", map[string]string{direct + ":app": "active"})
	h.postInMeeting("m", "codex:s", "first")
	h.news()
	h.postInMeeting("m", "codex:s", "second")
	later := h.count("SELECT MAX(id) FROM meeting_messages")
	h.exec("UPDATE read_cursors SET last_read_id = ? WHERE instance_id = ? AND context_id = 'm'", later, direct+":app")
	h.ag.LinkClosed([]string{direct + ":app"})
	eq(t, h.count("SELECT last_read_id FROM read_cursors WHERE instance_id = '"+direct+":app' AND context_id = 'm'"), later)
}
