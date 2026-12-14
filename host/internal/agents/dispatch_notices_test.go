package agents

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// assigned starts the Claude Code lead claude:lead and the Claude Code worker
// claude:w, and assigns w a task from the lead; it returns the receipt.
func assigned(t *testing.T, h *harness) toolReply {
	t.Helper()
	h.hook("claude", "SessionStart", "lead")
	h.hook("claude", "SessionStart", "w")
	h.hook("claude", "UserPromptSubmit", "lead")
	sent := h.claude("lead", "assign_task", map[string]any{"to": "claude:w", "brief": "Check the form"})
	eq(t, sent.status, 200)
	return sent
}

func report(h *harness, sent toolReply, revision any, status, text string) toolReply {
	h.t.Helper()
	r := h.claude("w", "report_task", map[string]any{"taskId": sent.result["taskId"], "dispatchId": sent.result["dispatchId"],
		"expectedRevision": revision, "status": status, "report": text})
	eq(h.t, r.status, 200)
	return r
}

func TestAcceptedReportOnlyUpdatesTheTask(t *testing.T) {
	h := start(t)
	sent := assigned(t, h)
	accepted := report(h, sent, 0, "accepted", "On it.")
	eq(t, h.count("SELECT count(*) FROM agent_messages WHERE to_id = 'claude:lead'"), 0)
	if out := h.hook("claude", "Stop", "lead", stopInactive); out != nil {
		t.Fatalf("Stop held for an accepted report: %v", out)
	}
	eq(t, h.count("SELECT count(*) FROM task_dispatches WHERE id = ? AND status = 'accepted'", sent.result["dispatchId"]), 1)

	h.hook("claude", "UserPromptSubmit", "lead")
	report(h, sent, accepted.result["revision"], "completed", "Checked every field.")
	contains(t, h.hook("claude", "Stop", "lead", stopInactive).str("reason"), "Checked every field.")
}

func TestBlockedReportStillReachesTheOwner(t *testing.T) {
	h := start(t)
	sent := assigned(t, h)
	report(h, sent, 0, "blocked", "The port is taken.")
	contains(t, h.hook("claude", "Stop", "lead", stopInactive).str("reason"), "The port is taken.")
}

func TestAssigneeNoticeWaitsForTheOwnersNextEvent(t *testing.T) {
	h := start(t)
	assigned(t, h)
	notice := map[string]any{"to": "claude:lead", "text": "Ports 4060 and 4061 are free.", "expectsReply": false}
	eq(t, h.claude("w", "send", notice).status, 200)
	if out := h.hook("claude", "Stop", "lead", stopInactive); out != nil {
		t.Fatalf("Stop held for an assignee's notice: %v", out)
	}
	// Not lost: the owner's next prompt shows it.
	contains(t, h.hook("claude", "UserPromptSubmit", "lead").context(), "Ports 4060 and 4061 are free.")
}

func TestOtherMessagesToTheOwnerStillHoldItsStop(t *testing.T) {
	cases := map[string]func(h *harness, sent toolReply){
		"a question from the assignee": func(h *harness, _ toolReply) {
			eq(h.t, h.claude("w", "send", map[string]any{"to": "claude:lead", "text": "Which port?", "expectsReply": true}).status, 200)
		},
		"a reply from the assignee": func(h *harness, _ toolReply) {
			q := h.claude("lead", "send", map[string]any{"to": "claude:w", "text": "Is 4060 free?", "expectsReply": true})
			eq(h.t, q.status, 200)
			eq(h.t, h.claude("w", "reply", map[string]any{"messageId": q.result["messageId"], "text": "Yes.", "expectsReply": false}).status, 200)
		},
		"a notice from a session without its task": func(h *harness, _ toolReply) {
			h.hook("claude", "SessionStart", "x")
			eq(h.t, h.claude("x", "send", map[string]any{"to": "claude:lead", "text": "FYI", "expectsReply": false}).status, 200)
		},
		"a notice after the task is done": func(h *harness, sent toolReply) {
			report(h, sent, 0, "completed", "Done.")
			h.hook("claude", "Stop", "lead", stopInactive) // the report
			h.hook("claude", "UserPromptSubmit", "lead")
			eq(h.t, h.claude("w", "send", map[string]any{"to": "claude:lead", "text": "FYI", "expectsReply": false}).status, 200)
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			sent := assigned(t, h)
			prepare(h, sent)
			if out := h.hook("claude", "Stop", "lead", stopInactive); out == nil {
				t.Fatal("Stop not held")
			}
		})
	}
}

