package agents

import (
	"testing"
	"time"
)

var noClaim = map[string]any{"action": "claim", "busy": false}

func ask(text string) map[string]any {
	return map[string]any{"question": text, "options": []string{"Yes"}}
}
func again(text string) map[string]any { return map[string]any{"question": text, "again": true} }

// stopAsked ends the turn of a Claude session, which the host holds to ask about its question.
func stopAsked(t *testing.T, h *harness, id, said, question string) {
	t.Helper()
	reason := h.hook("claude", "Stop", id, finished(said)).str("reason")
	contains(t, reason, question)
	contains(t, reason, "again: true")
}

// stopHeld ends the turn the hold began; the client marks it.
func stopHeld(h *harness, id, said string) {
	h.t.Helper()
	in := finished(said)
	in["stop_hook_active"] = true
	h.hook("claude", "Stop", id, in)
}

// The user asks back shortly before the phone would ring, and later decides. The request for a call at
// the end stays through both.
func TestQuestionAskedAgain(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Tidy up and call me when done")
	callUser(t, h, "claude", "a", whenDone, "registered")
	callUser(t, h, "claude", "a", ask("Start with step 1?"), "calling")
	h.hook("claude", "Stop", "a", finished("Start with step 1?"))
	card := p.action("presence", "busy", false).Items[0]
	eq(t, card.Open, true)

	h.at(290 * time.Second)
	prompt(h, "claude", "a", "What is step 2?")
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	stopAsked(t, h, "a", "Step 2 tests it", "Start with step 1?")
	shown, events := lastCallTurn(t, h, "claude:a"), h.count("SELECT COUNT(*) FROM chat_events")
	callUser(t, h, "claude", "a", ask("Shall I start with step 1?"), "calling")
	stopHeld(h, "a", "Asked again")
	// Nobody is shown the turn in between, and it is not the end of the work.
	eq(t, lastCallTurn(t, h, "claude:a"), shown)
	eq(t, h.count("SELECT COUNT(*) FROM chat_events"), events)
	v := p.action("presence", "busy", false)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].ID, card.ID)
	eq(t, v.Items[0].TurnID, shown)
	eq(t, v.Items[0].State, "waiting")
	h.at(589 * time.Second)
	p.send("callAction", noClaim, 409)
	h.at(590 * time.Second)
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "Shall I start with step 1?")
	p.action("ringing", "callId", c.ID)
	p.action("answered", "callId", c.ID)
	v = p.action("ended", "callId", c.ID)
	eq(t, v.Items[0].State, "banner")
	eq(t, v.Items[0].Open && v.Items[0].Rung, true)

	prompt(h, "claude", "a", "1")
	stopAsked(t, h, "a", "All done", "Shall I start with step 1?")
	p.send("callAction", noClaim, 409)
	stopHeld(h, "a", "Yes")
	v = p.action("claim", "busy", false)
	eq(t, v.Call.Text, "All done")
	eq(t, len(v.Items), 1)
}

// What has rung stays in the list and is silent, also when it is asked again.
func TestQuestionRungStaysSilent(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	h.at(11 * time.Minute)
	callUser(t, h, "claude", "a", ask("Delete it?"), "calling")
	p.action("missed", "callId", p.action("claim", "busy", false).Call.ID)
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	prompt(h, "claude", "a", "Why?")
	// The session asks again by itself: the host has nothing to ask.
	callUser(t, h, "claude", "a", again("Delete it, as nobody reads it?"), "already_called")
	if out := h.hook("claude", "Stop", "a", finished("Nobody reads it")); out != nil {
		t.Fatalf("held: %v", out)
	}
	h.at(30 * time.Minute)
	v := p.action("presence", "busy", false)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].State, "banner")
	p.send("callAction", noClaim, 409)
}

func TestQuestionSeenIsNoAnswer(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", ask("Delete it?"), "calling")
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	id := p.action("presence", "busy", false).Items[0].ID
	v := p.action("seen", "itemIds", []string{id})
	eq(t, v.Items[0].Seen, true)
	h.at(5 * time.Minute)
	c := p.action("claim", "busy", false).Call
	v = p.action("missed", "callId", c.ID)
	v = p.action("seen", "itemIds", []string{id})
	eq(t, v.Items[0].Open, true)
	h.at(time.Hour)
	p.send("callAction", noClaim, 409)
	// A conversation the user throws away takes its question with it.
	h.hook("claude", "SessionEnd", "a", map[string]any{"reason": "clear"})
	eq(t, len(p.action("presence", "busy", false).Items), 0)
}

func TestQuestionKeepsSnooze(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	h.at(11 * time.Minute)
	callUser(t, h, "claude", "a", ask("Delete it?"), "calling")
	p.action("snooze", "callId", p.action("claim", "busy", false).Call.ID, "minutes", 30)
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	h.at(12 * time.Minute)
	prompt(h, "claude", "a", "Why?")
	callUser(t, h, "claude", "a", again("Delete it?"), "calling")
	h.at(40 * time.Minute)
	p.send("callAction", noClaim, 409)
	h.at(41 * time.Minute)
	p.action("missed", "callId", p.action("claim", "busy", false).Call.ID)
	h.at(2 * time.Hour)
	p.send("callAction", noClaim, 409)
}

