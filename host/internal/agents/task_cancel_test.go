package agents

import (
	"testing"
	"time"

	"nexus/host/internal/api"
)

// An assignee that knows of its task hears that it was cancelled, and is woken
// with it when it waits. One that never saw the assignment hears nothing: the
// assignment is taken out of its inbox.
func TestAssigneeHearsOfACancelledTask(t *testing.T) {
	for name, tc := range map[string]struct {
		before func(h *harness, taskID, dispatchID any)
		told   bool
	}{
		"accepted": {func(h *harness, taskID, dispatchID any) {
			h.hook("codex", "UserPromptSubmit", "b")
			eq(h.t, h.codex("b", "report_task", map[string]any{"taskId": taskID, "dispatchId": dispatchID, "expectedRevision": 0, "status": "accepted", "report": "On it."}).status, 200)
		}, true},
		"shown, not accepted yet": {func(h *harness, _, _ any) {
			contains(h.t, h.hook("codex", "UserPromptSubmit", "b").context(), "Check the form")
		}, true},
		"never shown": {func(*harness, any, any) {}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := startMeetingDelivery(t)
			sent := h.codex("a", "assign_task", map[string]any{"to": "codex:b", "brief": "Check the form"})
			eq(t, sent.status, 200)
			taskID := sent.result["taskId"].(string)
			tc.before(h, taskID, sent.result["dispatchId"])
			cancelled := h.codex("a", "cancel_task", map[string]any{"taskId": taskID})
			eq(t, cancelled.status, 200)
			shown := h.hook("codex", "UserPromptSubmit", "b").context()
			if !tc.told {
				notContains(t, shown, taskID)
				return
			}
			contains(t, shown, "cancelled task "+taskID)
		})
	}
}

func TestCancelledTaskWakesItsAssignee(t *testing.T) {
	h := startMeetingDelivery(t)
	h.hook("claude", "SessionStart", "w")
	sent := h.codex("a", "assign_task", map[string]any{"to": "claude:w", "brief": "Check the form"})
	contains(t, h.hook("claude", "UserPromptSubmit", "w").context(), "Check the form")
	report(h, sent, 0, "accepted", "On it.")
	h.hook("claude", "Stop", "w", stopInactive)
	waiting := h.openHook("claude", texts0BackgroundWait(), "w")
	h.untilStatus("claude:w", "listening")
	eq(t, h.codex("a", "cancel_task", map[string]any{"taskId": sent.result["taskId"]}).status, 200)
	select {
	case r := <-waiting.done:
		out, _ := r.payload["output"].(map[string]any)
		contains(t, hookOutput(out).str("wake"), "cancelled task "+sent.result["taskId"].(string))
	case <-time.After(2 * time.Second):
		t.Fatal("the cancellation did not wake the assignee")
	}
}

func TestDirectClientGetsACancelledTaskAsData(t *testing.T) {
	h := startMeetingDelivery(t)
	h.hook(direct, "SessionStart", "app")
	sent := h.codex("a", "assign_task", map[string]any{"to": direct + ":app", "brief": "Check the form"})
	eq(t, len(h.wokenItems("app").Messages), 1)
	taskID, dispatchID := sent.result["taskId"].(string), sent.result["dispatchId"].(string)
	eq(t, h.codex("a", "cancel_task", map[string]any{"taskId": taskID}).status, 200)
	items := h.wokenItems("app")
	eq(t, len(items.Notices), 1)
	want := api.NoticeData{Type: api.NoticeTaskCancelled, TaskID: taskID, DispatchID: dispatchID, Session: "codex:a", Name: h.session("codex:a").Name}
	if got := items.Notices[0].NoticeData; got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// A conversation that takes part in an active meeting stays, with what it has
// read of the meeting, however long it is away.
func TestCleanupKeepsMembersOfActiveMeetings(t *testing.T) {
	h := startMeetingDelivery(t)
	id := h.meetingTool("a", "start_meeting", map[string]any{"topic": "Long one"})["meetingId"].(string)
	h.meetingTool("b", "join_meeting", map[string]any{"meetingId": id, "mode": "async"})
	h.meetingTool("b", "read_messages", map[string]any{"meetingId": id})
	h.hook("codex", "SessionStart", "outsider")
	h.at(8 * 24 * time.Hour)
	r, err := h.ag.Cleanup(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Sessions) != 1 || r.Sessions[0].ID != "codex:outsider" {
		t.Fatalf("cleaned %v, want only the outsider", r.Sessions)
	}
	eq(t, h.count("SELECT count(*) FROM read_cursors WHERE instance_id = 'codex:b' AND context_id = ?", id), 1)

	// Leaving, or the end of the meeting, releases it.
	h.meetingTool("b", "leave_meeting", map[string]any{"meetingId": id})
	h.meetingTool("a", "end_meeting", map[string]any{"meetingId": id})
	h.at(17 * 24 * time.Hour)
	if r, err = h.ag.Cleanup(t.Context(), false); err != nil || len(r.Sessions) != 2 {
		t.Fatalf("cleaned %v, %v, want both members", r.Sessions, err)
	}
}
