package agents

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"nexus/host/internal/store"
)

// testPhone keeps the list as the program of a phone does, from the first list and the changes.
type testPhone struct {
	t          *testing.T
	conn       *websocket.Conn
	busy, dnd  bool
	events     []event
	call       *activeCall
	atComputer bool
	primary    primaryState
	removed    map[string]string
	repeated   []string
	receipts   []string
}

type eventChange struct {
	Events, Upsert []event
	Removed        []struct{ ID, Reason string }
	Repeat         []string
	AtComputer     *bool
	PrimaryPhone   *primaryState
	Call           json.RawMessage
}

func dialPhone(t *testing.T, h *harness, id string, limits map[string]any) *testPhone {
	t.Helper()
	return dialNumber(t, h, id, "", limits)
}

// dialNumber connects the phone with a number, without one when it is "".
func dialNumber(t *testing.T, h *harness, id, number string, limits map[string]any) *testPhone {
	t.Helper()
	conn, _, err := websocket.Dial(t.Context(), strings.Replace(h.srv.URL, "http", "ws", 1)+"/api/link", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	conn.SetReadLimit(-1)
	p := &testPhone{t: t, conn: conn, removed: map[string]string{}}
	if limits == nil {
		limits = map[string]any{}
	}
	watch := map[string]any{"deviceId": id, "phone": map[string]any{"dnd": false, "busy": false}, "limits": limits}
	if number != "" {
		watch["number"] = number
	}
	body := p.request("watchEvents", watch, 200)
	var first eventChange
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatal(err)
	}
	first.Upsert = first.Events
	p.apply(first)
	return p
}

func (p *testPhone) apply(c eventChange) {
	for _, e := range c.Upsert {
		if i := slices.IndexFunc(p.events, func(x event) bool { return x.ID == e.ID }); i >= 0 {
			p.events[i] = e
		} else {
			p.events = append(p.events, e)
		}
		delete(p.removed, e.ID)
	}
	for _, r := range c.Removed {
		p.events = slices.DeleteFunc(p.events, func(e event) bool { return e.ID == r.ID })
		p.removed[r.ID] = r.Reason
	}
	p.repeated = append(p.repeated, c.Repeat...)
	if c.AtComputer != nil {
		p.atComputer = *c.AtComputer
	}
	if c.PrimaryPhone != nil {
		p.primary = *c.PrimaryPhone
	}
	if c.Call != nil {
		p.call = nil
		if err := json.Unmarshal(c.Call, &p.call); err != nil {
			p.t.Fatal(err)
		}
	}
}

// request sends one request, and applies the changes that come before its answer.
func (p *testPhone) request(key string, args any, status int) json.RawMessage {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.t.Context(), 3*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, p.conn, map[string]any{"id": 1, key: args}); err != nil {
		p.t.Fatal(err)
	}
	for {
		var frame struct {
			Status     int
			Body       json.RawMessage
			EventDelta *eventChange
			Receipt    *struct{ MessageID, State string }
		}
		if err := wsjson.Read(ctx, p.conn, &frame); err != nil {
			p.t.Fatal(err)
		}
		switch {
		case frame.EventDelta != nil:
			p.apply(*frame.EventDelta)
		case frame.Receipt != nil:
			p.receipts = append(p.receipts, frame.Receipt.State)
		case frame.Status != 0:
			if frame.Status != status {
				p.t.Fatalf("%s: got %d, want %d: %s", key, frame.Status, status, frame.Body)
			}
			return frame.Body
		}
	}
}

// sync takes in all that the host has sent, also what time alone has changed.
func (p *testPhone) sync() *testPhone {
	p.t.Helper()
	for range 2 {
		p.request("phoneState", map[string]any{"dnd": p.dnd, "busy": p.busy}, 200)
	}
	return p
}

func (p *testPhone) texts() string {
	p.t.Helper()
	var texts []string
	for _, e := range p.sync().events {
		texts = append(texts, e.Text)
	}
	return strings.Join(texts, "|")
}

// only is the one event in the list.
func (p *testPhone) only() event {
	p.t.Helper()
	p.sync()
	if len(p.events) != 1 {
		p.t.Fatalf("got %d events, want 1: %+v", len(p.events), p.events)
	}
	return p.events[0]
}