// A turn that something else began does not end the work while the question is open.
func TestOpenQuestionIsNotTheEnd(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Build it and call me when done")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Building", "make"))
	woken(h, "a")
	callUser(t, h, "claude", "a", ask("Ship it?"), "calling")
	h.hook("claude", "Stop", "a", finished("Ship it?"))
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Still waiting for you"))
	h.at(2 * time.Minute)
	v := p.action("presence", "busy", false)
	eq(t, len(v.Items), 2) // and what was held back for the build
	p.send("callAction", noClaim, 409)
	h.at(5 * time.Minute)
	eq(t, p.action("claim", "busy", false).Call.Text, "Ship it?")
}

// One call for what several sessions wait for. An answer settles only its own matter.
func TestCallMergesSessions(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	p, _ := dialPhone(t, h, "p", false)
	for _, id := range []string{"a", "b", "c"} {
		prompt(h, "claude", id, "Work on "+id)
		if id == "c" {
			callUser(t, h, "claude", id, whenDone, "registered")
		}
	}
	h.at(11 * time.Minute)
	for _, id := range []string{"a", "b"} {
		callUser(t, h, "claude", id, ask("Go on with "+id+"?"), "calling")
		h.hook("claude", "Stop", id, finished("Go on with "+id+"?"))
	}
	h.hook("claude", "Stop", "c", finished("c is done"))
	// A phone that does not know of several sessions gets those of one.
	c := p.action("claim", "busy", false).Call
	eq(t, len(c.Items), 1)
	p.action("return", "callId", c.ID)
	p.action("presence", "busy", false)
	c = p.action("claim", "busy", false, "merge", true).Call
	eq(t, len(c.Items), 3)
	eq(t, c.Items[0].Session, "claude:a")
	eq(t, c.Items[1].Session, "claude:b")
	eq(t, c.Items[1].Text, "Go on with b?")
	p.action("ringing", "callId", c.ID)
	p.action("answered", "callId", c.ID)
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "Yes", "requestId": "1", "said": map[string]any{"input": "spoken", "answers": c.Items[0].ID, "callId": c.ID}})
	v := p.action("ended", "callId", c.ID, "itemIds", []string{c.Items[0].ID})
	eq(t, len(v.Items), 2)
	eq(t, v.Items[0].Session, "claude:b")
	eq(t, v.Items[0].Open, true)
	eq(t, v.Items[1].Text, "c is done")
	eq(t, v.Items[1].Open, false)
	h.at(time.Hour)
	p.send("callAction", noClaim, 409)
}

// Words on the phone that name no question are no certain answer: the session says whether they were.
func TestPhoneWordsWithoutQuestion(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", ask("Both?"), "calling")
	h.hook("claude", "Stop", "a", finished("Both?"))
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "One at a time", "requestId": "1", "replyInWindow": true})
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	h.openHook("claude", texts0BackgroundWait(), "a").wait(t)
	woken(h, "a")
	stopAsked(t, h, "a", "The first?", "Both?")
	callUser(t, h, "claude", "a", ask("The first?"), "calling")
	stopHeld(h, "a", "Asked")
	v := p.action("presence", "busy", false)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].Text, "The first?")
}

// A blocked task the user gave out waits for them too, until it goes on.
func TestBlockedTaskStaysOpen(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	h.hook("codex", "SessionStart", "worker")
	p, _ := dialPhone(t, h, "p", false)
	a := h.direct("phone", "assign_task", map[string]any{"to": "codex:worker", "brief": "Check"})
	eq(t, a.status, 200)
	report := func(rev int, status string) {
		t.Helper()
		eq(t, h.codex("worker", "report_task", map[string]any{"taskId": a.result["taskId"], "dispatchId": a.result["dispatchId"], "expectedRevision": rev, "status": status, "report": status}).status, 200)
	}
	report(0, "blocked")
	c := p.action("claim", "busy", false).Call
	v := p.action("missed", "callId", c.ID)
	eq(t, len(p.action("seen", "itemIds", c.ItemIDs).Items), 1)
	eq(t, v.Items[0].Open, true)
	report(1, "completed")
	v = p.action("presence", "busy", false)
	eq(t, v.Items[0].Reason, "completed")
	eq(t, v.Items[0].Open, false)
	eq(t, len(p.action("seen", "itemIds", c.ItemIDs).Items), 0)
}

// A Stop that holds nothing leaves the check to the wait, as a wake. Codex is told in its prompt.
func TestQuestionCheckByWake(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "codex", "a", "Move it")
	callUser(t, h, "codex", "a", ask("Delete it?"), "calling")
	h.hook("codex", "Stop", "a", said("Delete it?"))
	prompt(h, "codex", "a", "Leave it for later")
	in := said("Noted")
	in["stop_hook_active"] = true
	h.hook("codex", "Stop", "a", in)
	shown, events := lastCallTurn(t, h, "codex:a"), h.count("SELECT COUNT(*) FROM chat_events")
	contains(t, h.wokenText("a", h.openHook("codex", texts0BackgroundWait(), "a").wait(t)), "Delete it?")
	h.hook("codex", "Stop", "a", said("Yes"))
	eq(t, lastCallTurn(t, h, "codex:a"), shown)
	eq(t, h.count("SELECT COUNT(*) FROM chat_events"), events)
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	eq(t, h.count("SELECT COUNT(*) FROM call_items"), 0)
}
