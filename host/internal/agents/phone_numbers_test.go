package agents

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

const (
	oneNumber   = "10000001"
	otherNumber = "20000002"
)

// twoPhones connects two phones, each of which speaks as a session of its own: one as x, other as y.
func twoPhones(t *testing.T, h *harness) (one, other *testPhone) {
	t.Helper()
	h.hook(direct, "SessionStart", "x")
	h.hook(direct, "SessionStart", "y")
	return dialNumber(t, h, "one", oneNumber, nil), dialNumber(t, h, "other", otherNumber, nil)
}

// setPrimary sends the choice that the user made with what the phone shows now.
func (p *testPhone) setPrimary(primary bool, status int) {
	p.t.Helper()
	p.request("primaryPhone", map[string]any{"primary": primary, "revision": p.primary.Revision}, status)
}

func (p *testPhone) away(h *harness) {
	p.t.Helper()
	h.ag.mu.Lock()
	n := len(h.ag.events.devices)
	h.ag.mu.Unlock()
	p.conn.CloseNow()
	h.until("the phone has left", func() bool {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return len(h.ag.events.devices) < n
	})
}

func (p *testPhone) claims(id string, status int) {
	p.t.Helper()
	p.request("callAction", map[string]any{"action": "claim", "eventIds": []string{id}}, status)
}

// tool lets a session get what has been sent to it in the middle of its turn.
func tool(h *harness, id string) {
	h.t.Helper()
	h.hook("claude", "PostToolUse", id, map[string]any{"tool_name": "Read", "tool_use_id": "t"})
}

// A question about the work of a phone is for that phone alone.
func TestQuestionGoesToThePhoneOfTheWork(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	prompt(h, "claude", "a", "Work")
	say(other, "y", "claude:a")
	tool(h, "a")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	eq(t, one.texts(), "")
	e := other.only()
	one.request("eventState", map[string]any{"eventId": e.ID, "state": "seen"}, 410)
	one.request("snooze", map[string]any{"eventId": e.ID, "minutes": 5}, 410)
	one.claims(e.ID, 409)
	other.state(e.ID, "received")
	other.act(200, "ringing", "callId", other.claim(200).ID)
	// Words typed while it is open are about it: asked again, it stays there.
	prompt(h, "claude", "a", "What do you mean?")
	callUser(t, h, "claude", "a", again("A, clearer?"), "sent")
	eq(t, other.only().Text, "A, clearer?")
	eq(t, one.texts(), "")
}

// Each phone is called about its own work, though one session has both, also after a restart of the host.
func TestWorkOfTwoPhones(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	prompt(h, "claude", "a", "Work")
	say(one, "x", "claude:a")
	tool(h, "a")
	callUser(t, h, "claude", "a", whenDone, "registered")
	callUser(t, h, "claude", "a", ask("Go?"), "sent")
	eq(t, one.only().Text, "Go?")
	eq(t, h.claude("a", "read", map[string]any{}).status, 200)
	say(other, "y", "claude:a")
	h.hook("claude", "Stop", "a", finished("Waiting"))
	callUser(t, h, "claude", "a", ask("Go?"), "sent")
	callUser(t, h, "claude", "a", whenDone, "registered")
	eq(t, other.only().Text, "Go?")
	eq(t, one.texts(), "")
	h.exec("UPDATE user_events SET asked=4,gone='answered'")
	h.restart()
	one, other = dialNumber(t, h, "one", oneNumber, nil), dialNumber(t, h, "other", otherNumber, nil)
	woken(h, "a")
	eq(t, h.claude("a", "read", map[string]any{}).status, 200)
	h.hook("claude", "Stop", "a", finished("All done"))
	a, b := one.only(), other.only()
	eq(t, a.Type+a.Text, workDoneEvent+"All done")
	eq(t, b.Type+b.Text, workDoneEvent+"All done")
	eq(t, a.ID != b.ID, true)
	other.claims(a.ID, 409)
	one.claims(a.ID, 200)
}