// waitFor syncs until the list has n events, which a request on another connection brings.
func (p *testPhone) waitFor(n int) *testPhone {
	p.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(p.sync().events) != n {
		if time.Now().After(deadline) {
			p.t.Fatalf("got %d events, want %d", len(p.events), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return p
}

// claim asks to ring for all that is in the list.
func (p *testPhone) claim(status int) *activeCall {
	p.t.Helper()
	ids := []string{"none"}
	for _, e := range p.sync().events {
		ids = append(ids, e.ID)
	}
	return p.act(status, "claim", "eventIds", ids)
}

// refused is the reason for which a claim is refused.
func (p *testPhone) refused() string {
	p.t.Helper()
	ids := []string{"none"}
	for _, e := range p.sync().events {
		ids = append(ids, e.ID)
	}
	var body struct{ Reason string }
	if err := json.Unmarshal(p.request("callAction", map[string]any{"action": "claim", "eventIds": ids}, 409), &body); err != nil {
		p.t.Fatal(err)
	}
	return body.Reason
}

func (p *testPhone) act(status int, action string, params ...any) *activeCall {
	p.t.Helper()
	args := map[string]any{"action": action}
	for i := 0; i < len(params); i += 2 {
		args[params[i].(string)] = params[i+1]
	}
	var body struct{ Call *activeCall }
	if err := json.Unmarshal(p.request("callAction", args, status), &body); err != nil {
		p.t.Fatal(err)
	}
	return body.Call
}

func (p *testPhone) state(id, state string) {
	p.t.Helper()
	p.request("eventState", map[string]any{"eventId": id, "state": state}, 200)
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

func lastCallTurn(t *testing.T, h *harness, s string) string {
	t.Helper()
	var id string
	if err := h.st.DB.QueryRow("SELECT turn_id FROM session_turns WHERE session_id=?", s).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// notices are what the host told a session, oldest first.
func (h *harness) notices(session string) string {
	h.t.Helper()
	var all string
	if err := h.st.DB.QueryRow("SELECT COALESCE(group_concat(text,'|'),'') FROM (SELECT text FROM agent_notices WHERE session_id=? ORDER BY id)", session).Scan(&all); err != nil {
		h.t.Fatal(err)
	}
	return all
}

func TestEventOfFinishedTasks(t *testing.T) {
	h := start(t)
	for _, id := range []string{"lead", "a", "b", "child"} {
		h.hook("codex", "SessionStart", id)
	}
	h.hook("codex", "UserPromptSubmit", "lead", map[string]any{"user_prompt": "Check both"})
	one, two := dispatchForCall(t, h, "lead", "a"), dispatchForCall(t, h, "lead", "b")
	one("accepted")
	dispatchForCall(t, h, "a", "child")("completed")
	one("completed")
	eq(t, dialPhone(t, h, "phone", nil).texts(), "")
	two("failed")
	h.at(6 * time.Minute)
	h.restart()
	p := dialPhone(t, h, "phone", nil)
	e := p.only()
	eq(t, e.Type, taskEvent)
	eq(t, e.Session, "codex:lead")
	eq(t, e.Status, "failed")
	eq(t, e.Text, "a completed\n\nb failed")
	eq(t, len(e.TaskIDs), 2)
	eq(t, e.Open, false)
	p.state(e.ID, "seen")
	eq(t, p.texts(), "")
	eq(t, p.removed[e.ID], goneSeen)
}

// Only one phone rings, and none while one is busy.
func TestOnePhoneRings(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p, other := dialPhone(t, h, "phone", nil), dialPhone(t, h, "other", nil)
	p.busy = true
	p.sync()
	eq(t, other.refused(), "line")
	p.busy = false
	call := p.claim(200)
	eq(t, call.DeviceID, "phone")
	eq(t, other.sync().call.ID, call.ID)
	eq(t, other.refused(), "line")
	other.act(409, "missed", "callId", call.ID)
	p.act(200, "ringing", "callId", call.ID)
	p.act(200, "return", "callId", call.ID)
	eq(t, other.refused(), "line")
	call = p.claim(200)
	p.act(200, "ringing", "callId", call.ID)
	eq(t, other.sync().events[0].Last.State, "ringing")
	p.act(200, "answered", "callId", call.ID)
	p.act(200, "ended", "callId", call.ID)
	eq(t, other.sync().call == nil, true)
	eq(t, other.refused(), "taken")
	// Heard is not answered.
	eq(t, p.only().Open && p.only().Seen, true)
}

func TestCallLease(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p := dialPhone(t, h, "p", nil)
	first := p.claim(200)
	p.conn.CloseNow()
	h.restart()
	h.at(31 * time.Second)
	p = dialPhone(t, h, "p", nil)
	second := p.claim(200)
	p.act(409, "missed", "callId", first.ID)
	p.act(200, "ringing", "callId", second.ID)
	h.at(92 * time.Second)
	eq(t, p.only().Last.State, "missed")
	eq(t, p.refused(), "taken")
}

// The line broke before the phone could say what the user has heard.
func TestAnsweredCallLosesItsLink(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Done"))
	p := dialPhone(t, h, "p", nil)
	c := p.claim(200)
	p.act(200, "answered", "callId", c.ID)
	h.at(time.Hour)
	p.conn.CloseNow()
	h.restart()
	// The same phone goes on with it after a restart of the host.
	p = dialPhone(t, h, "p", nil)
	eq(t, p.call.ID, c.ID)
	p.conn.CloseNow()
	h.restart()
	h.at(time.Hour + 2*time.Minute)
	p = dialPhone(t, h, "other", nil)
	eq(t, p.call == nil, true)
	eq(t, p.only().Seen, false)
	eq(t, p.refused(), "taken")
}

func TestBlockedTaskAsksItsOwnerFirst(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	h.hook("codex", "SessionStart", "owner")
	report := dispatchForCall(t, h, "owner", "worker")
	p := dialPhone(t, h, "p", nil)
	report("blocked")
	eq(t, p.texts(), "")
	report("accepted")
	h.hook("codex", "SessionEnd", "owner")
	report("blocked")
	e := p.only()
	eq(t, e.Open, true)
	eq(t, e.Status, "blocked")
	p.state(e.ID, "seen")
	eq(t, p.only().Seen, true)
	p.act(200, "ringing", "callId", p.claim(200).ID)
	report("accepted")
	eq(t, p.texts(), "")
	eq(t, p.call == nil, true)
	eq(t, p.removed[e.ID], goneTakenBack)
	report("completed")
	eq(t, p.only().ID, e.ID)
	eq(t, p.only().Open, false)
}

func TestCancelledBlockedTask(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "owner")
	h.hook("codex", "SessionStart", "worker")
	report := dispatchForCall(t, h, "owner", "worker")
	h.hook("codex", "SessionEnd", "owner")
	report("blocked")
	p := dialPhone(t, h, "p", nil)
	eq(t, h.codex("owner", "cancel_task", map[string]any{"taskId": p.only().TaskIDs[0]}).status, 200)
	eq(t, p.texts(), "")
}

func TestEventTakesTheOwnersSummary(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "owner")
	h.hook("codex", "SessionStart", "worker")
	dispatchForCall(t, h, "owner", "worker")("completed")
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Owner summary"))
	eq(t, dialPhone(t, h, "p", nil).texts(), "Owner summary")
}

// The host is the alarm clock of each phone: it names the event again, once, on that phone alone.
func TestRepeats(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p, other := dialPhone(t, h, "p", map[string]any{"question": 10, "missed": 5}), dialPhone(t, h, "other", nil)
	id := p.only().ID
	p.state(id, "received")
	c := p.claim(200)
	p.act(200, "ringing", "callId", c.ID)
	p.act(200, "missed", "callId", c.ID)
	eq(t, p.refused(), "taken")
	repeated := func(at time.Duration, want int) {
		t.Helper()
		h.at(at)
		eq(t, len(p.sync().repeated), want)
		eq(t, len(other.sync().repeated), 0)
	}
	repeated(4*time.Minute, 0)
	repeated(5*time.Minute, 1)
	// It may ring again.
	c = p.claim(200)
	p.act(200, "declined", "callId", c.ID)
	repeated(9*time.Minute, 1)
	repeated(10*time.Minute, 2)
	repeated(40*time.Minute, 2)
	p.request("snooze", map[string]any{"eventId": id, "minutes": 7}, 400)
	p.request("snooze", map[string]any{"eventId": "none", "minutes": 10}, 410)
	p.request("snooze", map[string]any{"eventId": id, "minutes": 10}, 200)
	repeated(49*time.Minute, 2)
	p.conn.CloseNow()
	h.restart()
	h.at(50 * time.Minute)
	p, other = dialPhone(t, h, "p", map[string]any{"question": 10, "missed": 5}), dialPhone(t, h, "other", nil)
	repeated(50*time.Minute, 1)
}

// Later is no refusal: the phone stops, no other one rings, and the session is told nothing.
func TestLaterWhileRinging(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p, other := dialPhone(t, h, "p", nil), dialPhone(t, h, "other", nil)
	id := p.only().ID
	p.act(200, "ringing", "callId", p.claim(200).ID)
	p.request("snooze", map[string]any{"eventId": id, "minutes": 10}, 200)
	eq(t, p.sync().call == nil, true)
	eq(t, other.refused(), "taken")
	eq(t, p.only().Open, true)
	eq(t, h.notices("claude:a"), "")
	h.at(10 * time.Minute)
	eq(t, len(p.sync().repeated), 1)
	eq(t, len(other.sync().repeated), 0)
	p.claim(200)
}

// What a phone did not report as received comes again to it.
func TestRepeatOfWhatWasNotReceived(t *testing.T) {
	h := start(t)
	p, got := dialPhone(t, h, "p", map[string]any{"missed": 5}), dialPhone(t, h, "got", map[string]any{"missed": 5})
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	got.state(got.only().ID, "received")
	p.sync()
	h.at(5 * time.Minute)
	eq(t, len(p.sync().repeated), 1)
	eq(t, len(got.sync().repeated), 0)
}

func TestInvalidEventRequests(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	p.request("limits", map[string]any{"question": 0}, 400)
	p.request("limits", map[string]any{"question": 1441}, 400)
	p.request("limits", map[string]any{"other": 5}, 400)
	p.request("limits", map[string]any{"question": 30}, 200)
	p.request("phoneState", map[string]any{"dnd": true}, 400)
	p.request("eventState", map[string]any{"eventId": "none", "state": "received"}, 410)
	p.request("eventState", map[string]any{"eventId": "none", "state": "rung"}, 400)
	p.request("watchEvents", map[string]any{"deviceId": "p"}, 400)
	p.act(400, "claim")
	p.act(400, "offer")
	p.act(409, "ringing", "callId", "none")
}

func TestAtComputer(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "x")
	p := dialPhone(t, h, "p", nil)
	eq(t, p.atComputer, false)
	prompt(h, "claude", "a", "Work")
	eq(t, p.sync().atComputer, true)
	h.at(10 * time.Minute)
	eq(t, p.sync().atComputer, false)
	prompt(h, "claude", "a", "Work")
	// A computer's own voice client is no phone in the user's hand, and neither is an open page.
	h.direct("x", "send", map[string]any{"to": "claude:a", "text": "Hello"})
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p.request("eventState", map[string]any{"eventId": p.only().ID, "state": "seen", "auto": true}, 200)
	eq(t, p.only().Seen && p.atComputer, true)
	p.state(p.only().ID, "seen")
	eq(t, p.sync().atComputer, false)
}

// What becomes of a question is told to its session. Only a call nobody took wakes it.
func TestCallResult(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	note := func(args map[string]any) map[string]any {
		t.Helper()
		r := h.claude("a", "call_user", args)
		eq(t, r.status, 200)
		return r.result
	}
	contains(t, note(ask("A?"))["note"].(string), testContract.Hook.Texts.CallNoPhone)
	h.hook("claude", "Stop", "a", finished("A?"))
	wait := h.openHook("claude", texts0BackgroundWait(), "a")
	h.at(29 * time.Second)
	p := dialPhone(t, h, "p", nil)
	eq(t, h.notices("claude:a"), "")
	h.at(30 * time.Second)
	id := p.only().ID
	contains(t, h.notices("claude:a"), "No phone of your user has received")
	// Not shown yet: it is as if it had been received in time.
	p.state(id, "received")
	eq(t, h.notices("claude:a"), "")
	p.state(id, "busy")
	contains(t, h.notices("claude:a"), "is in a call")
	p.dnd, p.busy = true, true
	p.sync()
	p.state(id, "missed")
	woke := wait.wait(t).str("wake")
	contains(t, woke, "did not take the call about this: A?")
	contains(t, woke, testContract.Hook.Texts.CallDnd)
	notContains(t, woke, "is in a call")
	eq(t, p.only().Last.State, "missed")
	again := note(ask("A?"))
	eq(t, again["status"], any("already_called"))
	eq(t, again["state"], any("missed"))
	eq(t, again["seen"], any(false))
	// Another phone may ring for it.
	p.busy = false
	p.sync()
	dialPhone(t, h, "other", nil).claim(200)
}

// What the user says makes the news of the call old.
func TestCallResultAfterTheAnswer(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	p := dialPhone(t, h, "p", nil)
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	c := p.claim(200)
	p.act(200, "declined", "callId", c.ID)
	contains(t, h.notices("claude:a"), "declined")
	prompt(h, "claude", "a", "Yes")
	eq(t, h.notices("claude:a"), "")
	callUser(t, h, "claude", "a", ask("B?"), "sent")
	p.state(p.only().ID, "busy")
	c = p.claim(200)
	p.act(200, "answered", "callId", c.ID)
	contains(t, h.notices("claude:a"), "took the call about this: B?")
	notContains(t, h.notices("claude:a"), "is in a call")
}

// A session can look up what has become of its words.
func TestSaidStates(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	check := func(want string) {
		t.Helper()
		r := h.claude("a", "call_user", map[string]any{"check": true})
		eq(t, r.status, 200)
		var got []string
		for _, s := range r.result["said"].([]any) {
			s := s.(map[string]any)
			line := s["text"].(string) + " " + s["state"].(string)
			if s["answered"].(bool) {
				line += " answered"
			}
			got = append(got, line)
		}
		eq(t, strings.Join(got, ","), want)
	}
	prompt(h, "claude", "a", "Work")
	check("")
	h.hook("claude", "Stop", "a", finished("One"))
	one := lastCallTurn(t, h, "claude:a")
	h.exec(`INSERT INTO module_data(module,key,value,updated_at) VALUES('nexus-attachments','meta/f',json_object('session','claude:a','filename','a.pdf','sentAt',?),'')`, store.Local(store.ISO(h.t0.Add(time.Minute))))
	check("a.pdf sent,One sent")
	p.state(one, "received")
	p.state("f", "received")
	p.state("f", "seen")
	p.state("f", "received")
	h.at(2 * time.Minute)
	prompt(h, "claude", "a", "Go on")
	check("a.pdf seen,One received answered")
	h.hook("claude", "Stop", "a", finished("Two"))
	check("Two sent,a.pdf seen,One received answered")
	eq(t, h.claude("a", "call_user", map[string]any{"check": true, "done": true}).status, 400)
	eq(t, p.texts(), "")
}

func TestReceipts(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "x")
	prompt(h, "claude", "a", "Work")
	p := dialPhone(t, h, "p", nil)
	say(p, "x", "claude:a")
	eq(t, strings.Join(p.sync().receipts, ","), "waiting")
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Read", "tool_use_id": "t"})
	eq(t, strings.Join(p.sync().receipts, ","), "waiting,taken")
}

func TestInterruptFromThePhone(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	p := dialPhone(t, h, "p", nil)
	stop := func(session string, status int) {
		t.Helper()
		p.request("interrupt", map[string]any{"session": session}, status)
	}
	stop("claude:none", 410)
	can := map[string]any{"can": map[string]any{"rescue": true}}
	h.pulses("a", 0, 0, can)
	stop("claude:a", 409)
	prompt(h, "claude", "a", "Work")
	stop("claude:a", 200)
	// A step that ends meanwhile does not save the turn.
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Read", "tool_use_id": "t"})
	actions := h.pulses("a", time.Second, time.Second, can)
	eq(t, len(actions), 1)
	eq(t, actions[0]["type"], any("interrupt"))
	// The turn is over before the monitor asks: the next one goes on.
	stop("claude:a", 200)
	h.hook("claude", "Stop", "a", finished("Done"))
	prompt(h, "claude", "a", "More")
	eq(t, len(h.pulses("a", 2*time.Second, 2*time.Second, can)), 0)
}

func TestDraftEvent(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "a")
	h.hook("codex", "SessionStart", "b")
	p := dialPhone(t, h, "p", nil)
	id := h.meetingTool("b", "start_meeting", map[string]any{"topic": "Names"})["meetingId"]
	h.meetingTool("a", "join_meeting", map[string]any{"meetingId": id, "seat": "user"})
	draft := func(text string) {
		t.Helper()
		h.meetingTool("b", "read_messages", map[string]any{"meetingId": id})
		h.meetingTool("b", "send_message", map[string]any{"meetingId": id, "message": text, "draft": true})
	}
	draft("Call it X")
	e := p.only()
	eq(t, e.Type, draftEvent)
	eq(t, e.Open, true)
	eq(t, e.Topic, "Names")
	eq(t, e.Seat, "codex:a")
	eq(t, any(e.MeetingID), id)
	draft("Call it Y")
	next := p.only()
	eq(t, next.Text, "Call it Y")
	eq(t, p.removed[e.ID], goneEnded)
	h.meetingTool("a", "read_messages", map[string]any{"meetingId": id})
	h.meetingTool("a", "stance", map[string]any{"meetingId": id, "messageId": next.DraftID, "stance": "endorse"})
	eq(t, p.texts(), "")
	eq(t, p.removed[next.ID], goneAnswered)
}

