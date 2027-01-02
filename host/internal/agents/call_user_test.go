package agents

import (
	"testing"
	"time"
)

func prompt(h *harness, client, id, text string) {
	h.t.Helper()
	h.hook(client, "UserPromptSubmit", id, map[string]any{"user_prompt": text})
}

// woken: a background command has ended or a wake-up is due; the client sends no text of the user.
func woken(h *harness, id string) {
	h.t.Helper()
	h.hook("claude", "UserPromptSubmit", id, map[string]any{"background_prompt": true})
}

func callUser(t *testing.T, h *harness, client, id string, args map[string]any, status string) {
	t.Helper()
	tool := h.claude
	if client == "codex" {
		tool = h.codex
	}
	r := tool(id, "call_user", args)
	eq(t, r.status, 200)
	eq(t, r.result["status"], any(status))
}

var whenDone = map[string]any{"whenDone": true}

func finished(text string, running ...any) map[string]any {
	in := said(text)
	in["running"] = append([]any{}, running...)
	return in
}

func TestCallWhenDone(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Fix it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	p := dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	h.hook("claude", "Stop", "a", finished("All fixed"))
	e := p.only()
	eq(t, e.Type, workDoneEvent)
	eq(t, e.Status, "completed")
	eq(t, e.TurnID, lastCallTurn(t, h, "claude:a"))
	eq(t, e.Text, "All fixed")
	c := p.claim(200)
	p.act(200, "answered", "callId", c.ID)
	p.act(200, "ended", "callId", c.ID)
	eq(t, p.texts(), "")
	// Once: the next turn is not the end of that work.
	prompt(h, "claude", "a", "Thanks")
	h.hook("claude", "Stop", "a", finished("You're welcome"))
	eq(t, p.texts(), "")
}

func TestCallWhenDoneWaitsForBackground(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "a", map[string]any{"monitor_id": "m"})
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t0", "command": "npm run dev"})
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t0", "background": true})
	h.at(31 * time.Minute)
	prompt(h, "claude", "a", "Build it and call me")
	// Started before the session registers the request.
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "command": "make all"})
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "background": true})
	h.at(32 * time.Minute)
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Compiling", "npm run dev", "make all"))
	p := dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	h.at(50 * time.Minute)
	eq(t, p.texts(), "")
	// The compile ends and wakes the session; only the server the user already had goes on.
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Built", "npm run dev"))
	eq(t, p.texts(), "Built")
}

// What the user says meanwhile does not end the request.
func TestCallWhenDoneOutlastsWhatRuns(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Build it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Compiling", "make all"))
	p := dialPhone(t, h, "p", nil)
	h.at(70 * time.Minute)
	eq(t, p.texts(), "")
	prompt(h, "claude", "a", "How far is it?")
	h.hook("claude", "Stop", "a", finished("Half", "make all"))
	eq(t, p.texts(), "")
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Built"))
	eq(t, p.texts(), "Built")
}

func TestCallWhenDoneAfterAssignedWork(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Have it checked and call me")
	callUser(t, h, "codex", "owner", whenDone, "registered")
	report := dispatchForCall(t, h, "owner", "worker")
	h.hook("codex", "Stop", "owner", said("Handed out"))
	p := dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	report("completed")
	eq(t, p.texts(), "")
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Checked and merged"))
	eq(t, p.texts(), "Checked and merged")
	eq(t, p.only().Type, workDoneEvent)
}

func TestQuestionIsOneMatter(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Move the data")
	p := dialPhone(t, h, "p", nil)
	callUser(t, h, "claude", "a", ask("Delete the old table?"), "sent")
	eq(t, p.texts(), "Delete the old table?")
	callUser(t, h, "claude", "a", ask("Delete the old table now?"), "sent")
	e := p.only()
	eq(t, e.Type, questionEvent)
	eq(t, e.Text, "Delete the old table now?")
	eq(t, e.Open, true)
	p.act(200, "missed", "callId", p.claim(200).ID)
	callUser(t, h, "claude", "a", ask("Delete the old table?"), "already_called")
	h.hook("claude", "Stop", "a", finished("Delete the old table?"))
	eq(t, p.only().At, e.At)
	eq(t, p.refused(), "taken")
	prompt(h, "claude", "a", "Yes")
	eq(t, p.texts(), "")
	eq(t, p.removed[e.ID], goneTakenBack)
	callUser(t, h, "claude", "a", ask("And the backups?"), "sent")
	eq(t, p.texts(), "And the backups?")
	p.claim(200)
}

func TestCallUserRefusals(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Check")
	eq(t, h.codex("owner", "call_user", map[string]any{}).status, 400)
	dispatchForCall(t, h, "owner", "worker")
	h.wokenText("worker", h.openHook("codex", texts0BackgroundWait(), "worker").wait(t))
	r := h.codex("worker", "call_user", map[string]any{"question": "Which?", "confirm": true})
	eq(t, r.status, 400)
}

