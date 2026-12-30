package agents

import (
	"testing"
	"time"

	"nexus/host/internal/api"
)

// voidings are the ways an assignment ends without its assignee: each returns
// what the notice to the assignee says.
var voidings = map[string]func(h *harness, sent toolReply) api.NoticeData{
	"cancelled": func(h *harness, sent toolReply) api.NoticeData {
		eq(h.t, h.codex("a", "cancel_task", map[string]any{"taskId": sent.result["taskId"]}).status, 200)
		return api.NoticeData{Type: "taskCancelled"}
	},
	"reassigned": func(h *harness, sent toolReply) api.NoticeData {
		h.hook("codex", "SessionStart", "other")
		again := map[string]any{"taskId": sent.result["taskId"], "expectedDispatchId": sent.result["dispatchId"], "to": "codex:other", "brief": "Check the form"}
		eq(h.t, h.codex("a", "assign_task", again).status, 200)
		eq(h.t, h.codex("a", "assign_task", again).status, 200) // a retry tells nobody again
		return api.NoticeData{Type: "taskReassigned"}
	},
	"expired": func(h *harness, _ toolReply) api.NoticeData {
		h.hook("codex", "SessionEnd", "a")
		h.at(time.Minute)
		for range 2 {
			eq(h.t, h.codex("cleaner", "host_maintenance", map[string]any{"action": "cleanup"}).status, 200)
		}
		return api.NoticeData{Type: "taskExpired", Offline: true}
	},
}

// assignWithin assigns a new task with a deadline in a minute from codex:a.
func (h *harness) assignWithin(to string) toolReply {
	h.t.Helper()
	task := h.codex("a", "create_task", map[string]any{"ttl": 60000})
	eq(h.t, task.status, 200)
	sent := h.codex("a", "assign_task", map[string]any{"taskId": task.result["task_id"], "to": to, "brief": "Check the form"})
	eq(h.t, sent.status, 200)
	return sent
}

func reportByB(h *harness, sent toolReply, status string) {
	h.t.Helper()
	eq(h.t, h.codex("b", "report_task", map[string]any{"taskId": sent.result["taskId"], "dispatchId": sent.result["dispatchId"],
		"expectedRevision": 0, "status": status, "report": "Here."}).status, 200)
}

// An assignee that knows of its assignment hears when it ends without it. One
// that never saw it hears nothing: it is taken out of its inbox.
func TestAssigneeHearsThatItsAssignmentEnded(t *testing.T) {
	for way, void := range voidings {
		for name, tc := range map[string]struct {
			before func(h *harness, sent toolReply)
			told   bool
		}{
			"accepted": {func(h *harness, sent toolReply) {
				h.hook("codex", "UserPromptSubmit", "b")
				reportByB(h, sent, "accepted")
			}, true},
			"shown, not accepted yet": {func(h *harness, _ toolReply) {
				contains(h.t, h.hook("codex", "UserPromptSubmit", "b").context(), "Check the form")
			}, true},
			"never shown": {func(*harness, toolReply) {}, false},
		} {
			t.Run(way+", "+name, func(t *testing.T) {
				h := startMeetingDelivery(t)
				sent := h.assignWithin("codex:b")
				tc.before(h, sent)
				void(h, sent)
				shown := h.hook("codex", "UserPromptSubmit", "b").context()
				if !tc.told {
					notContains(t, shown, sent.result["taskId"].(string))
					return
				}
				contains(t, shown, "dispatch "+sent.result["dispatchId"].(string))
				contains(t, shown, "Stop working on it")
				eq(t, h.count("SELECT count(*) FROM agent_notices WHERE session_id = 'codex:b'"), 1)
			})
		}
	}
}

