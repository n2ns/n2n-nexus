package agents

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/api"
)

type approvalFrame struct {
	ID            int64
	Status        int
	Body          struct{ Approvals []approval }
	ApprovalDelta *struct {
		Upsert  []approval
		Removed []struct{ ID, Reason string }
	}
}

type approvalLink struct {
	t      *testing.T
	link   *api.Link
	frames chan approvalFrame
}

// watchApprovals opens a link that watches; the snapshot comes first.
func watchApprovals(t *testing.T, h *harness) *approvalLink {
	t.Helper()
	l := &approvalLink{t: t, frames: make(chan approvalFrame, 32)}
	l.link = h.srv.Config.Handler.(*api.Server).OpenLink("device:approvals", func(_ context.Context, frame any) error {
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		var f approvalFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			return err
		}
		l.frames <- f
		return nil
	})
	t.Cleanup(l.link.Close)
	l.request(`"watchApprovals":{}`)
	return l
}

func (l *approvalLink) request(body string) {
	l.t.Helper()
	if err := l.link.Receive([]byte(`{"id":1,` + body + `}`)); err != nil {
		l.t.Fatal(err)
	}
}

func (l *approvalLink) next() approvalFrame {
	l.t.Helper()
	select {
	case f := <-l.frames:
		return f
	case <-time.After(3 * time.Second):
		l.t.Fatal("no frame about an approval")
		return approvalFrame{}
	}
}

func (l *approvalLink) opened() approval {
	l.t.Helper()
	f := l.next()
	if f.ApprovalDelta == nil || len(f.ApprovalDelta.Upsert) != 1 {
		l.t.Fatalf("no new approval: %+v", f)
	}
	return f.ApprovalDelta.Upsert[0]
}

func (l *approvalLink) removed(id, reason string) {
	l.t.Helper()
	f := l.next()
	if f.ApprovalDelta == nil || len(f.ApprovalDelta.Removed) != 1 {
		l.t.Fatalf("nothing removed: %+v", f)
	}
	eq(l.t, f.ApprovalDelta.Removed[0].ID, id)
	eq(l.t, f.ApprovalDelta.Removed[0].Reason, reason)
}

// approve returns the status; a taken answer also takes the approval back on this link, before or after.
func (l *approvalLink) approve(id, rest string) int {
	l.t.Helper()
	l.request(`"approve":{"approval":"` + id + `",` + rest + `}`)
	f := l.next()
	if f.ApprovalDelta != nil {
		eq(l.t, f.ApprovalDelta.Removed[0].Reason, "answered")
		f = l.next()
	}
	return f.Status
}

func bash(id, digit string) map[string]any {
	digest := ""
	for range 64 {
		digest += digit
	}
	return map[string]any{"tool_name": "Bash", "tool_use_id": id, "tool_input_digest": digest}
}

func asks(kind, tool, digit string) map[string]any {
	x := bash("", digit)
	delete(x, "tool_use_id")
	x["tool_name"] = tool
	x["approval_id"] = "ask-" + digit
	a := map[string]any{"kind": kind, "via": "approve", "tool": tool, "input": map[string]any{"command": "make"}, "truncated": false}
	if kind == "question" {
		a["questions"] = []any{map[string]any{"question": "Which?", "header": "Pick", "multiSelect": false,
			"options": []any{map[string]any{"label": "One", "description": "first"}}}}
	}
	x["approval"] = a
	return x
}

func working(t *testing.T, opts ...hostOption) (*harness, *approvalLink) {
	h := start(t, opts...)
	h.hook("claude", "SessionStart", "s")
	h.hook("claude", "UserPromptSubmit", "s")
	l := watchApprovals(t, h)
	eq(t, len(l.next().Body.Approvals), 0)
	return h, l
}

func TestLongRequestOnThePhone(t *testing.T) {
	h, l := working(t, listenWait(5*time.Second))
	request := asks("permission", "Write", "a")
	content := strings.Repeat("界", 30_000) + "end"
	request["approval"].(map[string]any)["input"] = map[string]any{"content": content}
	hook := h.openHook("claude", "PermissionRequest", "s", request)
	p := l.opened()
	eq(t, p.Truncated, false)
	eq(t, p.Input.(map[string]any)["content"] == content, true)
	eq(t, l.approve(p.ID, `"allow":true`), 200)
	eq(t, hook.wait(t)["approval"].(map[string]any)["allow"], any(true))
}

