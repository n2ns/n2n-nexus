package agents

import (
	"sync"
	"testing"
)

func TestSendWithARequestIDSendsOneMessage(t *testing.T) {
	h := start(t)
	for _, id := range []string{"s", "other", "r"} {
		h.hook("codex", "SessionStart", id)
	}
	args := map[string]any{"to": "codex:r", "text": "Hello", "requestId": "q1"}
	receipts := make([]toolReply, 10)
	var all sync.WaitGroup
	for i := range receipts {
		all.Go(func() { receipts[i] = h.codex("s", "send", args) })
	}
	all.Wait()
	id := receipts[0].result["messageId"]
	for _, r := range receipts {
		if r.status != 200 || r.result["messageId"] != id {
			t.Fatalf("got %d %v %s, want %v", r.status, r.result, r.error, id)
		}
	}
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 1)

	// Read, and the host started again: still the same message, and it wakes nobody.
	h.codex("r", "read", nil)
	h.stop()
	h.open()
	h.hook("codex", "Stop", "r", map[string]any{"stop_hook_active": true})
	again := h.codex("s", "send", args)
	eq(t, again.status, 200)
	eq(t, again.result["messageId"], id)
	eq(t, again.result["to"].(map[string]any)["id"], any("codex:r"))
	if output := h.hook("codex", "BackgroundWait", "r"); output["wake"] != nil {
		t.Fatalf("woken again: %v", output)
	}
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 1)

	// Another request, the same ID from another conversation, and no ID at all are messages of their own.
	eq(t, h.codex("s", "send", map[string]any{"to": "codex:r", "text": "Hello", "requestId": "q2"}).status, 200)
	eq(t, h.codex("other", "send", args).status, 200)
	for range 2 {
		eq(t, h.codex("s", "send", map[string]any{"to": "codex:r", "text": "Hello"}).status, 200)
	}
	eq(t, h.count("SELECT count(*) FROM agent_messages"), 5)

	// A refused request leaves nothing, so it can be repeated.
	eq(t, h.codex("s", "send", map[string]any{"to": "codex:gone", "text": "Hello", "requestId": "q3"}).status, 410)
	eq(t, h.codex("s", "send", map[string]any{"to": "codex:r", "text": "Hello", "requestId": "q3"}).status, 200)
}
