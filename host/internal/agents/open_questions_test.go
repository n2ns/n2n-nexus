package agents

import (
	"testing"
	"time"
)

func ask(text string) map[string]any {
	return map[string]any{"question": text, "confirm": true}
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

// The user asks back, and later decides. The request for a call at
// the end stays through both.
func TestQuestionAskedAgain(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	prompt(h, "claude", "a", "Tidy up and call me when done")
	callUser(t, h, "claude", "a", whenDone, "registered")
	callUser(t, h, "claude", "a", ask("Start with step 1?"), "sent")
	h.hook("claude", "Stop", "a", finished("Start with step 1?"))
	card := p.only()
	p.act(200, "missed", "callId", p.claim(200).ID)
	p.state(card.ID, "seen")

	prompt(h, "claude", "a", "What is step 2?")
	eq(t, p.texts(), "")
	eq(t, p.removed[card.ID], goneTakenBack)
	stopAsked(t, h, "a", "Step 2 tests it", "Start with step 1?")
	shown, events := lastCallTurn(t, h, "claude:a"), h.count("SELECT COUNT(*) FROM chat_events")
	callUser(t, h, "claude", "a", ask("Shall I start with step 1?"), "sent")
	stopHeld(h, "a", "Asked again")
	// Nobody is shown the turn in between, and it is not the end of the work.
	eq(t, lastCallTurn(t, h, "claude:a"), shown)
	eq(t, h.count("SELECT COUNT(*) FROM chat_events"), events)
	// It comes anew under its ID, and may ring again.
	e := p.only()
	eq(t, e.ID, card.ID)
	eq(t, e.TurnID, shown)
	eq(t, e.Text, "Shall I start with step 1?")
	eq(t, e.At == card.At || e.Seen || e.Last != nil, false)
	c := p.claim(200)
	p.act(200, "ringing", "callId", c.ID)
	p.act(200, "answered", "callId", c.ID)
	p.act(200, "ended", "callId", c.ID)
	eq(t, p.only().Open && p.only().Seen, true)

	prompt(h, "claude", "a", "1")
	stopAsked(t, h, "a", "All done", "Shall I start with step 1?")
	eq(t, p.texts(), "")
	stopHeld(h, "a", "Yes")
	eq(t, p.texts(), "All done")
}

// The session asks again by itself: the host has nothing to ask.
func TestQuestionAskedAgainByItself(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", ask("Delete it?"), "sent")
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	prompt(h, "claude", "a", "Why?")
	callUser(t, h, "claude", "a", again("Delete it, as nobody reads it?"), "sent")
	if out := h.hook("claude", "Stop", "a", finished("Nobody reads it")); out != nil {
		t.Fatalf("held: %v", out)
	}
	eq(t, p.texts(), "Delete it, as nobody reads it?")
}

func TestQuestionSeenIsNoAnswer(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", ask("Delete it?"), "sent")
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	p.state(p.only().ID, "seen")
	eq(t, p.only().Open && p.only().Seen, true)
	// A conversation the user throws away takes its question with it.
	h.hook("claude", "SessionEnd", "a", map[string]any{"reason": "clear"})
	eq(t, p.texts(), "")
}

// A turn that something else began does not end the work while the question is open.
func TestOpenQuestionIsNotTheEnd(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	prompt(h, "claude", "a", "Build it and call me when done")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Building", "make"))
	woken(h, "a")
	callUser(t, h, "claude", "a", ask("Ship it?"), "sent")
	h.hook("claude", "Stop", "a", finished("Ship it?"))
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Still waiting for you"))
	h.at(2 * time.Minute)
	eq(t, p.texts(), "Ship it?")
}

// One call for what several sessions wait for. An answer settles only its own matter.
func TestCallMergesSessions(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	p := dialPhone(t, h, "p", nil)
	for _, id := range []string{"a", "b", "c"} {
		prompt(h, "claude", id, "Work on "+id)
		if id == "c" {
			callUser(t, h, "claude", id, whenDone, "registered")
		}
	}
	for _, id := range []string{"a", "b"} {
		callUser(t, h, "claude", id, ask("Go on with "+id+"?"), "sent")
		h.hook("claude", "Stop", id, finished("Go on with "+id+"?"))
	}
	h.hook("claude", "Stop", "c", finished("c is done"))
	c := p.claim(200)
	eq(t, len(c.Events), 3)
	p.act(200, "ringing", "callId", c.ID)
	p.act(200, "answered", "callId", c.ID)
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "Yes", "requestId": "1", "said": map[string]any{"input": "spoken", "answers": c.Events[0], "callId": c.ID}})
	p.act(200, "ended", "callId", c.ID, "eventIds", []string{c.Events[0]})
	// What the user did not get to hear stays unseen.
	eq(t, p.texts(), "Go on with b?|c is done")
	eq(t, p.events[0].Open && !p.events[0].Seen, true)
	eq(t, p.events[1].Open || p.events[1].Seen, false)
}

// Words on the phone that name no question are no certain answer: the session says whether they were.
func TestPhoneWordsWithoutQuestion(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	p := dialPhone(t, h, "p", nil)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", ask("Both?"), "sent")
	h.hook("claude", "Stop", "a", finished("Both?"))
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "One at a time", "requestId": "1", "replyInWindow": true})
	eq(t, p.texts(), "")
	h.openHook("claude", texts0BackgroundWait(), "a").wait(t)
	woken(h, "a")
	stopAsked(t, h, "a", "The first?", "Both?")
	callUser(t, h, "claude", "a", ask("The first?"), "sent")
	stopHeld(h, "a", "Asked")
	eq(t, p.texts(), "The first?")
}

// A blocked task the user gave out themselves waits for them, until it goes on.
func TestBlockedTaskOfTheUser(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	h.hook("codex", "SessionStart", "worker")
	p := dialPhone(t, h, "p", nil)
	a := h.direct("phone", "assign_task", map[string]any{"to": "codex:worker", "brief": "Check"})
	eq(t, a.status, 200)
	report := func(rev int, status string) {
		t.Helper()
		eq(t, h.codex("worker", "report_task", map[string]any{"taskId": a.result["taskId"], "dispatchId": a.result["dispatchId"], "expectedRevision": rev, "status": status, "report": status}).status, 200)
	}
	report(0, "blocked")
	e := p.only()
	eq(t, e.Open, true)
	// The worker goes on while the phone rings about it.
	p.act(200, "ringing", "callId", p.claim(200).ID)
	report(1, "completed")
	done := p.only()
	eq(t, p.call == nil, true)
	eq(t, done.ID, e.ID)
	eq(t, done.Status, "completed")
	eq(t, done.Open, false)
}

// A Stop that holds nothing leaves the check to the wait, as a wake. Codex is told in its prompt.
func TestQuestionCheckByWake(t *testing.T) {
	h := start(t)
	p := dialPhone(t, h, "p", nil)
	prompt(h, "codex", "a", "Move it")
	callUser(t, h, "codex", "a", ask("Delete it?"), "sent")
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
	eq(t, p.texts(), "")
}
