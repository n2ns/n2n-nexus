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
