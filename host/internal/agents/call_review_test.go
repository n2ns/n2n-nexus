package agents

import (
	"encoding/json"
	"testing"
	"time"
)

func ringing(p *testPhone) phoneView {
	p.t.Helper()
	c := p.action("claim", "busy", false, "merge", true).Call
	return p.action("ringing", "callId", c.ID)
}

func say(p *testPhone, id, to string) {
	p.t.Helper()
	p.send("call", map[string]any{"tool": "send", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": id}, "args": map[string]any{"to": to, "text": "Hello"}}, 200)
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
	p, _ := dialPhone(t, h, "p", false)
	h.at(2 * time.Minute)
	p.send("callAction", noClaim, 409)
	eq(t, h.count("SELECT COUNT(*) FROM call_done"), 1)
	h.hook("codex", "PostToolUse", "lead")
	h.hook("codex", "Stop", "lead", said("Checked"))
	eq(t, p.action("claim", "busy", false).Call.Text, "Checked")
}

func TestRequestedCallWhileDisconnected(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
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
	p.send("callAction", noClaim, 409)
	eq(t, h.count("SELECT COUNT(*) FROM call_done"), 1)
	// It has really ended.
	h.hook("codex", "SessionEnd", "lead")
	h.restart()
	p, _ = dialPhone(t, h, "p", false)
	h.at(4 * time.Minute)
	eq(t, p.action("claim", "busy", false).Call.Text, testContract.Hook.Texts.CallSessionExited)
}

// The user answers at the computer while the phone rings.
func TestAnsweredWhileRinging(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Work")
	prompt(h, "claude", "b", "Work")
	h.at(11 * time.Minute)
	callUser(t, h, "claude", "a", ask("A?"), "calling")
	callUser(t, h, "claude", "b", ask("B?"), "calling")
	h.hook("claude", "Stop", "a", finished("A?"))
	eq(t, len(ringing(p).Call.Items), 2)
	prompt(h, "claude", "a", "Yes")
	v := p.action("presence", "busy", false)
	eq(t, v.Call.State, "ringing")
	eq(t, len(v.Call.Items), 1)
	eq(t, v.Call.Session, "claude:b")
	eq(t, v.Call.Text, "B?")
	prompt(h, "claude", "b", "Yes")
	v = p.action("presence", "busy", false)
	eq(t, v.Call == nil, true)
	eq(t, len(v.Items), 0)
	// It has rung: asked again, it is only to be read.
	stopAsked(t, h, "a", "Hm", "A?")
	callUser(t, h, "claude", "a", ask("A, then?"), "already_called")
	h.at(time.Hour)
	p.send("callAction", noClaim, 409)
}

// An answered call goes on with all its matters.
func TestAnsweredCallKeepsItems(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Work")
	h.at(11 * time.Minute)
	callUser(t, h, "claude", "a", ask("A?"), "calling")
	c := ringing(p).Call
	p.action("answered", "callId", c.ID)
	prompt(h, "claude", "a", "Yes")
	eq(t, len(p.action("presence", "busy", false).Call.Items), 1)
	eq(t, len(p.action("ended", "callId", c.ID).Items), 0)
}

func TestQuotaBackWhileRinging(t *testing.T) {
	for _, back := range []string{"works again", "time"} {
		t.Run(back, func(t *testing.T) {
			h := start(t)
			p, _ := dialPhone(t, h, "p", false)
			h.hook("antigravity", "UserPromptSubmit", "a", map[string]any{"background_prompt": true})
			h.hook("antigravity", "Stop", "a", map[string]any{"ended_by": "error", "quota_resets_at": h.t0.Add(time.Minute).UTC().Format(time.RFC3339)})
			h.at(30 * time.Second)
			eq(t, len(ringing(p).Call.Items), 1)
			if back == "time" {
				h.at(61 * time.Second)
			} else {
				h.hook("antigravity", "UserPromptSubmit", "a", map[string]any{"background_prompt": true})
				h.hook("antigravity", "Stop", "a", said("Done"))
			}
			v := p.action("presence", "busy", false)
			eq(t, v.Call == nil, true)
			eq(t, len(v.Items), 0)
		})
	}
}

func TestApprovalAnsweredWhileRinging(t *testing.T) {
	for _, where := range []string{"phone", "computer"} {
		t.Run(where, func(t *testing.T) {
			h, l := working(t)
			h.hook("claude", "UserPromptSubmit", "s", map[string]any{"monitor_id": "m"})
			h.hook("claude", "PreToolUse", "s", bash("t1", "a"))
			h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
			id := l.opened().ID
			h.pulses("s", 0, 11*time.Minute, nil)
			eq(t, h.calls(), 1)
			p, _ := dialPhone(t, h, "p", false)
			eq(t, len(ringing(p).Call.Items), 1)
			if where == "phone" {
				eq(t, l.approve(id, `"allow":true`), 200)
			} else {
				h.hook("claude", "PostToolUse", "s", bash("t1", "a"))
			}
			v := p.action("presence", "busy", false)
			eq(t, v.Call == nil, true)
			eq(t, len(v.Items), 0)
		})
	}
}

// The worker goes on while the phone rings about its blocked task.
func TestBlockedTaskGoesOnWhileRinging(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	h.hook("codex", "SessionStart", "worker")
	p, _ := dialPhone(t, h, "p", false)
	a := h.direct("phone", "assign_task", map[string]any{"to": "codex:worker", "brief": "Check"})
	report := func(rev int, status string) {
		t.Helper()
		eq(t, h.codex("worker", "report_task", map[string]any{"taskId": a.result["taskId"], "dispatchId": a.result["dispatchId"], "expectedRevision": rev, "status": status, "report": status}).status, 200)
	}
	report(0, "blocked")
	ringing(p)
	report(1, "completed")
	v := p.action("presence", "busy", false)
	eq(t, v.Call == nil, true)
	eq(t, v.Items[0].State, "banner")
	eq(t, v.Items[0].Reason, "completed")
}

// A computer's own voice client is no phone in the user's hand.
func TestDesktopClientIsNoPhone(t *testing.T) {
	for _, phone := range []bool{false, true} {
		h := start(t)
		h.hook(direct, "SessionStart", "x")
		h.hook("claude", "SessionStart", "other")
		p, _ := dialPhone(t, h, "p", false)
		prompt(h, "claude", "a", "Work")
		if phone {
			say(p, "x", "claude:other")
		} else {
			h.direct("x", "send", map[string]any{"to": "claude:other", "text": "Hello"})
			h.direct("x", "broadcast", map[string]any{"text": "Hello"})
		}
		callUser(t, h, "claude", "a", ask("A?"), "calling")
		want := "waiting"
		if phone {
			want = "queued"
		}
		eq(t, p.action("presence", "busy", false).Items[0].State, want)
	}
}

func TestDesktopApprovalIsNoPhone(t *testing.T) {
	for _, phone := range []bool{false, true} {
		h, l := working(t)
		if phone {
			l.request(`"watchCalls":{"deviceId":"l","busy":false}`)
			l.next()
		}
		h.openHook("claude", "PermissionRequest", "s", asks("permission", "Bash", "a"))
		id := l.opened().ID
		prompt(h, "claude", "a", "Work")
		eq(t, l.approve(id, `"allow":true`), 200)
		callUser(t, h, "claude", "a", ask("A?"), "calling")
		want := "waiting"
		if phone {
			want = "queued"
		}
		p, _ := dialPhone(t, h, "p", false)
		eq(t, p.action("presence", "busy", false).Items[0].State, want)
	}
}

// An open page reports what it shows by itself: nobody has touched the phone.
func TestSeenByItselfIsNoPhoneInHand(t *testing.T) {
	for _, auto := range []bool{true, false} {
		h := start(t)
		p, _ := dialPhone(t, h, "p", false)
		prompt(h, "claude", "a", "Work")
		callUser(t, h, "claude", "a", ask("A?"), "calling")
		id := p.action("presence", "busy", false).Items[0].ID
		prompt(h, "claude", "b", "Work")
		args := []any{"itemIds", []string{id}}
		if auto {
			args = append(args, "auto", true)
		}
		eq(t, p.action("seen", args...).Items[0].Seen, true)
		callUser(t, h, "claude", "b", ask("B?"), "calling")
		want := "queued"
		if auto {
			want = "waiting"
		}
		for _, i := range p.action("presence", "busy", false).Items {
			if i.Session == "claude:b" {
				eq(t, i.State, want)
			}
		}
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