// Messages of two phones that wait together reach the session one phone at a time, so that each is called about its
// own work. That the session asks for a call twice says nothing about which.
func TestMessagesOfTwoPhonesTogether(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	prompt(h, "claude", "a", "Work")
	// The end of a turn that a held Stop continued.
	ends := func(text string) map[string]any {
		end := finished(text)
		end["stop_hook_active"] = true
		return end
	}
	tell := func(p *testPhone, id, text string) {
		t.Helper()
		p.request("call", map[string]any{"tool": "send", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": id},
			"args": map[string]any{"to": "claude:a", "text": text, "replyInWindow": true, "requestId": text}}, 200)
	}
	tell(one, "x", "First work")
	tell(other, "y", "Other work")
	reason, _ := h.hook("claude", "Stop", "a", finished("Worked"))["reason"].(string)
	contains(t, reason, "First work")
	eq(t, strings.Contains(reason, "Other work"), false)
	r := h.claude("a", "read", map[string]any{})
	eq(t, len(r.result["messages"].([]any)), 0)
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", ends("First done"))
	eq(t, one.only().Text, "First done")
	eq(t, other.texts(), "")
	wake, _ := h.openHook("claude", texts0BackgroundWait(), "a").wait(t)["wake"].(string)
	contains(t, wake, "Other work")
	woken(h, "a")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", ends("Other done"))
	eq(t, other.only().Text, "Other done")
	eq(t, one.only().Text, "First done")
}

// The same when one turn follows the other in any other way: each phone hears the end of its own work, also when what
// is still open belongs to the other.
func TestWorkOfTwoPhonesInTurn(t *testing.T) {
	for _, initial := range []string{"wake", "held"} {
		t.Run(initial, func(t *testing.T) {
			h := start(t)
			one, other := twoPhones(t, h)
			h.hook("codex", "SessionStart", "w")
			prompt(h, "claude", "s", "Hi")
			if initial == "wake" {
				h.hook("claude", "Stop", "s", finished("Hello"))
			}
			for _, p := range []struct {
				phone    *testPhone
				id, text string
			}{{one, "x", "First work"}, {other, "y", "Other work"}} {
				p.phone.request("call", map[string]any{"tool": "send", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": p.id},
					"args": map[string]any{"to": "claude:s", "text": p.text, "requestId": p.id, "replyInWindow": true}}, 200)
			}
			wake := func() string {
				s, _ := h.openHook("claude", texts0BackgroundWait(), "s").wait(t)["wake"].(string)
				woken(h, "s")
				return s
			}
			end := func(text string, active bool) string {
				input := finished(text)
				input["stop_hook_active"] = active
				s, _ := h.hook("claude", "Stop", "s", input)["reason"].(string)
				return s
			}
			first := ""
			if initial == "held" {
				first = end("Before", false)
			} else {
				first = wake()
			}
			contains(t, first, "First work")
			callUser(t, h, "claude", "s", whenDone, "registered")
			next := end("First done", initial == "held")
			if next == "" {
				next = wake()
			}
			contains(t, next, "Other work")
			eq(t, one.only().Text, "First done")
			callUser(t, h, "claude", "s", whenDone, "registered")
			r := h.claude("s", "assign_task", map[string]any{"to": "codex:w", "brief": "Do it"})
			eq(t, r.status, 200)
			end("Handed out", true)
			eq(t, other.texts(), "")
			say(one, "x", "claude:s")
			contains(t, wake(), "Hello")
			callUser(t, h, "claude", "s", whenDone, "registered")
			end("Second done", true)
			eq(t, one.texts(), "Second done")
			eq(t, other.texts(), "")
			eq(t, h.codex("w", "report_task", map[string]any{"taskId": r.result["taskId"], "dispatchId": r.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "Done"}).status, 200)
			wake()
			end("Other done", true)
			eq(t, other.only().Text, "Other done")
			eq(t, one.texts(), "Second done")
		})
	}
}

