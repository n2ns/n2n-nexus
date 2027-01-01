package agents

import (
	"math"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/api"
)

// reported sends what a computer read from its records; times are from the start of the test.
func reported(h *harness, session, project string, from, to time.Duration, more map[string]any) {
	h.t.Helper()
	r := map[string]any{"id": session + to.String(), "client": "claude", "session": session, "model": "claude-opus-5-6", "project": project,
		"began": h.t0.Add(from).UnixMilli(), "at": h.t0.Add(to).UnixMilli(), "input": 1000, "cacheRead": 0, "cacheWrite": 0, "cacheWriteLong": 0, "output": 1000}
	for k, v := range more {
		r[k] = v
	}
	// Twice: a response that comes again counts once.
	for range 2 {
		if out := h.hook("claude", "UsageReport", "", map[string]any{"usage": []any{r}}); out["after"] == nil {
			h.t.Fatalf("no answer: %v", out)
		}
	}
}

func (h *harness) usage(q api.UsageQuery) map[string]any {
	h.t.Helper()
	out, err := h.ag.usageOf(q)
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// total adds up the days of a project, so that midnight during the test does not matter.
func (h *harness) total(project string) usageSum {
	h.t.Helper()
	sum := usageSum{}
	for _, d := range h.usage(api.UsageQuery{Project: &project})["days"].([]*projectDay) {
		sum.add(d.usageSum)
	}
	return sum
}

const opus = 0.024 // 1000 tokens in and out

func near(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-5 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestUsageCountsParallelWorkOnce(t *testing.T) {
	h := start(t)
	for _, id := range []string{"a", "b"} {
		h.hook("claude", "SessionStart", id, map[string]any{"project": "shop"})
	}
	h.hook("claude", "UserPromptSubmit", "a")
	h.at(4 * time.Minute)
	h.hook("claude", "UserPromptSubmit", "b")
	h.at(10 * time.Minute)
	h.hook("claude", "Stop", "a")
	turn := lastCallTurn(t, h, "claude:a")
	h.at(12 * time.Minute)
	h.hook("claude", "Stop", "b")
	// The user thinks for an hour.
	h.at(72 * time.Minute)
	h.hook("claude", "UserPromptSubmit", "a")
	h.at(73 * time.Minute)
	h.hook("claude", "Stop", "a")
	reported(h, "a", "shop", time.Minute, 2*time.Minute, nil)
	reported(h, "b", "shop", 5*time.Minute, 6*time.Minute, nil)
	sum := h.total("shop")
	eq(t, sum.Ms, (13 * time.Minute).Milliseconds())
	near(t, sum.Usd, 2*opus)
	one := h.usage(api.UsageQuery{Turn: turn})["turn"].(usageSum)
	eq(t, one.Ms, (10 * time.Minute).Milliseconds())
	near(t, one.Usd, opus)
}

func TestUsageLeavesOutWaitingForTheUser(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"project": "shop"})
	h.hook("claude", "UserPromptSubmit", "a")
	h.at(time.Minute)
	ask := h.openHook("claude", "PermissionRequest", "a", map[string]any{"tool_name": "Bash", "approval_id": "x",
		"approval": map[string]any{"kind": "tool", "via": "approve", "tool": "Bash", "input": map[string]any{}, "truncated": false, "questions": []any{}}})
	h.until("the request", func() bool { h.ag.mu.Lock(); defer h.ag.mu.Unlock(); return len(h.ag.approvals.asked) == 1 })
	h.at(31 * time.Minute)
	h.ag.approve(false, "x", true, "", nil)
	ask.wait(t)
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash"})
	h.at(33 * time.Minute)
	h.hook("claude", "Stop", "a")
	eq(t, h.total("shop").Ms, (3 * time.Minute).Milliseconds())
}

