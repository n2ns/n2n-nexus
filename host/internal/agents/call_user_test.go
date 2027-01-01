package agents

import (
	"testing"
	"time"
)

func prompt(h *harness, client, id, text string) {
	h.t.Helper()
	h.hook(client, "UserPromptSubmit", id, map[string]any{"user_prompt": text})
}

// woken: a background command has ended or a wake-up is due; the client sends no text of the user.
func woken(h *harness, id string) {
	h.t.Helper()
	h.hook("claude", "UserPromptSubmit", id, map[string]any{"background_prompt": true})
}

func callUser(t *testing.T, h *harness, client, id string, args map[string]any, status string) {
	t.Helper()
	tool := h.claude
	if client == "codex" {
		tool = h.codex
	}
	r := tool(id, "call_user", args)
	eq(t, r.status, 200)
	eq(t, r.result["status"], any(status))
}

var whenDone = map[string]any{"whenDone": true}

func finished(text string, running ...any) map[string]any {
	in := said(text)
	in["running"] = append([]any{}, running...)
	return in
}

// The phone never offers anything here: its model is not reachable.
func TestCallWhenDoneWithoutPhoneModel(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Fix it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 0)
	h.hook("claude", "Stop", "a", finished("All fixed"))
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "All fixed")
	p.action("answered", "callId", c.ID)
	eq(t, len(p.action("ended", "callId", c.ID).Items), 0)
	// Once: neither the phone's late judgement nor the next turn rings again.
	eq(t, len(p.action("offer", "reason", "completed", "turnId", lastCallTurn(t, h, "claude:a")).Items), 0)
	prompt(h, "claude", "a", "Thanks")
	h.hook("claude", "Stop", "a", finished("You're welcome"))
	eq(t, len(p.action("presence", "busy", false).Items), 0)
}

func TestCallWhenDoneWaitsForBackground(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t0", "command": "npm run dev"})
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t0", "background": true})
	h.at(31 * time.Minute)
	prompt(h, "claude", "a", "Build it and call me")
	// Started before the session registers the request.
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "command": "make all"})
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "background": true})
	h.at(32 * time.Minute)
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Compiling", "npm run dev", "make all"))
	p, v := dialPhone(t, h, "p", false)
	eq(t, v.Items[0].State, "waiting")
	p.action("offer", "reason", "banner", "turnId", lastCallTurn(t, h, "claude:a"))
	h.at(50 * time.Minute)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	// The compile ends and wakes the session; only the server the user already had goes on.
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Built", "npm run dev"))
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "Built")
	eq(t, c.Reason, "completed")
}

func TestCallWhenDoneNamesWhatStillRuns(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Build it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Compiling", "make all"))
	p, _ := dialPhone(t, h, "p", false)
	// A look in between does not start the 30 minutes again.
	h.at(20 * time.Minute)
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Still compiling", "make all"))
	h.at(31 * time.Minute)
	c := p.action("claim", "busy", false).Call
	eq(t, c.Reason, "blocked")
	contains(t, c.Text, "still running")
	contains(t, c.Text, "Still compiling")
	p.action("missed", "callId", c.ID)
	p.action("seen", "itemIds", c.ItemIDs)
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Still compiling", "make all"))
	h.at(70 * time.Minute)
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Built"))
	eq(t, p.action("claim", "busy", false).Call.Text, "Built")
}

func TestCallWhenDoneAfterAssignedWork(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Have it checked and call me")
	callUser(t, h, "codex", "owner", whenDone, "registered")
	report := dispatchForCall(t, h, "owner", "worker")
	h.hook("codex", "Stop", "owner", said("Handed out"))
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 0)
	report("completed")
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Checked and merged"))
	eq(t, p.action("claim", "busy", false).Call.Text, "Checked and merged")
}

func TestCallQuestionRingsOnce(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Move the data")
	p, _ := dialPhone(t, h, "p", false)
	ask := map[string]any{"question": "Delete the old table?"}
	callUser(t, h, "claude", "a", ask, "calling")
	callUser(t, h, "claude", "a", map[string]any{"question": "Delete the old table now?"}, "calling")
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "Delete the old table now?")
	eq(t, c.Reason, "blocked")
	p.action("missed", "callId", c.ID)
	callUser(t, h, "claude", "a", ask, "already_called")
	h.hook("claude", "Stop", "a", finished("Delete the old table?"))
	p.action("offer", "reason", "blocked", "turnId", lastCallTurn(t, h, "claude:a"))
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	// Answered: the next matter rings again.
	prompt(h, "claude", "a", "Yes")
	callUser(t, h, "claude", "a", map[string]any{"question": "And the backups?"}, "calling")
	eq(t, p.action("claim", "busy", false).Call.Text, "And the backups?")
}

func TestCallUserRefusals(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Check")
	eq(t, h.codex("owner", "call_user", map[string]any{}).status, 400)
	dispatchForCall(t, h, "owner", "worker")
	h.wokenText("worker", h.openHook("codex", texts0BackgroundWait(), "worker").wait(t))
	r := h.codex("worker", "call_user", map[string]any{"question": "Which?"})
	eq(t, r.status, 400)
}
