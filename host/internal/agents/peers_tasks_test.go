package agents

import (
	"testing"
	"time"
)

// openTaskIDs returns the taskIds peers lists for session id, as session caller sees them.
func openTaskIDs(t *testing.T, h *harness, caller, id string) []string {
	t.Helper()
	r := h.codex(caller, "peers", nil)
	if r.status != 200 {
		t.Fatalf("peers: %d %s", r.status, r.error)
	}
	profiles := append([]any{r.result["self"]}, r.result["peers"].([]any)...)
	for _, p := range profiles {
		if p := p.(map[string]any); p["id"] == id {
			var ids []string
			for _, task := range p["tasks"].([]any) {
				ids = append(ids, task.(map[string]any)["taskId"].(string))
			}
			return ids
		}
	}
	t.Fatalf("%s not in peers", id)
	return nil
}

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

func TestPeersListOnlyTheCurrentOpenDispatch(t *testing.T) {
	h := start(t)
	for _, s := range []string{"s", "a", "b"} {
		h.hook("codex", "SessionStart", s)
	}
	sent := h.codex("s", "assign_task", map[string]any{"to": "codex:a", "brief": "Moved work"})
	taskID := sent.result["taskId"].(string)
	eq(t, h.codex("s", "assign_task", map[string]any{"taskId": taskID, "to": "codex:b", "brief": "Moved work", "expectedDispatchId": sent.result["dispatchId"]}).status, 200)
	eq(t, len(openTaskIDs(t, h, "s", "codex:a")), 0)
	eq(t, openTaskIDs(t, h, "s", "codex:b")[0], taskID)

	// A cancelled task is not open.
	if _, err := h.ag.storage.db().Exec("UPDATE tasks SET status = 'cancelled' WHERE id = ?", taskID); err != nil {
		t.Fatal(err)
	}
	eq(t, len(openTaskIDs(t, h, "s", "codex:b")), 0)

	// Nor is one past its deadline.
	late := h.codex("s", "assign_task", map[string]any{"to": "codex:a", "brief": "Short-lived"})
	if _, err := h.ag.storage.db().Exec("UPDATE tasks SET ttl = 1000 WHERE id = ?", late.result["taskId"]); err != nil {
		t.Fatal(err)
	}
	eq(t, len(openTaskIDs(t, h, "s", "codex:a")), 1)
	h.at(time.Second)
	eq(t, len(openTaskIDs(t, h, "s", "codex:a")), 0)
}

func TestPeersToleratesTaskMetadataThatIsNotJSON(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "a")
	for _, metadata := range []string{"", "not json"} {
		sent := h.codex("s", "assign_task", map[string]any{"to": "codex:a", "brief": "Odd metadata"})
		if _, err := h.ag.storage.db().Exec("UPDATE tasks SET metadata = ? WHERE id = ?", metadata, sent.result["taskId"]); err != nil {
			t.Fatal(err)
		}
	}
	r := h.codex("s", "peers", nil)
	eq(t, r.status, 200)
	for _, p := range r.result["peers"].([]any) {
		for _, task := range p.(map[string]any)["tasks"].([]any) {
			eq(t, task.(map[string]any)["title"], any(""))
		}
	}
	eq(t, len(openTaskIDs(t, h, "s", "codex:a")), 2)
}
