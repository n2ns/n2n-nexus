package agents

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// scoped is an assign_task call in the project web; writes nil leaves the files out.
func scoped(to, brief string, writes []string, extra ...any) map[string]any {
	args := map[string]any{"to": to, "brief": brief, "project": "web"}
	if writes != nil {
		args["writes"] = writes
	}
	for i := 0; i < len(extra); i += 2 {
		args[extra[i].(string)] = extra[i+1]
	}
	return args
}

func startScopes(t *testing.T) *harness {
	h := start(t)
	for _, id := range []string{"s", "a", "b"} {
		h.hook("codex", "SessionStart", id)
	}
	return h
}

func TestAssignTaskHoldsBackWorkOnTheSameFiles(t *testing.T) {
	h := startScopes(t)
	first := h.codex("s", "assign_task", scoped("codex:a", "Rework login", []string{"src/login"}))
	eq(t, first.status, 200)
	firstID := first.result["taskId"].(string)

	// The request of the second and its automatic repetition: refused, nothing created, sent or woken.
	second := scoped("codex:b", "Fix the button", []string{`.\src\login\button.ts`, "docs/"}, "requestId", "q1")
	for range 2 {
		refused := h.codex("s", "assign_task", second)
		eq(t, refused.status, 400)
		for _, part := range []string{firstID, "Rework login", "src/login", h.session("codex:a").Name, "checkedTaskIds"} {
			contains(t, refused.error, part)
		}
	}
	eq(t, h.count("SELECT count(*) FROM tasks"), 1)
	eq(t, h.count("SELECT count(*) FROM agent_messages WHERE to_id = 'codex:b'"), 0)

	// Work elsewhere, work that changes nothing and work of another project go on.
	elsewhere := h.codex("s", "assign_task", scoped("codex:b", "Other", []string{"src/login.css", "src/log"}))
	eq(t, elsewhere.status, 200)
	eq(t, elsewhere.result["related"], nil)
	eq(t, h.codex("s", "assign_task", scoped("codex:b", "Review the login", []string{})).status, 200)
	eq(t, h.codex("s", "assign_task", scoped("codex:b", "Same path", []string{"src/login"}, "project", "api")).status, 200)

	// Checked: it goes out, both sides see the other work, and its repetition returns the same receipt.
	second["checkedTaskIds"] = []string{firstID}
	sent := h.codex("s", "assign_task", second)
	eq(t, sent.status, 200)
	eq(t, sent.result["relatedCount"], any(float64(1)))
	eq(t, sent.result["related"].([]any)[0].(map[string]any)["taskId"], any(firstID))
	eq(t, h.count("SELECT count(*) FROM agent_messages WHERE id = ? AND instr(text, ?) > 0", sent.result["messageId"], firstID), 1)
	again := h.codex("s", "assign_task", second)
	eq(t, again.result["messageId"], sent.result["messageId"])
	eq(t, again.result["relatedCount"], any(float64(1)))

	// Another task on those files is held back until all of them are checked.
	third := scoped("codex:b", "All of it", []string{"."}, "checkedTaskIds", []string{firstID})
	eq(t, h.codex("s", "assign_task", third).status, 400)

	// Finished and cancelled work holds nothing back.
	eq(t, h.codex("a", "report_task", map[string]any{"taskId": firstID, "dispatchId": first.result["dispatchId"],
		"expectedRevision": 0, "status": "completed", "report": "Done."}).status, 200)
	if _, err := h.ag.storage.db().Exec("UPDATE tasks SET status = 'cancelled' WHERE id <> ?", firstID); err != nil {
		t.Fatal(err)
	}
	eq(t, h.codex("s", "assign_task", scoped("codex:b", "All of it", []string{"."})).status, 200)
}

