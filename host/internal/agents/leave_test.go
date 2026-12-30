package agents

import (
	"testing"
	"time"
)

// A program that is taken off its computer says so. It counts as unknown until it registers again.
func TestASessionThatLeavesIsUnknownUntilItComesBack(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "one")
	six := map[string]any{"monitor_id": "run-1", "cwd": ""}
	known := func() string {
		t.Helper()
		r := h.codex("one", "peers", map[string]any{"ids": []string{"sixer:worker", "sixer:never"}})
		eq(t, r.status, 200)
		list, there := r.result["known"].([]any)
		if !there {
			t.Fatal("peers does not say which of the ids it knows")
		}
		if len(list) == 0 {
			return ""
		}
		eq(t, len(list), 1)
		eq(t, list[0].(map[string]any)["id"], any("sixer:worker"))
		return list[0].(map[string]any)["status"].(string)
	}
	assign := func(to, requestID string) toolReply {
		t.Helper()
		return h.codex("one", "assign_task", map[string]any{"to": to, "brief": "look it up", "requestId": requestID})
	}
	leave := map[string]any{"leaves": true}

	// Never there. Saying that it leaves does not make it known either.
	eq(t, known(), "")
	eq(t, assign("sixer:worker", "never").status, 410)
	h.hook("sixer", "SessionEnd", "worker", leave)
	eq(t, known(), "")
	eq(t, h.count("SELECT COUNT(*) FROM agent_sessions WHERE id = 'sixer:worker'"), 0)
	if _, asked := h.codex("one", "peers", nil).result["known"]; asked {
		t.Fatal("known without ids")
	}

	h.hook("sixer", "SessionStart", "worker", six)
	h.hook("sixer", "SessionPulse", "worker", six)
	eq(t, known(), "listening")
	first := assign("sixer:worker", "first")
	eq(t, first.status, 200)

	// Only stopped: its tasks wait for it.
	h.hook("sixer", "SessionEnd", "worker", nil)
	eq(t, known(), "offline")
	eq(t, assign("sixer:worker", "waits").status, 200)

	// It leaves while the Host may still count it as there, also over a restart of the Host.
	h.hook("sixer", "SessionStart", "worker", six)
	h.hook("sixer", "SessionPulse", "worker", six)
	h.hook("sixer", "SessionEnd", "worker", leave)
	eq(t, h.status("sixer:worker"), "offline")
	h.restart()
	h.hook("codex", "SessionStart", "one")
	eq(t, known(), "")
	eq(t, assign("sixer:worker", "refused").status, 410)
	eq(t, h.codex("one", "send", map[string]any{"to": "sixer:worker", "text": "hello"}).status, 410)
	eq(t, h.count("SELECT COUNT(*) FROM tasks WHERE request_id = 'refused'"), 0)
	// The answer to an earlier request stays the same.
	eq(t, assign("sixer:worker", "first").result["taskId"], first.result["taskId"])

	h.at(time.Minute)
	h.hook("sixer", "SessionStart", "worker", six)
	eq(t, known(), "idle")
	eq(t, assign("sixer:worker", "again").status, 200)
}
