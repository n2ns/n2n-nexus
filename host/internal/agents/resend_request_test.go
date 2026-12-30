package agents

import (
	"sync"
	"testing"
)

func TestReplyWithARequestIDSendsOneReply(t *testing.T) {
	h := start(t)
	for _, id := range []string{"s", "other", "r"} {
		h.hook("codex", "SessionStart", id)
	}
	orig := h.codex("s", "send", map[string]any{"to": "codex:r", "text": "Question"})
	eq(t, orig.status, 200)
	origID := orig.result["messageId"].(string)

	args := map[string]any{"messageId": origID, "text": "Answer", "requestId": "rep1"}
	receipts := make([]toolReply, 10)
	var all sync.WaitGroup
	for i := range receipts {
		all.Go(func() { receipts[i] = h.codex("r", "reply", args) })
	}
	all.Wait()
	id := receipts[0].result["messageId"]
	for _, r := range receipts {
		if r.status != 200 || r.result["messageId"] != id {
			t.Fatalf("got %d %v %s, want %v", r.status, r.result, r.error, id)
		}
	}
	// 1 original + 1 reply.
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 2)

	// Read, and the host started again: still the same reply, and it wakes nobody.
	h.codex("s", "read", nil)
	h.stop()
	h.open()
	h.hook("codex", "Stop", "s", map[string]any{"stop_hook_active": true})
	again := h.codex("r", "reply", args)
	eq(t, again.status, 200)
	eq(t, again.result["messageId"], id)
	eq(t, again.result["to"].(map[string]any)["id"], any("codex:s"))
	if output := h.hook("codex", "BackgroundWait", "s"); output["wake"] != nil {
		t.Fatalf("woken again: %v", output)
	}
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 2)

	// Another requestId, same requestId from another conversation, or no requestId creates its own reply.
	eq(t, h.codex("r", "reply", map[string]any{"messageId": origID, "text": "Second", "requestId": "rep2"}).status, 200)
	orig2 := h.codex("s", "send", map[string]any{"to": "codex:other", "text": "Q2"})
	eq(t, h.codex("other", "reply", map[string]any{"messageId": orig2.result["messageId"], "text": "Other", "requestId": "rep1"}).status, 200)
	eq(t, h.codex("r", "reply", map[string]any{"messageId": origID, "text": "No ID"}).status, 200)
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 6)

	// A refused reply leaves nothing, so the same requestId can be used again.
	eq(t, h.codex("r", "reply", map[string]any{"messageId": "no-such-msg", "text": "Bad", "requestId": "rep3"}).status, 400)
	eq(t, h.codex("r", "reply", map[string]any{"messageId": origID, "text": "Good", "requestId": "rep3"}).status, 200)
}

func TestBroadcastWithARequestIDSendsOneBroadcast(t *testing.T) {
	h := start(t)
	for _, id := range []string{"s", "other", "r1", "r2"} {
		h.hook("codex", "SessionStart", id)
	}
	args := map[string]any{"text": "Notice", "requestId": "b1"}
	receipts := make([]toolReply, 10)
	var all sync.WaitGroup
	for i := range receipts {
		all.Go(func() { receipts[i] = h.codex("s", "broadcast", args) })
	}
	all.Wait()
	id := receipts[0].result["broadcastId"]
	for _, r := range receipts {
		if r.status != 200 || r.result["broadcastId"] != id {
			t.Fatalf("got %d %v %s, want %v", r.status, r.result, r.error, id)
		}
	}
	eq(t, h.count("SELECT count(*) FROM broadcasts"), 1)
	eq(t, h.count("SELECT count(*) FROM broadcast_deliveries"), 3)

	// Read, and the host started again: still the same broadcast, and it wakes nobody.
	for _, id := range []string{"other", "r1", "r2"} {
		h.codex(id, "read", nil)
	}
	h.stop()
	h.open()
	h.hook("codex", "Stop", "r1", map[string]any{"stop_hook_active": true})
	again := h.codex("s", "broadcast", args)
	eq(t, again.status, 200)
	eq(t, again.result["broadcastId"], id)
	if output := h.hook("codex", "BackgroundWait", "r1"); output["wake"] != nil {
		t.Fatalf("woken again: %v", output)
	}
	eq(t, h.count("SELECT count(*) FROM broadcasts"), 1)

	// Another requestId, same requestId from another conversation, or no requestId creates its own broadcast.
	eq(t, h.codex("s", "broadcast", map[string]any{"text": "Notice 2", "requestId": "b2"}).status, 200)
	eq(t, h.codex("other", "broadcast", args).status, 200)
	eq(t, h.codex("s", "broadcast", map[string]any{"text": "Notice 3"}).status, 200)
	eq(t, h.count("SELECT count(*) FROM broadcasts"), 4)
}