// An answer on the phone takes back only the question it names.
func TestCallAnswerByMatter(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	prompt(h, "claude", "a", "First")
	callUser(t, h, "claude", "a", map[string]any{"question": "One?", "confirm": true}, "sent")
	h.hook("claude", "Stop", "a", finished("One?"))
	first := lastCallTurn(t, h, "claude:a")
	h.exec("INSERT INTO user_events(id,session_id,type,turn_id,text,at,due,asked) SELECT 'ask:two',session_id,type,'t2','Two?',at,due,1 FROM user_events")
	p := dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "One?|Two?")
	id := p.events[0].ID
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "Yes", "requestId": "1", "said": map[string]any{"input": "spoken", "answers": first}})
	eq(t, p.texts(), "Two?")
	eq(t, p.removed[id], goneAnswered)
	// Without a name it takes back all.
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "Go on", "requestId": "2"})
	eq(t, p.texts(), "")
	prompt(h, "claude", "a", "Typed")
	eq(t, p.sync().atComputer, true)
	say(p, "phone", "claude:a")
	eq(t, p.sync().atComputer, false)
}

// Only the session knows that a server it leaves open is not the work.
func TestCallWhenOnlyAServerRuns(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Fix it, leave the server open and call me")
	eq(t, h.claude("a", "call_user", map[string]any{"done": true}).status, 400)
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Fixed", "npm run dev"))
	p := dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	if out := h.openHook("claude", texts0BackgroundWait(), "a").wait(t); out == nil {
		t.Fatal("the session was not asked")
	}
	woken(h, "a")
	var asked string
	if err := h.st.DB.QueryRow("SELECT text FROM agent_notices WHERE session_id='claude:a'").Scan(&asked); err != nil {
		t.Fatal(err)
	}
	contains(t, asked, "npm run dev")
	callUser(t, h, "claude", "a", map[string]any{"done": true}, "registered")
	h.hook("claude", "Stop", "a", finished("Fixed, the server is open", "npm run dev"))
	eq(t, p.texts(), "Fixed, the server is open")
	var notices int
	if err := h.st.DB.QueryRow("SELECT COUNT(*) FROM agent_notices WHERE session_id='claude:a'").Scan(&notices); err != nil {
		t.Fatal(err)
	}
	eq(t, notices, 1)
}

func TestCallRequestEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(h *harness)
		told bool
	}{
		{"interrupt", func(h *harness) { h.hook("codex", "Interrupt", "a") }, false},
		{"clear", func(h *harness) { h.hook("codex", "SessionEnd", "a", map[string]any{"reason": "clear"}) }, false},
		{"exit", func(h *harness) { h.hook("codex", "SessionEnd", "a") }, true},
		{"back", func(h *harness) { h.hook("codex", "SessionEnd", "a"); h.hook("codex", "SessionStart", "a") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := start(t)
			prompt(h, "codex", "a", "Fix it and call me")
			callUser(t, h, "codex", "a", whenDone, "registered")
			tc.end(h)
			p := dialPhone(t, h, "p", nil)
			eq(t, p.texts(), "")
			h.at(61 * time.Second)
			if !tc.told {
				eq(t, p.texts(), "")
				return
			}
			contains(t, p.only().Text, "not confirmed")
			eq(t, p.only().Type, exitedEvent)
		})
	}
}

// Work handed out before the request counts, and a blocked task is not the end.
func TestCallWaitsForEarlierAndBlockedTasks(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Have it checked")
	report := dispatchForCall(t, h, "owner", "worker")
	h.at(time.Minute)
	callUser(t, h, "codex", "owner", whenDone, "registered")
	h.hook("codex", "Stop", "owner", said("Handed out"))
	report("blocked")
	h.at(12 * time.Minute)
	p := dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Told the worker what to do"))
	eq(t, p.texts(), "")
	report("completed")
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Checked"))
	eq(t, p.texts(), "Checked")
}

// A wake or a command that ended is not the user: what the last turn said stays.
func TestBackgroundPromptKeepsTheTurn(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Build")
	h.hook("claude", "Stop", "a", finished("Building", "make"))
	kept := lastCallTurn(t, h, "claude:a")
	woken(h, "a")
	eq(t, lastCallTurn(t, h, "claude:a"), kept)
	prompt(h, "claude", "a", "Stop it")
	var n int
	if err := h.st.DB.QueryRow("SELECT COUNT(*) FROM session_turns WHERE turn_id=?", kept).Scan(&n); err != nil {
		t.Fatal(err)
	}
	eq(t, n, 0)
}