func TestEndOfAnAssignmentWakesItsAssignee(t *testing.T) {
	for way, void := range voidings {
		t.Run(way, func(t *testing.T) {
			h := startMeetingDelivery(t)
			h.hook("claude", "SessionStart", "w")
			sent := h.assignWithin("claude:w")
			contains(t, h.hook("claude", "UserPromptSubmit", "w").context(), "Check the form")
			report(h, sent, 0, "accepted", "On it.")
			h.hook("claude", "Stop", "w", stopInactive)
			waiting := h.openHook("claude", texts0BackgroundWait(), "w")
			h.untilStatus("claude:w", "listening")
			void(h, sent)
			select {
			case r := <-waiting.done:
				out, _ := r.payload["output"].(map[string]any)
				contains(t, hookOutput(out).str("wake"), "dispatch "+sent.result["dispatchId"].(string))
			case <-time.After(2 * time.Second):
				t.Fatal("the assignee was not woken")
			}
		})
	}
}

func TestDirectClientGetsTheEndOfAnAssignmentAsData(t *testing.T) {
	for way, void := range voidings {
		t.Run(way, func(t *testing.T) {
			h := startMeetingDelivery(t)
			h.hook(direct, "SessionStart", "app")
			sent := h.assignWithin(direct + ":app")
			eq(t, len(h.wokenItems("app").Messages), 1)
			want := void(h, sent)
			want.TaskID, want.DispatchID = sent.result["taskId"].(string), sent.result["dispatchId"].(string)
			want.Session, want.Name = "codex:a", h.session("codex:a").Name
			items := h.wokenItems("app")
			eq(t, len(items.Notices), 1)
			if got := items.Notices[0].NoticeData; got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

// Nothing ended for an assignee that gave its final report, and one that gets
// its own task again has it from the new assignment.
func TestReassignmentTellsOnlyWhoLosesTheTask(t *testing.T) {
	h := startMeetingDelivery(t)
	h.hook("codex", "SessionStart", "other")
	reassign := func(sent toolReply, to string) {
		t.Helper()
		eq(t, h.codex("a", "assign_task", map[string]any{"taskId": sent.result["taskId"], "expectedDispatchId": sent.result["dispatchId"], "to": to, "brief": "Again"}).status, 200)
	}
	failed, again := h.assignWithin("codex:b"), h.assignWithin("codex:b")
	h.hook("codex", "UserPromptSubmit", "b")
	reportByB(h, failed, "failed")
	reassign(failed, "codex:other")
	reassign(again, "codex:b")
	eq(t, h.count("SELECT count(*) FROM agent_notices WHERE session_id = 'codex:b'"), 0)
}

// A conversation that takes part in an active meeting stays, with what it has
// read of the meeting, however long it is away.
func TestCleanupKeepsMembersOfActiveMeetings(t *testing.T) {
	h := startMeetingDelivery(t)
	id := h.meetingTool("a", "start_meeting", map[string]any{"topic": "Long one", "seat": "none"})["meetingId"].(string)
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
	token := h.meetingTool("a", "end_meeting", map[string]any{"meetingId": id})["confirmationId"]
	h.meetingTool("a", "end_meeting", map[string]any{"meetingId": id, "confirmationId": token})
	h.at(17 * 24 * time.Hour)
	if r, err = h.ag.Cleanup(t.Context(), false); err != nil || len(r.Sessions) != 2 {
		t.Fatalf("cleaned %v, %v, want both members", r.Sessions, err)
	}
}

func TestUserCancelsWorkFromAnotherDevice(t *testing.T) {
	h := startMeetingDelivery(t)
	h.hook(direct, "SessionStart", "desktop")
	h.hook(direct, "SessionStart", "phone")
	sent := h.direct("desktop", "assign_task", map[string]any{"to": "codex:b", "brief": "Check the form"})
	eq(t, sent.status, 200)
	contains(t, h.hook("codex", "UserPromptSubmit", "b").context(), "Check the form")
	reportByB(h, sent, "accepted")
	args := map[string]any{"taskId": sent.result["taskId"]}
	eq(t, h.codex("a", "cancel_task", args).status, 400)
	eq(t, h.direct("phone", "cancel_task", args).status, 200)
	contains(t, h.hook("codex", "UserPromptSubmit", "b").context(), "Stop working on it")
	eq(t, h.direct("desktop", "get_task", args).result["status"], any("cancelled"))
}
