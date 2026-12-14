package agents

import "testing"

func TestAssignTaskNotifiesWhenTheRecipientIsIdle(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "w")
	h.hook("claude", "SessionStart", "t")
	eq(t, h.codex("w", "assign_task", map[string]any{"to": "claude:t", "brief": "Check the form", "notifyWhenIdle": true}).status, 200)
	h.claude("t", "read", nil)
	h.hook("claude", "Stop", "t")
	contains(t, h.hook("codex", "UserPromptSubmit", "w").context(), "claude@proj#t (claude:t) finished its turn.")
	h.hook("claude", "Stop", "t") // one notice only
	if out := h.hook("codex", "UserPromptSubmit", "w"); out != nil {
		t.Fatal(out)
	}
}

// reportedLead assigns a task from lead (of client) to codex:w, which reports it
// completed, and returns the lead's PostToolUse context and its following Stop.
func reportedLead(t *testing.T, client string) (string, hookOutput) {
	h := start(t)
	h.hook(client, "SessionStart", "lead", map[string]any{"client_pid": 4242})
	h.hook("codex", "SessionStart", "w")
	h.hook(client, "UserPromptSubmit", "lead", map[string]any{"client_pid": 4242})
	args := map[string]any{"to": "codex:w", "brief": "Check the form"}
	var sent toolReply
	if client == "pi" {
		sent = h.call(map[string]any{"client": "pi", "clientPids": []int{4242}, "machine": map[string]any{"hostname": "box", "platform": "linux"}}, "assign_task", args)
	} else {
		sent = h.claude("lead", "assign_task", args)
	}
	eq(t, sent.status, 200)
	done := h.codex("w", "report_task", map[string]any{"taskId": sent.result["taskId"], "dispatchId": sent.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "Checked every field."})
	eq(t, done.status, 200)
	shown := h.hook(client, "PostToolUse", "lead", map[string]any{"tool_use_id": "t9", "tool_name": "Bash"}).context()
	return shown, h.hook(client, "Stop", "lead", stopInactive)
}

func TestPiDoesNotHoldStopForAReportShownWithAToolResult(t *testing.T) {
	shown, stop := reportedLead(t, "pi")
	contains(t, shown, "Checked every field.")
	if stop != nil {
		t.Fatalf("pi Stop held for a report it was shown: %v", stop)
	}
}

func TestPiKeepsABroadcastShownWithAToolResultUnread(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("pi", "SessionStart", "p", map[string]any{"client_pid": 4242})
	h.hook("pi", "UserPromptSubmit", "p", map[string]any{"client_pid": 4242})
	eq(t, h.codex("s", "broadcast", map[string]any{"text": "sample"}).status, 200)
	contains(t, h.hook("pi", "PostToolUse", "p", map[string]any{"tool_use_id": "t1", "tool_name": "bash"}).context(), "sample")
	eq(t, h.count("SELECT count(*) FROM broadcast_deliveries WHERE to_id = 'pi:p' AND status = 'unread'"), 1)
}

func TestClaudeStillHoldsStopForAReportShownWithAToolResult(t *testing.T) {
	shown, stop := reportedLead(t, "claude")
	contains(t, shown, "Checked every field.")
	if stop == nil {
		t.Fatal("Claude Code Stop not held for a report a tool call showed")
	}
}
