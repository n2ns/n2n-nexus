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

// The phone never offers anything here: its model is not reachable.
func TestCallWhenDoneWithoutPhoneModel(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Fix it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 0)
	h.hook("claude", "Stop", "a", finished("All fixed"))
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "All fixed")
	p.action("answered", "callId", c.ID)
	eq(t, len(p.action("ended", "callId", c.ID).Items), 0)
	// Once: neither the phone's late judgement nor the next turn rings again.
	eq(t, len(p.action("offer", "reason", "completed", "turnId", lastCallTurn(t, h, "claude:a")).Items), 0)
	prompt(h, "claude", "a", "Thanks")
	h.hook("claude", "Stop", "a", finished("You're welcome"))
	eq(t, len(p.action("presence", "busy", false).Items), 0)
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
	p, v := dialPhone(t, h, "p", false)
	eq(t, v.Items[0].State, "waiting")
	p.action("offer", "reason", "banner", "turnId", lastCallTurn(t, h, "claude:a"))
	h.at(50 * time.Minute)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	// The compile ends and wakes the session; only the server the user already had goes on.
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Built", "npm run dev"))
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "Built")
	eq(t, c.Reason, "completed")
}

func TestCallWhenDoneNamesWhatStillRuns(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Build it and call me")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Compiling", "make all"))
	p, _ := dialPhone(t, h, "p", false)
	// A look in between does not start the 30 minutes again.
	h.at(20 * time.Minute)
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Still compiling", "make all"))
	h.at(31 * time.Minute)
	banner := func(v phoneView) (texts []string) {
		for _, i := range v.Items {
			if i.State == "banner" {
				texts = append(texts, i.Text)
			}
		}
		return texts
	}
	told := banner(p.action("presence", "busy", false))
	eq(t, len(told), 1)
	contains(t, told[0], "still running")
	contains(t, told[0], "Still compiling")
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	// Said once. What the user says meanwhile does not end the request.
	h.at(70 * time.Minute)
	eq(t, len(banner(p.action("presence", "busy", false))), 1)
	prompt(h, "claude", "a", "How far is it?")
	h.hook("claude", "Stop", "a", finished("Half", "make all"))
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("Built"))
	v := p.action("claim", "busy", false)
	eq(t, v.Call.Text, "Built")
	eq(t, len(v.Items), 1)
}

func TestCallWhenDoneAfterAssignedWork(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Have it checked and call me")
	callUser(t, h, "codex", "owner", whenDone, "registered")
	report := dispatchForCall(t, h, "owner", "worker")
	h.hook("codex", "Stop", "owner", said("Handed out"))
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 0)
	report("completed")
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Checked and merged"))
	eq(t, p.action("claim", "busy", false).Call.Text, "Checked and merged")
}

func TestCallQuestionRingsOnce(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Move the data")
	h.at(10 * time.Minute)
	p, _ := dialPhone(t, h, "p", false)
	ask := map[string]any{"question": "Delete the old table?", "options": []string{"Yes"}}
	callUser(t, h, "claude", "a", ask, "calling")
	callUser(t, h, "claude", "a", map[string]any{"question": "Delete the old table now?", "options": []string{"Yes"}}, "calling")
	c := p.action("claim", "busy", false).Call
	eq(t, c.Text, "Delete the old table now?")
	eq(t, c.Reason, "blocked")
	p.action("missed", "callId", c.ID)
	callUser(t, h, "claude", "a", ask, "already_called")
	h.hook("claude", "Stop", "a", finished("Delete the old table?"))
	p.action("offer", "reason", "blocked", "turnId", lastCallTurn(t, h, "claude:a"))
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	// Answered: the next matter rings again, at once since the user has put the computer away.
	prompt(h, "claude", "a", "Yes")
	h.at(21 * time.Minute)
	callUser(t, h, "claude", "a", map[string]any{"question": "And the backups?", "options": []string{"Yes"}}, "calling")
	eq(t, p.action("claim", "busy", false).Call.Text, "And the backups?")
}

