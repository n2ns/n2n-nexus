package agents

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type phoneItem struct {
	ID, Session, Name, Title, Computer, Client, State, Text, Reason, TurnID, TaskID, At, DueAt string
	Open, Rung, Seen                                                                           bool
	Options                                                                                    []string
}
type phoneView struct {
	Busy  bool
	Items []phoneItem
	Call  *struct {
		ID, DeviceID, State, Session, Title, Reason, Text string
		ItemIDs                                           []string
		Items                                             []phoneItem
	}
}
type testPhone struct {
	t    *testing.T
	conn *websocket.Conn
}

func dialPhone(t *testing.T, h *harness, id string, busy bool) (*testPhone, phoneView) {
	t.Helper()
	conn, _, err := websocket.Dial(t.Context(), strings.Replace(h.srv.URL, "http", "ws", 1)+"/api/link", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	p := &testPhone{t, conn}
	return p, p.send("watchCalls", map[string]any{"deviceId": id, "busy": busy}, 200)
}

func (p *testPhone) send(key string, args map[string]any, status int) phoneView {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.t.Context(), 3*time.Second)
	defer cancel()
	if key != "" {
		if err := wsjson.Write(ctx, p.conn, map[string]any{"id": 1, key: args}); err != nil {
			p.t.Fatal(err)
		}
	}
	for {
		var frame struct {
			Status    int
			Body      json.RawMessage
			CallDelta *phoneView
		}
		if err := wsjson.Read(ctx, p.conn, &frame); err != nil {
			p.t.Fatal(err)
		}
		if key == "" && frame.CallDelta != nil {
			return *frame.CallDelta
		}
		if frame.Status == 0 {
			continue
		}
		if frame.Status != status {
			p.t.Fatalf("got %d, want %d: %s", frame.Status, status, frame.Body)
		}
		var view phoneView
		if err := json.Unmarshal(frame.Body, &view); err != nil {
			p.t.Fatal(err)
		}
		return view
	}
}
func (p *testPhone) action(action string, params ...any) phoneView {
	p.t.Helper()
	body := map[string]any{"action": action}
	for i := 0; i < len(params); i += 2 {
		body[params[i].(string)] = params[i+1]
	}
	return p.send("callAction", body, 200)
}

func dispatchForCall(t *testing.T, h *harness, from, to string) func(string) {
	t.Helper()
	a := h.codex(from, "assign_task", map[string]any{"to": "codex:" + to, "brief": "Check " + to})
	eq(t, a.status, 200)
	rev := 0
	return func(status string) {
		t.Helper()
		r := h.codex(to, "report_task", map[string]any{"taskId": a.result["taskId"], "dispatchId": a.result["dispatchId"], "expectedRevision": rev, "status": status, "report": to + " " + status})
		eq(t, r.status, 200)
		rev++
	}
}

func TestCallOfflineTask(t *testing.T) {
	h := start(t)
	for _, id := range []string{"lead", "a", "b", "child"} {
		h.hook("codex", "SessionStart", id)
	}
	h.hook("codex", "UserPromptSubmit", "lead", map[string]any{"user_prompt": "Check both"})
	one, two := dispatchForCall(t, h, "lead", "a"), dispatchForCall(t, h, "lead", "b")
	one("accepted")
	child := dispatchForCall(t, h, "a", "child")
	child("completed")
	one("completed")
	p, v := dialPhone(t, h, "phone", false)
	eq(t, len(v.Items), 0)
	p.conn.CloseNow()
	two("failed")
	h.at(6 * time.Minute)
	h.restart()
	p, v = dialPhone(t, h, "phone", true)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].State, "banner")
	eq(t, v.Items[0].Session, "codex:lead")
	eq(t, v.Items[0].Reason, "failed")
	contains(t, v.Items[0].Text, "a completed")
	contains(t, v.Items[0].Text, "b failed")
	eq(t, v.Busy, true)
	// What follows is a call that rings.
	h.exec("UPDATE call_items SET state='queued'")
	other, _ := dialPhone(t, h, "other", false)
	claim := map[string]any{"action": "claim", "busy": false}
	other.send("callAction", claim, 409)
	p.action("presence", "busy", false)
	call := p.action("claim", "busy", false).Call
	eq(t, call.DeviceID, "phone")
	other.send("callAction", claim, 409)
	other.send("callAction", map[string]any{"action": "missed", "callId": call.ID}, 409)
	p.action("ringing", "callId", call.ID)
	back := p.action("return", "callId", call.ID)
	eq(t, back.Busy, true)
	eq(t, back.Items[0].State, "queued")
	p.action("presence", "busy", false)
	call = p.action("claim", "busy", false).Call
	p.action("ringing", "callId", call.ID)
	p.action("answered", "callId", call.ID)
	eq(t, len(p.action("ended", "callId", call.ID).Items), 0)
	other.send("callAction", claim, 409)
}