// The user answers on one phone what the session asked on the other: the call that the other wanted still comes.
func TestAnswerOnTheOtherPhone(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	prompt(h, "claude", "a", "Work")
	say(one, "x", "claude:a")
	tool(h, "a")
	eq(t, h.claude("a", "read", map[string]any{}).status, 200)
	callUser(t, h, "claude", "a", whenDone, "registered")
	callUser(t, h, "claude", "a", ask("Go?"), "sent")
	id := one.only().ID
	other.request("call", map[string]any{"tool": "send", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": "y"},
		"args": map[string]any{"to": "claude:a", "text": "Yes", "replyInWindow": true, "requestId": "r"}}, 200)
	eq(t, one.texts(), "")
	h.hook("claude", "Stop", "a", finished("Go?"))
	h.hook("claude", "Stop", "a", finished("Going"))
	h.exec("UPDATE user_events SET asked=4 WHERE id=?", id)
	h.hook("claude", "Stop", "a", stopActive)
	eq(t, one.only().Type, workDoneEvent)
	eq(t, other.texts(), "")
}

// A computer and its primary phone are one place: nothing waits for the end of the turn.
func TestPrimaryPhoneWithAComputer(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	one.sync().setPrimary(true, 200)
	prompt(h, "claude", "a", "Work")
	say(one, "x", "claude:a")
	say(other, "y", "claude:a")
	eq(t, len(h.claude("a", "read", map[string]any{}).result["messages"].([]any)), 1)
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	eq(t, one.only().Text, "A?")
	eq(t, other.texts(), "")
}

// The report of a task brings the session back to the work of the phone that the task is for.
func TestReportReturnsToThePhoneOfTheTask(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	h.hook("codex", "SessionStart", "w")
	prompt(h, "codex", "lead", "Work")
	get := func() {
		h.hook("codex", "PostToolUse", "lead", map[string]any{"tool_name": "Read", "tool_use_id": "t"})
	}
	say(one, "x", "codex:lead")
	get()
	report := dispatchForCall(t, h, "lead", "w")
	eq(t, h.codex("lead", "read", map[string]any{}).status, 200)
	say(other, "y", "codex:lead")
	// The next turn is about the other phone, and the report waits for its end.
	next := func() {
		h.hook("codex", "Stop", "lead", said("Next"))
		eq(t, len(h.codex("lead", "read", map[string]any{}).result["messages"].([]any)), 1)
	}
	next()
	report("blocked")
	eq(t, len(h.codex("lead", "read", map[string]any{}).result["messages"].([]any)), 0)
	callUser(t, h, "codex", "lead", ask("Other?"), "sent")
	eq(t, other.only().Text, "Other?")
	eq(t, one.texts(), "")
	h.exec("UPDATE user_events SET asked=4,gone='answered'")
	next()
	callUser(t, h, "codex", "lead", ask("Which?"), "sent")
	eq(t, one.only().Text, "Which?")
	eq(t, other.texts(), "")
}

// The result of a task that a phone gave out goes to that phone, also when it left the task at the relay.
func TestTaskOfAPhone(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	h.hook("codex", "SessionStart", "w")
	assign := map[string]any{"to": "codex:w", "brief": "Do it"}
	other.request("call", map[string]any{"tool": "peers", "instanceId": "i", "caller": map[string]any{"client": direct, "sessionId": "y"}, "args": map[string]any{}}, 200)
	other.away(h)
	r := h.direct("y", "assign_task", assign)
	eq(t, r.status, 200)
	eq(t, h.codex("w", "report_task", map[string]any{"taskId": r.result["taskId"], "dispatchId": r.result["dispatchId"], "expectedRevision": 0, "status": "completed", "report": "Done"}).status, 200)
	eq(t, one.texts(), "")
	eq(t, dialNumber(t, h, "other", otherNumber, nil).only().Text, "Done")
}