func TestCallUserRefusals(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "worker")
	prompt(h, "codex", "owner", "Check")
	eq(t, h.codex("owner", "call_user", map[string]any{}).status, 400)
	dispatchForCall(t, h, "owner", "worker")
	h.wokenText("worker", h.openHook("codex", texts0BackgroundWait(), "worker").wait(t))
	r := h.codex("worker", "call_user", map[string]any{"question": "Which?", "options": []string{"Yes"}})
	eq(t, r.status, 400)
}

// At a computer the question shows first. Typing elsewhere is no answer to it.
func TestCallQuestionWaitsAtComputer(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	ask := map[string]any{"question": "Delete it?", "options": []string{"Yes"}}
	claim := func(status int) phoneView {
		t.Helper()
		return p.send("callAction", map[string]any{"action": "claim", "busy": false}, status)
	}
	prompt(h, "claude", "a", "Move the data")
	callUser(t, h, "claude", "a", ask, "calling")
	claim(409)
	h.at(4 * time.Minute)
	prompt(h, "claude", "b", "Something else")
	h.at(5 * time.Minute)
	eq(t, claim(200).Call.Text, "Delete it?")
}

// An answer on the phone takes back only the question it names.
func TestCallAnswerByMatter(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	prompt(h, "claude", "a", "First")
	callUser(t, h, "claude", "a", map[string]any{"question": "One?", "options": []string{"Yes"}}, "calling")
	h.hook("claude", "Stop", "a", finished("One?"))
	first := lastCallTurn(t, h, "claude:a")
	h.exec("INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state,asked) SELECT 'ask:two',session_id,'','t2','blocked','Two?',at,due,state,1 FROM call_items")
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 2)
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "Yes", "requestId": "1", "said": map[string]any{"input": "spoken", "answers": first}})
	v = p.action("presence", "busy", false)
	eq(t, len(v.Items), 1)
	eq(t, v.Items[0].Text, "Two?")
	// Without a name it takes back all. The user holds the phone now, so the next question rings at once.
	h.direct("phone", "send", map[string]any{"to": "claude:a", "text": "Go on", "requestId": "2"})
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	prompt(h, "claude", "a", "Typed")
	say(p, "phone", "claude:a")
	callUser(t, h, "claude", "a", map[string]any{"question": "Three?", "options": []string{"Yes"}}, "calling")
	eq(t, p.action("claim", "busy", false).Call.Text, "Three?")
}

// Only the session knows that a server it leaves open is not the work.
func TestCallWhenOnlyAServerRuns(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Fix it, leave the server open and call me")
	eq(t, h.claude("a", "call_user", map[string]any{"done": true}).status, 400)
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("Fixed", "npm run dev"))
	p, _ := dialPhone(t, h, "p", false)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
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
	eq(t, p.action("claim", "busy", false).Call.Text, "Fixed, the server is open")
	var notices int
	if err := h.st.DB.QueryRow("SELECT COUNT(*) FROM agent_notices WHERE session_id='claude:a'").Scan(&notices); err != nil {
		t.Fatal(err)
	}
	eq(t, notices, 1)
}

func TestCallRequestEnds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		end   func(h *harness)
		rings bool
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
			p, _ := dialPhone(t, h, "p", false)
			p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
			h.at(61 * time.Second)
			if !tc.rings {
				p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
				return
			}
			contains(t, p.action("claim", "busy", false).Call.Text, "not confirmed")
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
	p, v := dialPhone(t, h, "p", false)
	eq(t, len(v.Items), 0)
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Told the worker what to do"))
	eq(t, len(p.action("presence", "busy", false).Items), 0)
	report("completed")
	h.wokenText("owner", h.openHook("codex", texts0BackgroundWait(), "owner").wait(t))
	h.hook("codex", "Stop", "owner", said("Checked"))
	eq(t, p.action("claim", "busy", false).Call.Text, "Checked")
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
