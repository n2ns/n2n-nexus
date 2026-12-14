package agents

import (
	"fmt"
	"strings"
	"testing"
)

func TestAssignmentNotificationSaysToReportWithReportTask(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	sent := h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": "Check the form"})
	eq(t, sent.status, 200)
	ctx := h.hook("codex", "UserPromptSubmit", "r").context()
	contains(t, ctx, texts.TaskAssignmentNote)
	contains(t, ctx, fmt.Sprintf("dispatch %s, revision 0.", sent.result["dispatchId"]))
	if strings.Contains(ctx, texts.NoReplyMark) || strings.Contains(ctx, texts.MessageInfoNote) {
		t.Fatalf("assignment announced as needing no reply:\n%s", ctx)
	}
}

func TestStopAfterAShownAssignmentDoesNotSayItNeedsNoReply(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	eq(t, h.codex("s", "assign_task", map[string]any{"to": "claude:r", "brief": "Check the form"}).status, 200)
	shown := h.hook("claude", "PostToolUse", "r", map[string]any{"tool_use_id": "t1", "tool_name": "Bash"}).context()
	contains(t, shown, texts.TaskAssignmentNote)
	// Still unread, the assignment is now one of the earlier messages the Stop counts.
	out := h.hook("claude", "Stop", "r", stopInactive)
	reason := out.str("reason")
	contains(t, reason, "1")
	if strings.Contains(reason, texts.MessageInfoNote) {
		t.Fatalf("Stop says an unread assignment needs no reply:\n%s", reason)
	}
}

func TestAssigneeReportsWithTheRevisionInTheMessage(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "SessionStart", "q")
	sent := h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": "Check the form"})
	taskID, dispatchID := sent.result["taskId"], sent.result["dispatchId"]
	accepted := h.codex("r", "report_task", map[string]any{"taskId": taskID, "dispatchId": dispatchID, "expectedRevision": 0, "status": "accepted", "report": "On it."})
	eq(t, accepted.status, 200)
	done := h.codex("r", "report_task", map[string]any{"taskId": taskID, "dispatchId": dispatchID, "expectedRevision": accepted.result["revision"], "status": "completed", "report": "Done."})
	eq(t, done.status, 200)

	// A reassignment's message carries the revision of the new dispatch.
	other := h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": "Second"})
	moved := h.codex("s", "assign_task", map[string]any{"taskId": other.result["taskId"], "to": "codex:q", "brief": "Second", "expectedDispatchId": other.result["dispatchId"]})
	eq(t, moved.status, 200)
	ctx := h.hook("codex", "UserPromptSubmit", "q").context()
	contains(t, ctx, fmt.Sprintf("dispatch %s, revision 0.", moved.result["dispatchId"]))
	eq(t, h.codex("q", "report_task", map[string]any{"taskId": other.result["taskId"], "dispatchId": moved.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "Done."}).status, 200)
}
