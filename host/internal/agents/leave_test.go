package agents

import (
	"testing"
	"time"
)

// A program that is taken off its computer says so. It counts as unknown until it registers again.
func TestASessionThatLeavesIsUnknownUntilItComesBack(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "one")
	at := map[string]any{"cwd": ""}
	known := func() string {
		t.Helper()
		r := h.codex("one", "peers", map[string]any{"ids": []string{"acme:worker", "acme:never"}})
		eq(t, r.status, 200)
		list, there := r.result["known"].([]any)
		if !there {
			t.Fatal("peers does not say which of the ids it knows")
		}
		if len(list) == 0 {
			return ""
		}
		eq(t, len(list), 1)
		eq(t, list[0].(map[string]any)["id"], any("acme:worker"))
		return list[0].(map[string]any)["status"].(string)
	}
	assign := func(to, requestID string) toolReply {
		t.Helper()
		return h.codex("one", "assign_task", map[string]any{"to": to, "brief": "look it up", "requestId": requestID})
	}
	leave := map[string]any{"leaves": true}

	// Never there. Saying that it leaves does not make it known either.
	eq(t, known(), "")
	eq(t, assign("acme:worker", "never").status, 410)
	h.hook(direct, "SessionEnd", "worker", leave)
	eq(t, known(), "")
	eq(t, h.count("SELECT COUNT(*) FROM agent_sessions WHERE id = 'acme:worker'"), 0)
	if _, asked := h.codex("one", "peers", nil).result["known"]; asked {
		t.Fatal("known without ids")
	}

	h.hook(direct, "SessionStart", "worker", at)
	eq(t, known(), "idle")
	first := assign("acme:worker", "first")
	eq(t, first.status, 200)

	// Only stopped: its tasks wait for it.
	h.hook(direct, "SessionEnd", "worker", nil)
	eq(t, known(), "offline")
	// Also for one who knows the program and not the session.
	theirs := h.codex("one", "peers", map[string]any{"clients": []string{"acme"}}).result["known"].([]any)
	eq(t, len(theirs), 1)
	eq(t, theirs[0].(map[string]any)["status"], any("offline"))
	eq(t, assign("acme:worker", "waits").status, 200)

	// It leaves while the Host may still count it as there, also over a restart of the Host.
	h.hook(direct, "SessionStart", "worker", at)
	h.hook(direct, "SessionEnd", "worker", leave)
	eq(t, h.status("acme:worker"), "offline")
	h.restart()
	h.hook("codex", "SessionStart", "one")
	eq(t, known(), "")
	eq(t, assign("acme:worker", "refused").status, 410)
	eq(t, h.codex("one", "send", map[string]any{"to": "acme:worker", "text": "hello"}).status, 410)
	eq(t, h.count("SELECT COUNT(*) FROM tasks WHERE request_id = 'refused'"), 0)
	// The answer to an earlier request stays the same.
	eq(t, assign("acme:worker", "first").result["taskId"], first.result["taskId"])

	h.at(time.Minute)
	h.hook(direct, "SessionStart", "worker", at)
	eq(t, known(), "idle")
	eq(t, assign("acme:worker", "again").status, 200)
}
