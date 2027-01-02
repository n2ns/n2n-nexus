package agents

import (
	"encoding/json"
	"testing"
	"time"
)

// ringing rings for all that is in the list.
func ringing(p *testPhone) *activeCall {
	p.t.Helper()
	return p.act(200, "ringing", "callId", p.claim(200).ID)
}

func say(p *testPhone, id, to string) {
	p.t.Helper()
	p.request("call", map[string]any{"tool": "send", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": id}, "args": map[string]any{"to": to, "text": "Hello"}}, 200)
}

// The result of the work it gave out has woken the session, which goes on with it while the host starts anew.
func TestRequestedCallAfterRestart(t *testing.T) {
	h := start(t)
	prompt(h, "codex", "lead", "Check it and call me")
	h.hook("codex", "SessionStart", "worker")
	callUser(t, h, "codex", "lead", whenDone, "registered")
	work := dispatchForCall(t, h, "lead", "worker")
	h.hook("codex", "Stop", "lead", said("Handed out"))
	work("completed")
	h.openHook("codex", texts0BackgroundWait(), "lead").wait(t)
	h.hook("codex", "UserPromptSubmit", "lead")
	eq(t, h.status("codex:lead"), "working")
	h.restart()
	p := dialPhone(t, h, "p", nil)
	h.at(2 * time.Minute)
	eq(t, p.texts(), "")
	eq(t, h.count("SELECT COUNT(*) FROM call_done"), 1)
	h.hook("codex", "PostToolUse", "lead")
	h.hook("codex", "Stop", "lead", said("Checked"))
	eq(t, p.texts(), "Checked")
}

func TestRequestedCallWhileDisconnected(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	offer := map[string]any{"monitor_id": "m"}
	h.hook("codex", "SessionStart", "lead", offer)
	h.hook("codex", "SessionPulse", "lead", offer)
	prompt(h, "codex", "lead", "Check it and call me")
	h.hook("codex", "SessionStart", "worker")
	callUser(t, h, "codex", "lead", whenDone, "registered")
	work := dispatchForCall(t, h, "lead", "worker")
	h.hook("codex", "Stop", "lead", said("Handed out"))
	work("completed")
	h.openHook("codex", texts0BackgroundWait(), "lead").wait(t)
	h.hook("codex", "UserPromptSubmit", "lead")
	h.at(2 * time.Minute)
	h.hook("codex", "PostToolUse", "worker")
	eq(t, h.session("codex:lead").StaleFrom, "working")
	eq(t, p.texts(), "")
	eq(t, h.count("SELECT COUNT(*) FROM call_done"), 1)
	// It has really ended.
	h.hook("codex", "SessionEnd", "lead")
	h.restart()
	p = dialPhone(t, h, "p", nil)
	h.at(4 * time.Minute)
	eq(t, p.texts(), testContract.Hook.Texts.CallSessionExited)
}

// The user answers at the computer while the phone rings.
func TestAnsweredWhileRinging(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	prompt(h, "claude", "a", "Work")
	prompt(h, "claude", "b", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	callUser(t, h, "claude", "b", ask("B?"), "sent")
	h.hook("claude", "Stop", "a", finished("A?"))
	eq(t, len(ringing(p).Events), 2)
	prompt(h, "claude", "a", "Yes")
	p.sync()
	eq(t, p.call.State, "ringing")
	eq(t, len(p.call.Events), 1)
	eq(t, p.call.Events[0], p.only().ID)
	prompt(h, "claude", "b", "Yes")
	eq(t, p.texts(), "")
	eq(t, p.call == nil, true)
}

// An approval is there at once, and is no more wherever it is answered.
func TestApprovalEvent(t *testing.T) {
	for _, where := range []string{"phone", "computer"} {
		t.Run(where, func(t *testing.T) {
			h, l := working(t)
			p := dialPhone(t, h, "p", nil)
			h.hook("claude", "UserPromptSubmit", "s", map[string]any{"monitor_id": "m"})
			h.hook("claude", "PreToolUse", "s", bash("t1", "a"))
			h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
			id := l.opened().ID
			e := p.only()
			eq(t, e.ID, id)
			eq(t, e.Type, approvalEvent)
			eq(t, e.Open, true)
			eq(t, e.Approval.Tool, "Bash")
			ringing(p)
			if where == "phone" {
				eq(t, l.approve(id, `"allow":true`), 200)
			} else {
				h.hook("claude", "PostToolUse", "s", bash("t1", "a"))
			}
			eq(t, p.texts(), "")
			eq(t, p.call == nil, true)
			eq(t, p.removed[id], goneAnswered)
		})
	}
}

// The hook asks again under its ID after a restart of the host: it is the same event.
func TestApprovalEventAfterRestart(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	prompt(h, "claude", "s", "Plan it")
	p := dialPhone(t, h, "p", nil)
	h.openHook("claude", "PermissionRequest", "s", asks("plan", "ExitPlanMode", "a"))
	p.waitFor(1)
	e := p.only()
	eq(t, e.Type, planEvent)
	p.act(200, "missed", "callId", p.claim(200).ID)
	h.restart()
	p = dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	h.openHook("claude", "PermissionRequest", "s", asks("plan", "ExitPlanMode", "a"))
	p.waitFor(1)
	eq(t, p.only().At, e.At)
	eq(t, p.refused(), "taken")
}

// Codex tells only that it waits in its window.
func TestWindowEvent(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	prompt(h, "codex", "a", "Work")
	p := dialPhone(t, h, "p", nil)
	pulse := func(awaiting bool) {
		t.Helper()
		h.hook("codex", "SessionPulse", "a", map[string]any{"monitor_id": "m", "terminals": []any{}, "awaiting": awaiting})
	}
	pulse(true)
	e := p.only()
	eq(t, e.Type, approvalEvent)
	eq(t, e.Approval == nil, true)
	pulse(true)
	eq(t, p.only().At, e.At)
	pulse(false)
	eq(t, p.texts(), "")
	eq(t, p.removed[e.ID], goneAnswered)
	pulse(true)
	eq(t, p.only().ID, e.ID)
}

func TestDesktopApprovalIsNoPhone(t *testing.T) {
	for _, phone := range []bool{false, true} {
		h, _ := working(t)
		prompt(h, "claude", "a", "Work")
		p := dialPhone(t, h, "p", nil)
		h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
		id := p.waitFor(1).events[0].ID
		if status, _ := h.ag.approve(phone, id, true, "", nil); status != 200 {
			t.Fatal(status)
		}
		eq(t, p.sync().atComputer, !phone)
	}
}

// A phone tells the result of work it gave out from another AI that turns to this one.
func TestReportInReceived(t *testing.T) {
	h := start(t)
	prompt(h, "codex", "lead", "Check it")
	h.hook("codex", "SessionStart", "worker")
	work := dispatchForCall(t, h, "lead", "worker")
	h.hook("codex", "Stop", "lead", said("Handed out"))
	work("completed")
	h.send("worker", "codex:lead", "By the way", false)
	h.openHook("codex", texts0BackgroundWait(), "lead").wait(t)
	h.hook("codex", "UserPromptSubmit", "lead")
	h.hook("codex", "Stop", "lead", said("Checked"))
	var raw string
	if err := h.st.DB.QueryRow("SELECT json_extract(payload,'$.turn.received') FROM chat_events WHERE json_extract(payload,'$.turn.text')='Checked'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var received []map[string]any
	if err := json.Unmarshal([]byte(raw), &received); err != nil {
		t.Fatal(err)
	}
	eq(t, len(received), 2)
	eq(t, received[0]["report"], any(true))
	_, has := received[1]["report"]
	eq(t, has, false)
}
