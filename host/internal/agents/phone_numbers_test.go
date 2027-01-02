package agents

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	oneNumber   = "10000001"
	otherNumber = "20000002"
)

func askOn(number, text string) map[string]any {
	return map[string]any{"question": text, "confirm": true, "number": number}
}

// Only the phone with the number gets the question, can ring for it and can say what became of it.
func TestQuestionToANumber(t *testing.T) {
	h := start(t)
	limits := map[string]any{"question": 10}
	one, other := dialNumber(t, h, "one", oneNumber, limits), dialNumber(t, h, "other", otherNumber, limits)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", askOn(otherNumber, "A?"), "sent")
	eq(t, one.texts(), "")
	e := other.only()
	one.request("eventState", map[string]any{"eventId": e.ID, "state": "seen"}, 410)
	one.request("snooze", map[string]any{"eventId": e.ID, "minutes": 5}, 410)
	one.request("callAction", map[string]any{"action": "claim", "eventIds": []string{e.ID}}, 409)
	other.state(e.ID, "received")
	h.at(10 * time.Minute)
	eq(t, len(one.sync().repeated), 0)
	eq(t, len(other.sync().repeated), 1)
	other.act(200, "ringing", "callId", other.claim(200).ID)
	// What is for no number comes to both.
	prompt(h, "claude", "b", "Work")
	callUser(t, h, "claude", "b", ask("B?"), "sent")
	eq(t, one.texts(), "B?")
	eq(t, other.texts(), "A?|B?")
}

// The phone is away: no other one gets the question, also after a restart, until it is back.
func TestNumberOfAPhoneThatIsAway(t *testing.T) {
	h := start(t)
	one := dialNumber(t, h, "one", oneNumber, nil)
	dialNumber(t, h, "other", otherNumber, nil).conn.CloseNow()
	h.until("the phone has left", func() bool {
		h.ag.mu.Lock()
		defer h.ag.mu.Unlock()
		return len(h.ag.events.devices) == 1
	})
	prompt(h, "claude", "a", "Work")
	r := h.claude("a", "call_user", askOn(otherNumber, "A?"))
	contains(t, r.result["note"].(string), testContract.Hook.Texts.CallNoPhone)
	eq(t, one.texts(), "")
	h.restart()
	one = dialNumber(t, h, "one", oneNumber, nil)
	eq(t, one.texts(), "")
	other := dialNumber(t, h, "other", otherNumber, nil)
	eq(t, other.only().Text, "A?")
	// Asked again without a number, it stays with that phone.
	prompt(h, "claude", "a", "Not yet")
	callUser(t, h, "claude", "a", again("A, now?"), "sent")
	eq(t, other.only().Text, "A, now?")
	eq(t, one.texts(), "")
}

// With another number the question leaves the one phone, also while it rings, and comes anew to the other.
func TestQuestionGoesToAnotherNumber(t *testing.T) {
	h := start(t)
	one, other := dialNumber(t, h, "one", oneNumber, nil), dialNumber(t, h, "other", otherNumber, nil)
	prompt(h, "claude", "a", "Work")
	callUser(t, h, "claude", "a", askOn(oneNumber, "A?"), "sent")
	id := one.only().ID
	one.act(200, "ringing", "callId", one.claim(200).ID)
	callUser(t, h, "claude", "a", askOn(oneNumber, "A?"), "already_called")
	callUser(t, h, "claude", "a", askOn(otherNumber, "A?"), "sent")
	eq(t, one.texts(), "")
	eq(t, one.call == nil, true)
	eq(t, one.removed[id], goneTakenBack)
	eq(t, other.only().ID, id)
	other.claim(200)
}

func TestWorkDoneToANumber(t *testing.T) {
	h := start(t)
	dialNumber(t, h, "other", otherNumber, nil)
	prompt(h, "claude", "a", "Fix it and call my other phone")
	callUser(t, h, "claude", "a", map[string]any{"whenDone": true, "number": otherNumber}, "registered")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.restart()
	one, other := dialNumber(t, h, "one", oneNumber, nil), dialNumber(t, h, "other", otherNumber, nil)
	prompt(h, "claude", "a", "Go on")
	h.hook("claude", "Stop", "a", finished("All fixed"))
	e := other.only()
	eq(t, e.Type, workDoneEvent)
	eq(t, e.Text, "All fixed")
	eq(t, one.texts(), "")
	one.request("callAction", map[string]any{"action": "claim", "eventIds": []string{e.ID}}, 409)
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
	for _, args := range []map[string]any{askOn("30000003", "A?"), askOn("123", "A?"), {"whenDone": true, "number": "30000003"}, {"check": true, "number": oneNumber}, {"done": true, "number": oneNumber}} {
		if r := h.claude("a", "call_user", args); r.status == 200 {
			t.Errorf("%v: %v", args, r.result)
		}
	}
	eq(t, p.texts(), "")
}