func TestApproveOnThePhone(t *testing.T) {
	h, l := working(t, listenWait(5*time.Second))
	h.hook("claude", "PreToolUse", "s", bash("t1", "a"))
	hook := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
	p := l.opened()
	eq(t, p.Session, "claude:s")
	eq(t, p.Machine.Hostname, "box")
	eq(t, p.Kind, "permission")
	eq(t, p.Input.(map[string]any)["command"], any("make"))
	// A phone that comes later sees it, too.
	eq(t, watchApprovals(t, h).next().Body.Approvals[0].ID, p.ID)
	eq(t, l.approve(p.ID, `"allow":true`), 200)
	eq(t, hook.wait(t)["approval"].(map[string]any)["allow"], any(true))
	eq(t, l.approve(p.ID, `"allow":false`), 410)

	hook = h.openHook("claude", "PermissionRequest", "s", asks("plan", "ExitPlanMode", "b"))
	eq(t, l.approve(l.opened().ID, `"allow":false,"message":"smaller"`), 200)
	answer := hook.wait(t)["approval"].(map[string]any)
	eq(t, answer["allow"], any(false))
	contains(t, answer["message"].(string), "said to you: smaller")

	hook = h.openHook("claude", "PermissionRequest", "s", asks("question", "AskUserQuestion", "c"))
	p = l.opened()
	eq(t, p.Questions[0].Options[0].Label, "One")
	eq(t, l.approve(p.ID, `"allow":true`), 400)
	eq(t, l.approve(p.ID, `"allow":true,"answers":{"Which?":"neither"}`), 200)
	eq(t, hook.wait(t)["approval"].(map[string]any)["answers"].(map[string]any)["Which?"], any("neither"))
}

// A Claude prompt can have both a standby wait and a permission hook.
func TestApprovalLeavesStandbyWaitOpen(t *testing.T) {
	h, l := working(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "sender")
	standby := h.openHook("claude", texts0BackgroundWait(), "s", map[string]any{"turn_wait": true})
	h.until("standby registered", func() bool {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return len(h.ag.waiters["claude:s"]) == 1
	})
	h.hook("claude", "PreToolUse", "s", bash("t1", "a"))
	permission := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
	id := l.opened().ID
	eq(t, l.approve(id, `"allow":true`), 200)
	eq(t, permission.wait(t)["approval"].(map[string]any)["allow"], any(true))
	h.hook("claude", "Interrupt", "s")
	eq(t, h.status("claude:s"), "listening")
	h.send("sender", "claude:s", "resume", false)
	contains(t, standby.wait(t).str("wake"), "resume")
}

func TestAnsweredAtTheComputer(t *testing.T) {
	h, l := working(t, listenWait(5*time.Second))
	h.hook("claude", "PreToolUse", "s", bash("t1", "a"))
	h.hook("claude", "PreToolUse", "s", bash("t2", "b"))
	first := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
	eq(t, l.opened().ID, "ask-a")
	second := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "b"))
	l.opened()
	// Only the call that has run is answered.
	h.hook("claude", "PostToolUse", "s", bash("t2", ""))
	l.removed("ask-b", "computer")
	eq(t, second.wait(t)["gone"], any(true))
	h.hook("claude", "Stop", "s")
	l.removed("ask-a", "computer")
	eq(t, first.wait(t)["gone"], any(true))

	// A refusal ends the hook, and so does its time limit.
	h.hook("claude", "UserPromptSubmit", "s")
	refused := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "c"))
	l.opened()
	refused.cancel()
	l.removed("ask-c", "gone")
	late := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "d"))
	l.opened()
	h.at(time.Duration(testContract.Hook.Timing.WaitHookTimeoutSec-10) * time.Second)
	late.cancel()
	l.removed("ask-d", "expired")
}

func TestApprovalWaitsOn(t *testing.T) {
	h, l := working(t)
	out := h.hook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
	l.opened()
	eq(t, out["timeout"], any(true))
	eq(t, out.str("approval_id"), "ask-a")
	// Answered before the hook asks again: it gets the answer then.
	eq(t, l.approve("ask-a", `"allow":true`), 200)
	eq(t, h.hook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))["approval"].(map[string]any)["allow"], any(true))

	// The next host takes over a request that is still open.
	h.hook("claude", "PermissionRequest", "s", asks("permission", "Bash", "b"))
	h.restart()
	l = watchApprovals(t, h)
	l.next()
	hook := h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "b"))
	eq(t, l.opened().ID, "ask-b")
	eq(t, l.approve("ask-b", `"allow":false`), 200)
	eq(t, hook.wait(t)["approval"].(map[string]any)["message"], any(testContract.Hook.Texts.ApprovalDenied))
}