// Nobody asked for a call: an unread item, whatever happens at the computer.
func TestCallResultIsUnread(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	h.hook("codex", "UserPromptSubmit", "lead", map[string]any{"user_prompt": "Check"})
	p, _ := dialPhone(t, h, "phone", false)
	done := dispatchForCall(t, h, "lead", "worker")
	done("completed")
	v := p.send("", nil, 0)
	eq(t, v.Items[0].State, "banner")
	h.at(6 * time.Minute)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	eq(t, len(p.action("seen", "itemIds", []string{v.Items[0].ID}).Items), 0)
}

func windowTurn(t *testing.T, h *harness, s, text string) string {
	t.Helper()
	h.hook("codex", "UserPromptSubmit", s, map[string]any{"user_prompt": "Please work"})
	h.hook("codex", "Stop", s, said(text))
	return lastCallTurn(t, h, "codex:"+s)
}
func lastCallTurn(t *testing.T, h *harness, s string) string {
	t.Helper()
	var id string
	if err := h.st.DB.QueryRow("SELECT turn_id FROM session_turns WHERE session_id=?", s).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCallWindow(t *testing.T) {
	h := start(t)
	first := windowTurn(t, h, "r", "Done")
	h.at(4 * time.Minute)
	h.hook("codex", "UserPromptSubmit", "another", map[string]any{"user_prompt": "Other"})
	h.at(6 * time.Minute)
	h.hook("codex", "Stop", "another", said("Next"))
	p, _ := dialPhone(t, h, "phone", false)
	banner := p.action("offer", "reason", "completed", "turnId", first)
	eq(t, len(banner.Items), 1)
	eq(t, banner.Items[0].State, "banner")
	eq(t, banner.Items[0].Text, "Done")
	p.action("seen", "itemIds", []string{banner.Items[0].ID})
	eq(t, len(p.action("offer", "reason", "completed", "turnId", first).Items), 0)
	next := lastCallTurn(t, h, "codex:another")
	eq(t, p.action("offer", "reason", "banner", "turnId", next).Items[0].State, "banner")
}

func TestCallSnooze(t *testing.T) {
	h := start(t)
	first := windowTurn(t, h, "r", "One")
	second := windowTurn(t, h, "r", "Two")
	third := windowTurn(t, h, "other", "Three")
	p, _ := dialPhone(t, h, "phone", false)
	for _, id := range []string{first, second, third} {
		p.action("offer", "reason", "completed", "turnId", id, "immediate", true)
	}
	// An offer never rings.
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	h.exec("UPDATE call_items SET state='queued'")
	c := p.action("claim", "busy", false).Call
	eq(t, len(c.ItemIDs), 2)
	eq(t, c.Text, "One\n\nTwo")
	p.action("ringing", "callId", c.ID)
	p.send("callAction", map[string]any{"action": "snooze", "minutes": 7, "callId": c.ID}, 400)
	p.action("snooze", "minutes", 10, "callId", c.ID)
	next := p.action("claim", "busy", false).Call
	eq(t, next.Session, "codex:other")
	p.action("ringing", "callId", next.ID)
	missed := p.action("missed", "callId", next.ID)
	eq(t, missed.Items[0].State, "missed")
	h.at(4 * time.Minute)
	windowTurn(t, h, "r", "More")
	p.action("seen", "itemIds", []string{c.ItemIDs[0]})
	p.conn.CloseNow()
	h.restart()
	h.at(9 * time.Minute)
	p, _ = dialPhone(t, h, "phone", false)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	p.action("presence", "busy", true)
	h.at(11 * time.Minute)
	ready := p.action("presence", "busy", true)
	eq(t, ready.Items[1].State, "queued")
	eq(t, ready.Busy, true)
	p.action("presence", "busy", false)
	retried := p.action("claim", "busy", false).Call
	eq(t, retried.Text, "Two")
	eq(t, retried.ItemIDs[0], c.ItemIDs[1])
	p.action("missed", "callId", retried.ID)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
}

func TestCallSources(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	root := windowTurn(t, h, "r", "Processing")
	p, _ := dialPhone(t, h, "phone", false)
	h.meeting("m1", map[string]string{"codex:r": "active"})
	for i := 0; i < 2; i++ {
		h.postInMeeting("m1", "codex:s", "meeting")
		out := h.openHook("codex", texts0BackgroundWait(), "r").wait(t)
		h.wokenText("r", out)
		h.hook("codex", "Stop", "r", said("meeting response"))
		v := p.action("offer", "reason", "blocked", "turnId", lastCallTurn(t, h, "codex:r"))
		eq(t, len(v.Items), 0)
	}
	h.exec("INSERT INTO agent_notices(session_id,text,created_at) VALUES('codex:r','background done','x')")
	out := h.openHook("codex", texts0BackgroundWait(), "r").wait(t)
	h.wokenText("r", out)
	h.hook("codex", "Stop", "r", said("Background result"))
	bg := lastCallTurn(t, h, "codex:r")
	eq(t, len(p.action("offer", "reason", "completed", "turnId", bg).Items), 0)
	p.action("offer", "reason", "banner", "turnId", root)
	v := p.action("offer", "reason", "completed", "originTurnId", root, "turnId", bg)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].TurnID, root)
	eq(t, v.Items[0].State, "banner")
}