func TestReportTaskWithARequestIDReportsOnce(t *testing.T) {
	h := start(t)
	for _, id := range []string{"owner", "worker"} {
		h.hook("codex", "SessionStart", id)
	}
	assigned := h.codex("owner", "assign_task", map[string]any{"to": "codex:worker", "brief": "Do work"})
	eq(t, assigned.status, 200)
	taskID := assigned.result["taskId"].(string)
	dispatchID := assigned.result["dispatchId"].(string)

	// Multiple reports on the same dispatch each carry their own requestId.
	accArgs := map[string]any{"taskId": taskID, "dispatchId": dispatchID, "status": "accepted", "report": "Started", "expectedRevision": 0, "requestId": "rt-acc"}
	acc := h.codex("worker", "report_task", accArgs)
	eq(t, acc.status, 200)
	eq(t, acc.result["revision"], any(float64(1)))
	eq(t, acc.result["applied"], any(true))

	// 10 concurrent completed reports with the same requestId produce one report message and one revision increment.
	doneArgs := map[string]any{"taskId": taskID, "dispatchId": dispatchID, "status": "completed", "report": "All done", "expectedRevision": 1, "requestId": "rt-done"}
	receipts := make([]toolReply, 10)
	var all sync.WaitGroup
	for i := range receipts {
		all.Go(func() { receipts[i] = h.codex("worker", "report_task", doneArgs) })
	}
	all.Wait()
	for _, r := range receipts {
		if r.status != 200 || r.result["revision"] != float64(2) || r.result["status"] != "completed" || r.result["applied"] != true {
			t.Fatalf("got %d %v %s", r.status, r.result, r.error)
		}
	}
	// 1 assignment message + 1 completed report message.
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 2)

	// Owner reads report and host restarts: repeating either rt-done or the earlier rt-acc returns its original receipt and wakes nobody.
	h.codex("owner", "read", nil)
	h.stop()
	h.open()
	h.hook("codex", "Stop", "owner", map[string]any{"stop_hook_active": true})
	againDone := h.codex("worker", "report_task", doneArgs)
	eq(t, againDone.status, 200)
	eq(t, againDone.result["revision"], any(float64(2)))
	eq(t, againDone.result["status"], any("completed"))
	eq(t, againDone.result["applied"], any(true))

	againAcc := h.codex("worker", "report_task", accArgs)
	eq(t, againAcc.status, 200)
	eq(t, againAcc.result["revision"], any(float64(1)))
	eq(t, againAcc.result["status"], any("accepted"))
	eq(t, againAcc.result["applied"], any(true))

	if output := h.hook("codex", "BackgroundWait", "owner"); output["wake"] != nil {
		t.Fatalf("woken again: %v", output)
	}
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 2)

	// A refused report leaves nothing, so the same requestId can be reused on a valid report.
	assigned2 := h.codex("owner", "assign_task", map[string]any{"to": "codex:worker", "brief": "Work 2"})
	t2 := assigned2.result["taskId"].(string)
	d2 := assigned2.result["dispatchId"].(string)
	eq(t, h.codex("worker", "report_task", map[string]any{"taskId": t2, "dispatchId": d2, "status": "completed", "report": "Wrong rev", "expectedRevision": 99, "requestId": "rt-retry"}).status, 400)
	ok := h.codex("worker", "report_task", map[string]any{"taskId": t2, "dispatchId": d2, "status": "completed", "report": "Right rev", "expectedRevision": 0, "requestId": "rt-retry"})
	eq(t, ok.status, 200)
	eq(t, ok.result["revision"], any(float64(1)))
}
