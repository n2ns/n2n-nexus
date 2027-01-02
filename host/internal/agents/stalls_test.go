package agents

import (
	"strings"
	"testing"
	"time"

	"nexus/host/internal/taskdispatch"
)

// pulses beats the monitor of a session every 30 s up to the given time, and
// returns the actions it was handed.
func (h *harness) pulses(session string, from, to time.Duration, extra map[string]any) []map[string]any {
	h.t.Helper()
	var actions []map[string]any
	for at := from; at <= to; at += 30 * time.Second {
		h.at(at)
		input := map[string]any{"monitor_id": "m"}
		for k, v := range extra {
			input[k] = v
		}
		out := h.hook("claude", "SessionPulse", session, input)
		list, _ := out["actions"].([]any)
		for _, a := range list {
			actions = append(actions, a.(map[string]any))
		}
	}
	return actions
}

func (h *harness) stalls() []stallItem {
	h.t.Helper()
	h.ag.mu.Lock()
	defer h.ag.mu.Unlock()
	items, err := h.ag.stallItems("1")
	if err != nil {
		h.t.Fatal(err)
	}
	return items
}

func (h *harness) calls() int {
	h.t.Helper()
	var n int
	if err := h.st.DB.QueryRow("SELECT COUNT(*) FROM user_events WHERE type IN ('command','silent','quota','approval') AND gone=''").Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestStalledCommand(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "UserPromptSubmit", "a", map[string]any{"user_prompt": "build"})
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "command": "make all"})
	can := map[string]any{"can": map[string]any{"stop": true}}
	// Each device says for itself after what time it wants to hear of a command.
	dialPhone(t, h, "none", nil)
	h.pulses("a", 0, 14*time.Minute, can)
	late := dialPhone(t, h, "late", map[string]any{"command": 30})
	p := dialPhone(t, h, "p", map[string]any{"command": 15})
	eq(t, len(h.stalls()), 0)
	h.pulses("a", 14*time.Minute, 16*time.Minute, can)
	eq(t, len(h.stalls()), 1)
	e := p.only()
	eq(t, e.Type, commandEvent)
	eq(t, e.Command, "make all")
	eq(t, e.Open, true)
	eq(t, late.texts(), "")
	h.pulses("a", 16*time.Minute, 31*time.Minute, can)
	eq(t, late.only().ID, e.ID)
	items := h.stalls()
	eq(t, len(items), 1)
	eq(t, items[0].Command, "make all")
	eq(t, len(items[0].Actions), 2)
	eq(t, h.calls(), 1)
	eq(t, e.StallID, items[0].ID)
	status, _ := h.ag.answerStall(false, items[0].ID, "stop", "")
	eq(t, status, 200)
	eq(t, h.calls(), 0)
	actions := h.pulses("a", 31*time.Minute, 31*time.Minute, can)
	eq(t, len(actions), 1)
	eq(t, actions[0]["command"], any("make all"))
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1"})
	h.pulses("a", 31*time.Minute, 31*time.Minute, map[string]any{"results": []any{map[string]any{"id": items[0].ID, "ok": true}}})
	eq(t, len(h.stalls()), 0)
	var notices int
	if err := h.st.DB.QueryRow("SELECT COUNT(*) FROM agent_notices WHERE text LIKE '%make all%'").Scan(&notices); err != nil {
		t.Fatal(err)
	}
	eq(t, notices, 1)
}

func TestStalledSessionIsRescuedBeforeTheUserIsCalled(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "UserPromptSubmit", "a", map[string]any{"user_prompt": "work"})
	can := map[string]any{"can": map[string]any{"rescue": true, "reopen": true, "replace": true}}
	at := time.Duration(0)
	next := func(kind string) {
		t.Helper()
		actions := h.pulses("a", at, at+11*time.Minute, can)
		at += 11 * time.Minute
		eq(t, len(actions), 1)
		eq(t, actions[0]["type"], any(kind))
		h.pulses("a", at, at, map[string]any{"can": can["can"], "results": []any{map[string]any{"id": kind, "ok": true}}})
		eq(t, h.calls(), 0)
	}
	next("say")
	next("rescue")
	next("reopen")
	h.pulses("a", at, at+11*time.Minute, can)
	items := h.stalls()
	eq(t, len(items), 1)
	eq(t, strings.Join(items[0].Tried, ","), "poke,interrupt,reopen")
	eq(t, items[0].Work, "work")
	eq(t, items[0].Kind, stallSilentKind)
	eq(t, h.calls(), 1)
	// A sign of life takes it all back.
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Read", "tool_use_id": "t"})
	eq(t, len(h.stalls()), 0)
	eq(t, h.calls(), 0)
}