// Work from a computer goes to the primary phone, which the user can change, and never to another while it is away.
func TestPrimaryPhone(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	eq(t, one.primary.Primary, false)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", ask("A?"), "sent")
	// Without one it is for any phone.
	eq(t, one.texts(), "A?")
	eq(t, other.texts(), "A?")
	one.request("primaryPhone", true, 400)
	one.request("primaryPhone", map[string]any{"primary": true}, 400)
	one.sync().setPrimary(true, 200)
	eq(t, one.sync().primary.Primary, true)
	eq(t, other.texts(), "")
	id := one.only().ID
	other.claims(id, 409)
	one.act(200, "ringing", "callId", one.claim(200).ID)
	// The next one goes on where the last one rang.
	other.sync().setPrimary(true, 200)
	eq(t, one.texts(), "")
	eq(t, one.primary.Primary, false)
	eq(t, one.call == nil, true)
	eq(t, other.sync().primary.Primary, true)
	other.claims(id, 200)
	other.away(h)
	h.restart()
	one = dialNumber(t, h, "one", oneNumber, nil)
	eq(t, one.texts(), "")
	prompt(h, "claude", "b", "Fix it and call me")
	r := h.claude("b", "call_user", ask("B?"))
	contains(t, r.result["note"].(string), testContract.Hook.Texts.CallNoPhone)
	other = dialNumber(t, h, "other", otherNumber, nil)
	eq(t, other.primary.Primary, true)
	eq(t, other.texts(), "A?|B?")
	other.sync().setPrimary(false, 200)
	eq(t, one.texts(), "A?|B?")
}

// A choice that waited on a phone does not take the primary phone back from the one chosen since.
func TestLatePrimaryChoice(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	late := *one
	one.setPrimary(true, 200)
	eq(t, one.sync().primary, primaryState{true, 1})
	// Sent again because its answer was lost, it is carried out.
	late.setPrimary(true, 200)
	eq(t, other.sync().primary, primaryState{false, 1})
	before := one.primary
	other.setPrimary(true, 200)
	h.restart()
	one, other = dialNumber(t, h, "one", oneNumber, nil), dialNumber(t, h, "other", otherNumber, nil)
	now := one.primary
	one.primary = before
	one.setPrimary(true, 409)
	one.primary = now
	eq(t, other.sync().primary, primaryState{true, 2})
	eq(t, one.sync().primary, primaryState{false, 2})
	one.setPrimary(true, 200)
	eq(t, other.sync().primary, primaryState{false, 3})
}

func TestWorkDoneOfAComputer(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	other.sync().setPrimary(true, 200)
	prompt(h, "claude", "a", "Fix it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("All fixed"))
	eq(t, other.only().Text, "All fixed")
	eq(t, one.texts(), "")
}

// The primary phone is called once about work that it and a computer gave.
func TestOneCallForThePrimaryPhone(t *testing.T) {
	h := start(t)
	one, other := twoPhones(t, h)
	one.sync().setPrimary(true, 200)
	prompt(h, "claude", "a", "Fix it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	say(one, "x", "claude:a")
	tool(h, "a")
	callUser(t, h, "claude", "a", whenDone, "registered")
	eq(t, h.claude("a", "read", map[string]any{}).status, 200)
	h.hook("claude", "Stop", "a", finished("All fixed"))
	eq(t, one.only().Text, "All fixed")
	eq(t, other.texts(), "")
}

func TestPhoneNumbers(t *testing.T) {
	h := start(t)
	dialNumber(t, h, "one", oneNumber, nil)
	// A program that does not know of numbers does not lose the one it has.
	dialPhone(t, h, "one", nil)
	conn, _, err := websocket.Dial(t.Context(), strings.Replace(h.srv.URL, "http", "ws", 1)+"/api/link", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	p := &testPhone{t: t, conn: conn}
	watch := func(number any, status int) json.RawMessage {
		t.Helper()
		return p.request("watchEvents", map[string]any{"deviceId": "new", "number": number, "phone": map[string]any{"dnd": false, "busy": false}, "limits": map[string]any{}}, status)
	}
	for _, number := range []any{"", "1234567", "01234567", "123456789", 12345678} {
		watch(number, 400)
	}
	var body struct{ Reason string }
	if err := json.Unmarshal(watch(oneNumber, 409), &body); err != nil {
		t.Fatal(err)
	}
	eq(t, body.Reason, "number_taken")
	watch(otherNumber, 200)
	prompt(h, "claude", "a", "Work")
	if r := h.claude("a", "call_user", map[string]any{"question": "A?", "confirm": true, "number": oneNumber}); r.status == 200 {
		t.Errorf("a session gave a number: %v", r.result)
	}
}