func TestOwnersNoticeStillHoldsTheAssigneesStop(t *testing.T) {
	h := start(t)
	assigned(t, h)
	h.hook("claude", "UserPromptSubmit", "w")
	eq(t, h.claude("lead", "send", map[string]any{"to": "claude:w", "text": "Also check the footer.", "expectsReply": false}).status, 200)
	contains(t, h.hook("claude", "Stop", "w", stopInactive).str("reason"), "Also check the footer.")
}

func TestAssigneeNoticeExpiresWithoutTellingItsSender(t *testing.T) {
	h := start(t)
	assigned(t, h)
	eq(t, h.claude("w", "send", map[string]any{"to": "claude:lead", "text": "FYI", "expectsReply": false}).status, 200)
	h.at(time.Duration(timing.MessageTtlMs)*time.Millisecond + time.Minute)
	h.hook("claude", "UserPromptSubmit", "w")
	eq(t, h.count("SELECT count(*) FROM agent_messages WHERE to_id = 'claude:lead' AND status = 'expired'"), 1)
	eq(t, h.count("SELECT count(*) FROM agent_notices WHERE session_id = 'claude:w'"), 0)
}

func TestAssignTaskReceiptSaysWhenTheRecipientIsNotListening(t *testing.T) {
	h := start(t)
	sent := assigned(t, h)
	to := sent.result["to"].(map[string]any)
	eq(t, to["id"], any("claude:w"))
	eq(t, to["status"], any("idle"))
	contains(t, sent.result["note"].(string), "not listening")

	h.hook("codex", "SessionStart", "busy")
	h.hook("codex", "UserPromptSubmit", "busy")
	working := h.claude("lead", "assign_task", map[string]any{"to": "codex:busy", "brief": "Second"})
	eq(t, working.result["to"].(map[string]any)["status"], any("working"))
	if _, ok := working.result["note"]; ok {
		t.Fatalf("note for a working recipient: %v", working.result)
	}
}

func TestOwnerIsToldOnceWhenAnAssignmentIsNotAccepted(t *testing.T) {
	h := start(t)
	sent := assigned(t, h)
	accept := time.Duration(timing.AssignmentAcceptMs) * time.Millisecond
	h.at(accept - time.Second)
	notContains(t, h.hook("claude", "PostToolUse", "lead", map[string]any{"tool_use_id": "t1", "tool_name": "Bash"}).context(), "has not accepted")
	h.at(accept)
	_, err := h.ag.RemindAssignments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx := h.hook("claude", "PostToolUse", "lead", map[string]any{"tool_use_id": "t2", "tool_name": "Bash"}).context()
	contains(t, ctx, fmt.Sprintf("has not accepted task %s (dispatch %s) 2 minutes after you assigned it; it is idle.", sent.result["taskId"], sent.result["dispatchId"]))
	h.at(2 * accept)
	h.hook("claude", "UserPromptSubmit", "w")
	eq(t, h.count("SELECT count(*) FROM agent_notices WHERE session_id = 'claude:lead'"), 1)
}

func TestNotAcceptedNoticeWakesAnIdleOwner(t *testing.T) {
	h := start(t)
	assigned(t, h)
	h.hook("claude", "Stop", "lead", stopInactive)
	w := h.openHook("claude", testContract.Hook.BackgroundWaitEvent, "lead")
	h.untilStatus("claude:lead", "listening")
	h.at(time.Duration(timing.AssignmentAcceptMs) * time.Millisecond)
	if _, err := h.ag.RemindAssignments(context.Background()); err != nil {
		t.Fatal(err)
	}
	contains(t, w.wait(t).str("wake"), "has not accepted task")
}

func TestAcceptedOrReassignedTasksAreNotReported(t *testing.T) {
	h := start(t)
	sent := assigned(t, h)
	report(h, sent, 0, "accepted", "On it.")
	h.hook("claude", "SessionStart", "q")
	moved := h.claude("lead", "assign_task", map[string]any{"taskId": sent.result["taskId"], "to": "claude:q", "brief": "Check the form",
		"expectedDispatchId": sent.result["dispatchId"]})
	eq(t, moved.status, 200)
	h.at(time.Duration(timing.AssignmentAcceptMs)*time.Millisecond - time.Second)
	if _, err := h.ag.RemindAssignments(context.Background()); err != nil {
		t.Fatal(err)
	}
	eq(t, h.count("SELECT count(*) FROM agent_notices WHERE session_id = 'claude:lead'"), 0)
}