func TestInterruptedSessionIsLeftAlone(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "UserPromptSubmit", "a", map[string]any{"user_prompt": "work"})
	can := map[string]any{"can": map[string]any{"rescue": true}, "interrupted": true}
	eq(t, len(h.pulses("a", 0, 25*time.Minute, can)), 0)
	eq(t, len(h.stalls()), 0)
	eq(t, h.calls(), 0)
}

func TestStalledSessionWithoutRescueIsCalledAndReplaced(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m", "project": "repo"})
	h.hook("claude", "SessionStart", "lead")
	task := h.claude("lead", "assign_task", map[string]any{"to": "claude:a", "brief": "Fix the form"}).result["taskId"].(string)
	h.hook("claude", "UserPromptSubmit", "a", map[string]any{"user_prompt": "fix the login"})
	can := map[string]any{"can": map[string]any{"replace": true, "clients": []any{"codex", "claude", "nonsense"}}}
	eq(t, len(h.pulses("a", 0, 11*time.Minute, can)), 0)
	items := h.stalls()
	eq(t, len(items), 1)
	// The kind of the session first, and only what its computer has.
	eq(t, strings.Join(items[0].Clients, ","), "claude,codex")
	status, _ := h.ag.answerStall(false, items[0].ID, "replace", "pi")
	eq(t, status, 400)
	status, _ = h.ag.answerStall(false, items[0].ID, "replace", "codex")
	eq(t, status, 200)
	actions := h.pulses("a", 11*time.Minute, 11*time.Minute, can)
	eq(t, len(actions), 1)
	eq(t, actions[0]["type"], any("replace"))
	eq(t, actions[0]["client"], any("codex"))
	var id, content string
	if err := h.st.DB.QueryRow("SELECT id, content FROM handoffs").Scan(&id, &content); err != nil {
		t.Fatal(err)
	}
	contains(t, content, "fix the login")
	contains(t, content, task+": Fix the form")
	h.hook("claude", "SessionStart", "b", map[string]any{"project": "repo"})
	eq(t, h.claude("b", "save_handoff", map[string]any{"handoffId": id, "status": "taken"}).status, 200)
	eq(t, len(h.stalls()), 0)
	eq(t, h.count("SELECT COUNT(*) FROM tasks t JOIN task_dispatches d ON "+taskdispatch.Current+" WHERE t.id = ? AND d.assignee_id = 'claude:b'", task), 1)
}

func TestIdleWorkerIsAskedOnceAndCalledOnlyAfterDelivery(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "SessionStart", "lead")
	sent := h.claude("lead", "assign_task", map[string]any{"to": "claude:a", "brief": "Fix the form"}).result
	h.hook("claude", "UserPromptSubmit", "a")
	eq(t, h.claude("a", "report_task", map[string]any{"taskId": sent["taskId"], "dispatchId": sent["dispatchId"], "expectedRevision": 0, "status": "accepted", "report": "on it"}).status, 200)
	h.hook("claude", "Stop", "a")
	h.pulses("a", 0, 25*time.Minute, nil)
	eq(t, h.count("SELECT COUNT(*) FROM agent_notices WHERE text LIKE '%no activity%'"), 1)
	// Still queued: no call.
	eq(t, h.calls(), 0)
	if _, err := h.st.DB.Exec("UPDATE agent_notices SET notified_at = '2000-01-01T00:00:00.000Z'"); err != nil {
		t.Fatal(err)
	}
	h.pulses("a", 25*time.Minute, 37*time.Minute, nil)
	eq(t, h.calls(), 1)
}

func TestWaitingApprovalAndQuotaCall(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "UserPromptSubmit", "a")
	h.openHook("claude", "PermissionRequest", "a", map[string]any{"tool_name": "Bash", "approval": map[string]any{"kind": "permission", "via": "approve", "tool": "Bash", "truncated": false}})
	h.until("the approval", func() bool {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return len(h.ag.approvals.asked) == 1
	})
	eq(t, h.calls(), 1)
	// It is no silence.
	h.pulses("a", 0, 11*time.Minute, nil)
	eq(t, h.calls(), 1)
	h.hook("claude", "SessionStart", "b")
	h.hook("claude", "UserPromptSubmit", "b")
	h.hook("claude", "StopFailure", "b", map[string]any{"error": "rate_limit"})
	eq(t, h.calls(), 2)
}

func TestStalledBackgroundCommand(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "UserPromptSubmit", "a")
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "command": "make all"})
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "background": true})
	h.hook("claude", "Stop", "a")
	p := dialPhone(t, h, "p", map[string]any{"command": 15})
	h.pulses("a", 0, 31*time.Minute, nil)
	eq(t, len(h.stalls()), 1)
	// It keeps nobody waiting.
	eq(t, p.only().InBack, true)
	eq(t, p.only().Open, false)
	h.pulses("a", 31*time.Minute, 31*time.Minute, map[string]any{"ended": []any{"t1"}})
	eq(t, len(h.stalls()), 0)
	eq(t, h.calls(), 0)
}