func TestCallLease(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	p, _ := dialPhone(t, h, "p", false)
	h.hook("codex", "UserPromptSubmit", "worker")
	callUser(t, h, "codex", "worker", map[string]any{"question": "Which?", "options": []string{"Yes"}}, "calling")
	eq(t, p.send("", nil, 0).Items[0].State, "queued")
	first := p.action("claim", "busy", false).Call
	p.conn.CloseNow()
	h.restart()
	h.at(31 * time.Second)
	p, v := dialPhone(t, h, "p", false)
	eq(t, v.Items[0].State, "queued")
	second := p.action("claim", "busy", false).Call
	p.send("callAction", map[string]any{"action": "missed", "callId": first.ID}, 409)
	p.action("ringing", "callId", second.ID)
	h.at(92 * time.Second)
	eq(t, p.action("presence", "busy", false).Items[0].State, "missed")
}

func TestCallTitle(t *testing.T) {
	for _, tc := range []struct{ sessionTitle, want string }{
		{"", "Check worker"},
		{"Review", "Review"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			h := start(t)
			h.hook("codex", "SessionStart", "worker")
			h.hook("codex", "SessionStart", "owner", map[string]any{"title": tc.sessionTitle})
			report := dispatchForCall(t, h, "owner", "worker")
			h.hook("codex", "SessionEnd", "owner")
			report("blocked")
			p, v := dialPhone(t, h, "p", false)
			eq(t, v.Items[0].Title, tc.want)
			eq(t, p.action("claim", "busy", false).Call.Title, tc.want)
		})
	}
}

func TestCallBlocked(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	h.hook("codex", "SessionStart", "owner")
	report := dispatchForCall(t, h, "owner", "worker")
	p, v := dialPhone(t, h, "p", false)
	// The session that gave the task out is asked first.
	report("blocked")
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	report("accepted")
	h.hook("codex", "SessionEnd", "owner")
	report("blocked")
	v = p.send("", nil, 0)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].State, "queued")
	report("accepted")
	eq(t, len(p.send("", nil, 0).Items), 0)
	report("completed")
	eq(t, p.send("", nil, 0).Items[0].State, "banner")
}

func TestCallCancelled(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "owner")
	h.hook("codex", "SessionStart", "worker")
	report := dispatchForCall(t, h, "owner", "worker")
	h.hook("codex", "SessionEnd", "owner")
	report("blocked")
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 1)
	eq(t, h.codex("owner", "cancel_task", map[string]any{"taskId": v.Items[0].TaskID}).status, 200)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
}

func TestCallOwnerSummary(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "owner")
	h.hook("codex", "SessionStart", "worker")
	dispatchForCall(t, h, "owner", "worker")("completed")
	out := h.openHook("codex", texts0BackgroundWait(), "owner").wait(t)
	h.wokenText("owner", out)
	h.hook("codex", "Stop", "owner", said("Owner summary"))
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].Text, "Owner summary")
	v = p.action("offer", "reason", "completed", "turnId", lastCallTurn(t, h, "codex:owner"))
	eq(t, len(v.Items), 1)
}

func TestCallAnsweredLease(t *testing.T) {
	h := start(t)
	id := windowTurn(t, h, "s", "Decision?")
	p, _ := dialPhone(t, h, "p", false)
	p.action("offer", "turnId", id, "reason", "blocked")
	h.exec("UPDATE call_items SET state='queued'")
	c := p.action("claim", "busy", false).Call
	p.action("answered", "callId", c.ID)
	p.conn.CloseNow()
	h.restart()
	h.at(2 * time.Minute)
	p, view := dialPhone(t, h, "p", false)
	eq(t, view.Busy, false)
	// The line broke before the phone could say what the user has heard.
	eq(t, len(view.Items), 1)
	eq(t, view.Items[0].State, "banner")
	eq(t, view.Items[0].Rung, true)
	h.at(time.Hour)
	p.send("callAction", noClaim, 409)
}

func TestCallTimer(t *testing.T) {
	h := start(t)
	prompt(h, "codex", "s", "Please work")
	callUser(t, h, "codex", "s", map[string]any{"question": "Which?", "options": []string{"Yes"}}, "calling")
	p, v := dialPhone(t, h, "p", false)
	eq(t, v.Items[0].State, "waiting")
	h.at(5*time.Minute - 150*time.Millisecond)
	p.action("presence", "busy", false)
	h.at(5 * time.Minute)
	eq(t, p.send("", nil, 0).Items[0].State, "queued")
}