func TestTwoAssignmentsOfTheSameFileAtOnceSendOne(t *testing.T) {
	h := startScopes(t)
	replies := make([]toolReply, 8)
	var all sync.WaitGroup
	for i := range replies {
		all.Go(func() {
			replies[i] = h.codex("s", "assign_task", scoped("codex:a", fmt.Sprintf("Work %d", i), []string{"a.go"}, "requestId", fmt.Sprint(i)))
		})
	}
	all.Wait()
	sent := 0
	for _, r := range replies {
		if r.status == 200 {
			sent++
		} else {
			eq(t, r.status, 400)
		}
	}
	eq(t, sent, 1)
	eq(t, h.count("SELECT count(*) FROM tasks"), 1)
	eq(t, h.count("SELECT count(*) FROM task_dispatches"), 1)
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 1)
}

func TestAssignTaskShowsBothSidesTheWorkItMayTouch(t *testing.T) {
	h := startScopes(t)
	first := h.codex("s", "assign_task", scoped("codex:a", "Rework login", nil))
	eq(t, first.status, 200)
	firstID := first.result["taskId"].(string)
	for _, writes := range [][]string{nil, {"src/form.ts"}} {
		sent := h.codex("s", "assign_task", scoped("codex:b", "The form loses its input", writes))
		eq(t, sent.status, 200)
		related := sent.result["related"].([]any)
		last := related[len(related)-1].(map[string]any)
		eq(t, last["taskId"], any(firstID))
		eq(t, last["title"], any("Rework login"))
		eq(t, h.count("SELECT count(*) FROM agent_messages WHERE id = ? AND instr(text, ?) > 0", sent.result["messageId"], firstID), 1)
	}
	review := h.codex("s", "assign_task", scoped("codex:b", "Review", []string{}))
	eq(t, review.result["related"], nil)
	eq(t, h.count("SELECT count(*) FROM agent_messages WHERE id = ? AND instr(text, ?) > 0", review.result["messageId"], firstID), 0)

	// The list is cut, the count is not.
	for i := range relatedMax {
		eq(t, h.codex("s", "assign_task", scoped("codex:b", fmt.Sprintf("More %d", i), nil)).status, 200)
	}
	many := h.codex("s", "assign_task", scoped("codex:b", "Last", nil))
	eq(t, len(many.result["related"].([]any)), relatedMax)
	eq(t, many.result["relatedCount"], any(float64(relatedMax+3)))
}

func TestReassignmentKeepsAndChangesWhatATaskWrites(t *testing.T) {
	h := startScopes(t)
	taskID := h.codex("s", "create_task", map[string]any{"ttl": 3600000}).result["task_id"]
	eq(t, h.codex("s", "assign_task", map[string]any{"taskId": taskID, "to": "codex:a", "brief": "Work", "writes": []string{"a.go"}}).status, 400)
	first := h.codex("s", "assign_task", scoped("codex:a", "Work", []string{"a.go"}, "taskId", taskID))
	eq(t, first.status, 200)
	moved := h.codex("s", "assign_task", map[string]any{"taskId": taskID, "to": "codex:b", "brief": "Work", "expectedDispatchId": first.result["dispatchId"]})
	eq(t, moved.status, 200)
	other := scoped("codex:a", "Other", []string{"a.go"})
	eq(t, h.codex("s", "assign_task", other).status, 400)
	eq(t, h.codex("s", "assign_task", map[string]any{"taskId": taskID, "to": "codex:a", "brief": "Work", "writes": []string{"b.go"},
		"expectedDispatchId": moved.result["dispatchId"]}).status, 200)
	eq(t, h.codex("s", "assign_task", other).status, 200)

	// A task past its deadline holds nothing back.
	eq(t, h.codex("s", "assign_task", scoped("codex:a", "B", []string{"b.go"})).status, 400)
	h.at(2 * time.Hour)
	eq(t, h.codex("s", "assign_task", scoped("codex:a", "B", []string{"b.go"})).status, 200)
}

func TestAssignTaskRefusesPathsOutsideTheRepository(t *testing.T) {
	h := startScopes(t)
	for _, p := range []string{"/etc/x", `C:\x`, "../x", "src/*.go", "~/x", " "} {
		r := h.codex("s", "assign_task", scoped("codex:a", "Work", []string{p}))
		eq(t, r.status, 400)
		contains(t, r.error, "relative to the root")
	}
	eq(t, h.count("SELECT count(*) FROM tasks"), 0)
}
