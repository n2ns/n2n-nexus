package agents

import (
	"reflect"
	"strings"
	"testing"
)

func TestAssignTaskWithoutTaskIDCreatesAndAssigns(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	sent := h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": "Check the form\nEvery field.", "project": "web"})
	eq(t, sent.status, 200)
	taskID, _ := sent.result["taskId"].(string)
	var metadata, project, creator, status string
	if err := h.ag.storage.db().QueryRow("SELECT metadata, project, creator_id, status FROM tasks WHERE id = ?", taskID).
		Scan(&metadata, &project, &creator, &status); err != nil {
		t.Fatal(err)
	}
	eq(t, metadata, `{"title":"Check the form"}`)
	eq(t, project, "web")
	eq(t, creator, "codex:s")
	eq(t, status, "pending")
	eq(t, h.count("SELECT count(*) FROM tasks"), 1)
	eq(t, h.count("SELECT count(*) FROM task_dispatches WHERE task_id = ? AND id = ? AND message_id = ?",
		taskID, sent.result["dispatchId"], sent.result["messageId"]), 1)
	eq(t, h.count("SELECT count(*) FROM agent_messages WHERE to_id = 'codex:r'"), 1)

	titled := h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": "Long work", "title": "Price check"})
	eq(t, titled.status, 200)
	eq(t, h.count("SELECT count(*) FROM tasks WHERE id = ? AND metadata = ?", titled.result["taskId"], `{"title":"Price check"}`), 1)
}

func TestAssignTaskWithoutTaskIDLeavesNoTaskWhenRefused(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	eq(t, h.codex("s", "assign_task", map[string]any{"to": "codex:nobody", "brief": "Work"}).status, 400)
	reassign := h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": "Work", "expectedDispatchId": "d"})
	eq(t, reassign.status, 400)
	contains(t, reassign.error, "taskId")
	eq(t, h.count("SELECT count(*) FROM tasks"), 0)
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 0)
}

func TestAssignTaskTakesABriefAsLongAsSend(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	brief := strings.Repeat("x", 32000)
	eq(t, h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": brief}).status, 200)
	eq(t, h.codex("s", "assign_task", map[string]any{"to": "codex:r", "brief": brief + "x"}).status, 400)
	var title string
	if err := h.ag.storage.db().QueryRow("SELECT json_extract(metadata, '$.title') FROM tasks").Scan(&title); err != nil {
		t.Fatal(err)
	}
	eq(t, len(title), titleMax)
}

func TestAssignmentRetryReturnsOriginalReceipt(t *testing.T) {
	h := startMeetingDelivery(t)
	id := h.meetingTool("a", "create_task", map[string]any{})["task_id"]
	args := map[string]any{"taskId": id, "to": h.session("codex:b").Name, "brief": "Review"}
	first := h.meetingTool("a", "assign_task", args)
	for _, event := range []string{"UserPromptSubmit", "SessionEnd"} {
		h.hook("codex", event, "b")
		retry := h.codex("a", "assign_task", args)
		if retry.status != 200 || !reflect.DeepEqual(retry.result, first) {
			t.Errorf("after %s: got %d %v %s, want %v", event, retry.status, retry.result, retry.error, first)
		}
	}
	eq(t, h.count("SELECT count(*) FROM task_dispatches"), 1)
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 1)
}