func TestUsageOfTasks(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "shopper", map[string]any{"project": "shop"})
	h.hook("codex", "SessionStart", "lead", map[string]any{"project": "office"})
	h.hook("codex", "SessionStart", "w", map[string]any{"project": "office"})
	h.hook("codex", "UserPromptSubmit", "w")
	task := func(title string) (string, func(string)) {
		r := h.codex("lead", "assign_task", map[string]any{"to": "codex:w", "brief": title, "project": "shop"})
		eq(t, r.status, 200)
		rev := 0
		return r.result["taskId"].(string), func(status string) {
			r := h.codex("w", "report_task", map[string]any{"taskId": r.result["taskId"], "dispatchId": r.result["dispatchId"], "expectedRevision": rev, "status": status, "report": status})
			eq(t, r.status, 200)
			rev++
		}
	}
	one, first := task("one")
	two, second := task("two")
	h.at(time.Minute)
	first("accepted")
	h.at(5 * time.Minute)
	second("accepted")
	h.at(10 * time.Minute)
	first("completed")
	h.at(12 * time.Minute)
	second("completed")
	h.at(15 * time.Minute)
	h.hook("codex", "Stop", "w")
	codex := map[string]any{"client": "codex"}
	reported(h, "w", "office", 30*time.Second, 40*time.Second, codex)   // before the tasks
	reported(h, "w", "office", 2*time.Minute, 3*time.Minute, codex)     // the first alone
	reported(h, "w", "office", 6*time.Minute, 7*time.Minute, codex)     // both
	reported(h, "w", "office", 11*time.Minute, 11*time.Minute+1, codex) // the second alone
	tasks := h.usage(api.UsageQuery{Tasks: []string{one, two, "none"}})["tasks"].(map[string]usageSum)
	eq(t, len(tasks), 2)
	eq(t, tasks[one].Ms, (9 * time.Minute).Milliseconds())
	near(t, tasks[one].Usd, 1.5*opus)
	eq(t, tasks[two].Ms, (7 * time.Minute).Milliseconds())
	near(t, tasks[two].Usd, 1.5*opus)
	// The work counts for the project of the tasks, the rest for the session's own.
	shop, office := h.total("shop"), h.total("office")
	eq(t, shop.Ms, (11 * time.Minute).Milliseconds())
	near(t, shop.Usd, 3*opus)
	eq(t, office.Ms, (4 * time.Minute).Milliseconds())
	near(t, office.Usd, opus)
}

// A short task is often reported as done without having been accepted first.
func TestUsageOfTaskNeverAccepted(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "lead", map[string]any{"project": "shop"})
	h.hook("codex", "SessionStart", "w", map[string]any{"project": "shop"})
	r := h.codex("lead", "assign_task", map[string]any{"to": "codex:w", "brief": "small", "project": "shop"})
	eq(t, r.status, 200)
	id := r.result["taskId"].(string)
	h.at(time.Minute)
	h.hook("codex", "UserPromptSubmit", "w")
	h.at(4 * time.Minute)
	eq(t, h.codex("w", "report_task", map[string]any{"taskId": id, "dispatchId": r.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "done"}).status, 200)
	h.at(5 * time.Minute)
	h.hook("codex", "Stop", "w")
	reported(h, "w", "shop", 2*time.Minute, 3*time.Minute, map[string]any{"client": "codex"})
	sum := h.usage(api.UsageQuery{Tasks: []string{id}})["tasks"].(map[string]usageSum)[id]
	eq(t, sum.Ms, (3 * time.Minute).Milliseconds())
	near(t, sum.Usd, opus)
}

func TestUsageWithoutPriceAndBeforeTheStart(t *testing.T) {
	h := start(t)
	h.at(time.Hour)
	reported(h, "a", "shop", -2*time.Minute, -time.Minute, nil)
	reported(h, "a", "shop", time.Minute, 2*time.Minute, map[string]any{"model": "someone-else"})
	h.restart()
	sum := h.total("shop")
	eq(t, sum.Ms, time.Minute.Milliseconds())
	eq(t, sum.Usd, 0.0)
	eq(t, strings.Join(sum.Unpriced, ","), "someone-else")
}