// A wake that the client has not confirmed can still be taken back: only then the session has the message.
func TestReceiptOfAWakeThatFailed(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook(direct, "SessionStart", "x")
	h.hook("claude", "SessionStart", "a")
	p := dialPhone(t, h, "p", nil)
	state := func() string {
		t.Helper()
		var body struct{ Requests []requestState }
		raw := p.request("requestState", map[string]any{"caller": map[string]any{"client": direct, "sessionId": "x"}, "requestIds": []string{"m"}}, 200)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		return body.Requests[0].State
	}
	wait := h.openHook("claude", texts0BackgroundWait(), "a")
	h.untilStatus("claude:a", "listening")
	p.request("call", map[string]any{"tool": "send", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": "x"},
		"args": map[string]any{"to": "claude:a", "text": "Hello", "requestId": "m"}}, 200)
	out := wait.wait(t)
	eq(t, state(), "waiting")
	h.hook("claude", testContract.Hook.WakeResultEvent, "a", wakeResult(out.str("dispatchId"), false))
	eq(t, state(), "waiting")
	eq(t, strings.Join(p.sync().receipts, ","), "")
	out = h.openHook("claude", texts0BackgroundWait(), "a").wait(t)
	h.hook("claude", testContract.Hook.WakeResultEvent, "a", wakeResult(out.str("dispatchId"), true))
	eq(t, strings.Join(p.sync().receipts, ","), "taken")
	eq(t, state(), "taken")
}