func TestCodexQuestions(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "s")
	h.hook(direct, "SessionStart", "phone")
	l := watchApprovals(t, h)
	l.next()
	ask := func(call string) approval {
		q := func(text string) any {
			return map[string]any{"question": text, "header": "", "options": []any{}, "multiSelect": false}
		}
		eq(t, h.hook("codex", "PreToolUse", "s", map[string]any{"tool_name": "request_user_input_async", "tool_use_id": call, "approval": map[string]any{
			"kind": "question", "via": "say", "tool": "request_user_input_async", "truncated": false, "questions": []any{q("Color?"), q("Fruit?")}}}) == nil, true)
		return l.opened()
	}
	answer := func(call string, n int) {
		h.hook("codex", "UserPromptSubmit", "s", map[string]any{"answered_questions": []any{map[string]any{"tool_use_id": call, "question": n}}})
	}
	p := ask("c1")
	eq(t, p.Via, "say")
	eq(t, l.approve(p.ID, `"allow":true`), 400)
	// Codex reports the call as done before the user has answered, and the turn can end.
	h.hook("codex", "PostToolUse", "s")
	h.hook("codex", "Stop", "s")
	answer("c1", 0)
	left := l.opened()
	eq(t, left.ID, p.ID)
	eq(t, len(left.Questions), 1)
	eq(t, left.Questions[0].Question, "Fruit?")
	answer("c1", 1)
	l.removed(p.ID, "computer")

	// An ordinary prompt during the turn leaves the question open, one after it answers it.
	p = ask("c2")
	h.hook("codex", "UserPromptSubmit", "s")
	h.hook("codex", "Stop", "s")
	h.hook("codex", "UserPromptSubmit", "s")
	l.removed(p.ID, "computer")
	p = ask("c3")
	// The user only asks something back.
	h.direct("phone", "send", map[string]any{"to": "codex:s", "text": "why an apple?", "keepQuestions": true})
	eq(t, len(h.ag.approvals.asked), 1)
	h.direct("phone", "send", map[string]any{"to": "codex:s", "text": "green, an apple"})
	l.removed(p.ID, "answered")
	p = ask("c4")
	h.hook("codex", "SessionEnd", "s")
	l.removed(p.ID, "gone")
}

func TestCodexQuestionsOutliveTheHost(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "s")
	h.hook(direct, "SessionStart", "phone")
	l := watchApprovals(t, h)
	l.next()
	ask := func(call string) approval {
		q := func(text string) any {
			return map[string]any{"question": text, "header": "", "options": []any{map[string]any{"label": "Red", "description": ""}}, "multiSelect": false}
		}
		h.hook("codex", "PreToolUse", "s", map[string]any{"tool_name": "request_user_input_async", "tool_use_id": call, "approval": map[string]any{
			"kind": "question", "via": "say", "tool": "request_user_input_async", "input": map[string]any{"a": "b"}, "truncated": false, "questions": []any{q("Color?"), q("Fruit?")}}})
		return l.opened()
	}
	answer := func(call string, n int) {
		h.hook("codex", "UserPromptSubmit", "s", map[string]any{"answered_questions": []any{map[string]any{"tool_use_id": call, "question": n}}})
	}
	restart := func(want ...approval) {
		t.Helper()
		h.restart()
		l = watchApprovals(t, h)
		f := l.next()
		eq(t, len(f.Body.Approvals), len(want))
		for i, p := range f.Body.Approvals {
			got, _ := json.Marshal(p)
			was, _ := json.Marshal(want[i])
			eq(t, string(got), string(was))
		}
	}

	restart(ask("c1"))
	answer("c1", 0)
	left := l.opened()
	restart(left)
	answer("c1", 1)
	l.removed(left.ID, "computer")
	restart()

	// Answered on the phone while Codex has not come back yet.
	p := ask("c2")
	restart(p)
	h.hook(direct, "SessionStart", "phone")
	h.direct("phone", "send", map[string]any{"to": "codex:s", "text": "red, an apple"})
	l.removed(p.ID, "answered")
	restart()

	// Codex was closed while there was no host.
	p = ask("c3")
	restart(p)
	h.at(31 * time.Minute)
	h.hook(direct, "SessionStart", "phone")
	l.removed(p.ID, "gone")
	restart()
}
