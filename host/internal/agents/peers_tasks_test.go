package agents

import "testing"

func TestPeersListTheOpenTasksOfEachSession(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "a")
	h.hook("codex", "SessionStart", "b")
	sent := h.codex("s", "assign_task", map[string]any{"to": "codex:a", "brief": "Check prices", "title": "Prices"})
	eq(t, sent.status, 200)

	tasksOf := func(r toolReply, id string) []any {
		t.Helper()
		if self := r.result["self"].(map[string]any); self["id"] == id {
			return self["tasks"].([]any)
		}
		for _, p := range r.result["peers"].([]any) {
			if p := p.(map[string]any); p["id"] == id {
				return p["tasks"].([]any)
			}
		}
		t.Fatalf("%s not in peers", id)
		return nil
	}
	peers := h.codex("s", "peers", nil)
	eq(t, peers.status, 200)
	eq(t, peers.result["hint"].(string), texts.PeersHint)
	open := tasksOf(peers, "codex:a")
	eq(t, len(open), 1)
	eq(t, open[0].(map[string]any)["taskId"], sent.result["taskId"])
	eq(t, open[0].(map[string]any)["title"], any("Prices"))
	eq(t, len(tasksOf(peers, "codex:b")), 0)
	eq(t, len(tasksOf(peers, "codex:s")), 0)
	eq(t, len(tasksOf(h.codex("a", "peers", nil), "codex:a")), 1)

	done := h.codex("a", "report_task", map[string]any{"taskId": sent.result["taskId"], "dispatchId": sent.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "Done."})
	eq(t, done.status, 200)
	eq(t, len(tasksOf(h.codex("s", "peers", nil), "codex:a")), 0)
}