// The copies of a broadcast share its ID: what one session has does not count for another.
func TestStateOfABroadcastThatFailed(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook(direct, "SessionStart", "x")
	h.hook("claude", "SessionStart", "a")
	h.hook("claude", "SessionStart", "b")
	p := dialPhone(t, h, "p", nil)
	caller := map[string]any{"client": direct, "sessionId": "x"}
	states := func() string {
		t.Helper()
		var body struct{ Requests []requestState }
		if err := json.Unmarshal(p.request("requestState", map[string]any{"caller": caller, "requestIds": []string{"g"}}, 200), &body); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range body.Requests[0].Recipients {
			out = append(out, r.Session+" "+r.State)
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	a, b := h.openHook("claude", texts0BackgroundWait(), "a"), h.openHook("claude", texts0BackgroundWait(), "b")
	h.untilStatus("claude:a", "listening")
	h.untilStatus("claude:b", "listening")
	p.request("call", map[string]any{"tool": "broadcast", "instanceId": "i", "caller": caller, "args": map[string]any{"text": "All", "requestId": "g"}}, 200)
	toA, toB := a.wait(t), b.wait(t)
	eq(t, states(), "claude:a waiting,claude:b waiting")
	h.hook("claude", testContract.Hook.WakeResultEvent, "a", wakeResult(toA.str("dispatchId"), true))
	eq(t, states(), "claude:a taken,claude:b waiting")
	h.hook("claude", testContract.Hook.WakeResultEvent, "b", wakeResult(toB.str("dispatchId"), false))
	eq(t, states(), "claude:a taken,claude:b waiting")
}

// Put off on one phone, an event is put off on all of them.
func TestSnoozeHoldsForAllPhones(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p, other := dialPhone(t, h, "p", map[string]any{"question": 10}), dialPhone(t, h, "other", map[string]any{"question": 15})
	id := p.only().ID
	p.state(id, "received")
	other.state(other.only().ID, "received")
	h.at(10 * time.Minute)
	eq(t, len(p.sync().repeated), 1)
	p.act(200, "ringing", "callId", p.claim(200).ID)
	p.request("snooze", map[string]any{"eventId": id, "minutes": 30}, 200)
	h.at(15 * time.Minute)
	eq(t, len(other.sync().repeated), 0)
	eq(t, other.refused(), "taken")
	h.at(40 * time.Minute)
	eq(t, len(p.sync().repeated), 2)
	eq(t, len(other.sync().repeated), 1)
	other.claim(200)
}

// The time of a snooze can come while the call still goes on.
func TestSnoozeEndsDuringTheCall(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p := dialPhone(t, h, "p", nil)
	id := p.only().ID
	c := p.claim(200)
	p.act(200, "ringing", "callId", c.ID)
	p.act(200, "answered", "callId", c.ID)
	p.request("snooze", map[string]any{"eventId": id, "minutes": 5}, 200)
	h.at(6 * time.Minute)
	eq(t, len(p.sync().repeated), 0)
	p.act(200, "ended", "callId", c.ID, "eventIds", []string{})
	eq(t, len(p.sync().repeated), 1)
	p.claim(200)
}

// A repeat that the phone did not report as received comes again with its next link.
func TestRepeatLostWithTheLink(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	limits := map[string]any{"question": 10}
	p := dialPhone(t, h, "p", limits)
	id := p.only().ID
	p.state(id, "received")
	h.at(10 * time.Minute)
	h.ag.mu.Lock()
	h.ag.notifyEvents()
	h.ag.mu.Unlock()
	p.conn.CloseNow()
	p = dialPhone(t, h, "p", limits)
	eq(t, len(p.sync().repeated), 1)
	p.state(id, "received")
	p.conn.CloseNow()
	p = dialPhone(t, h, "p", limits)
	eq(t, len(p.sync().repeated), 0)
}

// What one phone puts off does not come to another that missed the repeat before.
func TestLostRepeatOfWhatIsPutOff(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	limits := map[string]any{"question": 10}
	p, other := dialPhone(t, h, "p", limits), dialPhone(t, h, "other", limits)
	id := p.only().ID
	p.state(id, "received")
	other.state(other.only().ID, "received")
	h.at(10 * time.Minute)
	eq(t, len(p.sync().repeated), 1)
	p.state(id, "received")
	other.conn.CloseNow()
	p.act(200, "ringing", "callId", p.claim(200).ID)
	p.request("snooze", map[string]any{"eventId": id, "minutes": 30}, 200)
	h.at(11 * time.Minute)
	eq(t, len(dialPhone(t, h, "other", limits).sync().repeated), 0)
}

// A computer that slept past the time of an answered call does not give it back to the phone.
func TestCallIsOverAfterSleep(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	p := dialPhone(t, h, "p", nil)
	c := p.claim(200)
	p.act(200, "ringing", "callId", c.ID)
	p.act(200, "answered", "callId", c.ID)
	p.conn.CloseNow()
	h.until("the phone has left", func() bool {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return len(h.ag.events.devices) == 0
	})
	h.at(92 * time.Second)
	eq(t, dialPhone(t, h, "p", nil).call == nil, true)
}
