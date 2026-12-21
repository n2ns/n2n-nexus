package agents

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n2ns/n2n-nexus/host/internal/store"
)

var (
	stopInactive = map[string]any{"stop_hook_active": false}
	stopActive   = map[string]any{"stop_hook_active": true}
)

func TestSessionNames(t *testing.T) {
	h := start(t)
	// A session is named <client>@<cwd basename>#<the last 4 letters and digits of its client session id>.
	h.hook("claude", "SessionStart", "9f3a2b7c-0d1e-4f5a-8b6c-aa11bb22cc33")
	h.hook("claude", "UserPromptSubmit", "short") // any event creates the session
	a := h.session("claude:9f3a2b7c-0d1e-4f5a-8b6c-aa11bb22cc33")
	if a.Client != "claude" || a.Name != "claude@proj#cc33" || a.Cwd != "/work/proj" || a.Status != "idle" || a.Note != "" || a.Listening {
		t.Fatalf("claude:9f3a… = %+v", a)
	}
	eq(t, h.session("claude:short").Name, "claude@proj#hort")
	eq(t, h.status("claude:short"), "working")
	// Ids shorter than 4 give what they have.
	h.hook("codex", "SessionStart", "x", map[string]any{"cwd": nil})
	eq(t, h.session("codex:x").Name, "codex@session#x") // no cwd: "session"
	eq(t, h.session("codex:x").Cwd, "")
	h.hook("codex", "SessionStart", "w", map[string]any{"cwd": `C:\work\winproj\`})
	eq(t, h.session("codex:w").Name, "codex@winproj#w")

	// The same ending in the same directory: the name takes more of the id, also against an offline session.
	h.hook("claude", "SessionEnd", "9f3a2b7c-0d1e-4f5a-8b6c-aa11bb22cc33")
	h.hook("claude", "SessionStart", "00000000-0000-4000-8000-0000ffffcc33")
	eq(t, h.session("claude:00000000-0000-4000-8000-0000ffffcc33").Name, "claude@proj#fcc33")

	// A session coming back keeps its name; one whose name another session took with set_profile gets a longer one.
	h.hook("claude", "SessionStart", "9f3a2b7c-0d1e-4f5a-8b6c-aa11bb22cc33", map[string]any{"source": "resume"})
	eq(t, h.session("claude:9f3a2b7c-0d1e-4f5a-8b6c-aa11bb22cc33").Name, "claude@proj#cc33")
	h.hook("claude", "SessionEnd", "short")
	eq(t, h.claude("x2", "set_profile", map[string]any{"name": "claude@proj#hort"}).status, 200)
	h.hook("claude", "SessionStart", "short")
	eq(t, h.session("claude:short").Name, "claude@proj#short")
}

func TestHookInputAndActivity(t *testing.T) {
	h := start(t)
	for _, input := range []map[string]any{
		{"hook_event_name": "SessionStart"},
		{"hook_event_name": "SessionStart", "session_id": ""},
		{"hook_event_name": "Stop", "session_id": 7},
	} {
		status, payload, err := h.post(context.Background(), "/api/hook", map[string]any{"client": "claude", "input": input})
		if err != nil || status != 200 || payload["output"] != nil {
			t.Fatalf("%v: %d %v %v", input, status, payload, err)
		}
	}
	eq(t, h.count("SELECT COUNT(*) FROM agent_sessions"), 0)
	status, _, _ := h.post(context.Background(), "/api/hook", map[string]any{"client": "cursor", "input": map[string]any{"session_id": "a"}})
	eq(t, status, 400)
	status, _, _ = h.post(context.Background(), "/api/hook", map[string]any{"client": "claude"})
	eq(t, status, 400)

	h.hook("claude", "SessionStart", "a")
	eq(t, h.session("claude:a").LastActiveAt, store.ISO(h.t0))
	h.at(5 * time.Second)
	h.hook("claude", "PreToolUse", "a", map[string]any{"tool_use_id": "toolu_x", "tool_name": "mcp__n2n-nexus__peers"})
	eq(t, h.session("claude:a").LastActiveAt, store.ISO(h.t0.Add(5*time.Second)))
	eq(t, h.status("claude:a"), "idle") // PreToolUse does not change the status
	if out := h.hook("claude", "UnknownEvent", "a"); out != nil {
		t.Fatalf("unknown event printed %v", out)
	}
}

func TestSessionEnd(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "a")
	eq(t, h.codex("a", "listen", map[string]any{"on": true}).result["listening"], any(true))
	if out := h.hook("codex", "SessionEnd", "a", map[string]any{"reason": "exit"}); out != nil {
		t.Fatalf("SessionEnd printed %v", out)
	}
	eq(t, h.status("codex:a"), "offline")
	eq(t, h.session("codex:a").Listening, false)
}

func TestSessionStartIntroduction(t *testing.T) {
	h := start(t)
	alone := h.hook("claude", "SessionStart", "a").context()
	if !strings.HasPrefix(alone, prefix+" This conversation is claude@proj#a (claude:a) on n2n-nexus") {
		t.Fatal(alone)
	}
	contains(t, alone, "No other AI sessions are online.")
	contains(t, alone, texts.SessionStartClosing)

	h.hook("codex", "SessionStart", "b")
	h.codex("b", "set_profile", map[string]any{"note": "fixing login"})
	for _, id := range []string{"c", "d", "e", "f", "g"} {
		h.hook("codex", "SessionStart", id)
	}
	h.hook("codex", "SessionEnd", "g") // offline sessions are not listed

	text := h.hook("claude", "SessionStart", "h").context()
	contains(t, text, "6 other AI sessions are online:")
	contains(t, text, "- codex@proj#b (box · Linux) (codex:b), codex, idle, /work/proj: fixing login")
	notContains(t, text, "(codex:g)")
	contains(t, text, "This conversation is claude@proj#h (claude:h)")
	notContains(t, text, "- claude@proj#h (")
	contains(t, text, "...and 1 more")
	contains(t, text, texts.StatusNote)
	if !strings.HasSuffix(text, texts.SessionStartClosing+"\n"+texts.CollaborationRules) {
		t.Fatal(text)
	}
	eq(t, h.status("claude:h"), "idle")

	// One other session: singular.
	h2 := start(t)
	h2.hook("codex", "SessionStart", "x")
	contains(t, h2.hook("codex", "SessionStart", "y").context(), "1 other AI session is online:")
}

func TestStaleSessionsGoOfflineAndComeBack(t *testing.T) {
	h := start(t, listenWait(10*time.Second))
	stale := ms(timing.StaleSessionMs)
	h.hook("codex", "SessionStart", "idle")
	h.hook("codex", "UserPromptSubmit", "busy")
	h.hook("codex", "SessionStart", "waiting")
	eq(t, h.codex("waiting", "listen", map[string]any{"on": true}).status, 200)
	waiting := h.openHook("codex", "Stop", "waiting", stopActive) // a Stop hook is waiting for messages
	h.untilStatus("codex:waiting", "listening")

	h.at(stale + time.Second)
	text := h.hook("claude", "SessionStart", "new").context()
	eq(t, h.status("codex:idle"), "offline")
	eq(t, h.status("codex:busy"), "offline")
	eq(t, h.status("codex:waiting"), "listening")
	contains(t, text, "1 other AI session is online:")
	contains(t, text, "(codex:waiting)")

	// Any event brings a session back, a direct-message tool call or Claude's PreToolUse included.
	h.hook("codex", "UserPromptSubmit", "idle")
	eq(t, h.status("codex:idle"), "working")
	self := h.codex("busy", "peers", nil).result["self"].(map[string]any)
	eq(t, self["status"], any("working"))
	h.hook("claude", "SessionStart", "quiet")
	h.at(2*stale + 2*time.Second)
	h.hook("codex", "UserPromptSubmit", "idle") // expires claude:quiet
	eq(t, h.status("claude:quiet"), "offline")
	h.hook("claude", "PreToolUse", "quiet", map[string]any{"tool_use_id": "toolu_quiet", "tool_name": "mcp__n2n-nexus__peers"})
	eq(t, h.status("claude:quiet"), "working")

	h.codex("waiting", "listen", map[string]any{"on": false})
	if out := waiting.wait(t); out != nil {
		t.Fatalf("listening Stop printed %v", out)
	}
}

func TestUserPromptSubmitNotification(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "sender")
	h.hook("claude", "SessionStart", "rcv")
	if out := h.hook("claude", "UserPromptSubmit", "rcv"); out != nil {
		t.Fatalf("nothing to tell, got %v", out)
	}
	long := strings.Repeat("x", testContract.Hook.Limits.PreviewChars+50) + "\r\nsecond line"
	first := h.send("sender", "claude:rcv", long, false)
	for i := 2; i <= 7; i++ {
		h.send("sender", "claude:rcv", "message "+string(rune('0'+i)), false)
	}
	out := h.hook("claude", "UserPromptSubmit", "rcv")
	eq(t, out["hookSpecificOutput"].(map[string]any)["hookEventName"], any("UserPromptSubmit"))
	text := out.context()
	if !strings.HasPrefix(text, prefix+" 7 unread direct messages:") {
		t.Fatal(text)
	}
	// Each listed message is shown whole, between its header and end lines, with how to answer it.
	contains(t, text, "--- Message "+first+" from codex@proj#nder (box · Linux) (codex:sender) at ")
	contains(t, text, " ---\n"+long+"\n"+fmt.Sprintf(texts.MessageEnd, first)+"\n"+fmt.Sprintf(texts.ReplyInstruction, first)+"\n")
	contains(t, text, "\nmessage 5\n")
	notContains(t, text, "\nmessage 6\n")
	contains(t, text, "...and 2 more")
	contains(t, text, texts.MessageTrustNote+" "+texts.NotifyClosing+"\n"+fmt.Sprintf(texts.ReplyTool, "mcp__n2n-nexus__reply")+"\n"+texts.ReadRest)
	eq(t, h.status("claude:rcv"), "working")

	// Every unread message was marked notified, so a tool call adds nothing.
	if out := h.hook("claude", "PostToolUse", "rcv"); out != nil {
		t.Fatalf("PostToolUse repeated %v", out)
	}
	// The next prompt only counts them while they are unread: each was announced in full once
	// (a prompt's notification is no turn of its own, so it marks nothing read).
	again := h.hook("claude", "UserPromptSubmit", "rcv").context()
	contains(t, again, fmt.Sprintf(texts.EarlierUnread, 7))
	notContains(t, again, "\nmessage 1\n")
}

func TestPreviewCountsUTF16Units(t *testing.T) {
	h := start(t)
	n := testContract.Hook.Limits.PreviewChars
	emoji := "\U0001F600" // two UTF-16 units
	eq(t, h.ag.storage.preview(strings.Repeat(emoji, n)), strings.Repeat(emoji, n/2))
	eq(t, h.ag.storage.preview("x"+strings.Repeat(emoji, n)), "x"+strings.Repeat(emoji, (n-1)/2))
	eq(t, h.ag.storage.preview("a\rb\nc"), "a\rb")
}

func TestNoticesAlone(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "watcher")
	h.hook("codex", "SessionStart", "target")
	h.send("watcher", "codex:target", "ping", true)
	h.codex("target", "read", nil)
	h.hook("codex", "Stop", "target")
	eq(t, h.hook("codex", "UserPromptSubmit", "watcher").context(), prefix+" Notices:\n- codex@proj#rget (codex:target) finished its turn.")
	if out := h.hook("codex", "UserPromptSubmit", "watcher"); out != nil {
		t.Fatalf("notices are delivered once, got %v", out)
	}
}

func TestPostToolUseOnlyNew(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.send("s", "claude:r", "msg-one", false)
	first := h.hook("claude", "PostToolUse", "r", map[string]any{"tool_use_id": "t1", "tool_name": "Bash"})
	eq(t, first["hookSpecificOutput"].(map[string]any)["hookEventName"], any("PostToolUse"))
	contains(t, first.context(), prefix+" 1 new direct message:")
	contains(t, first.context(), "msg-one")
	eq(t, h.status("claude:r"), "working")
	if out := h.hook("claude", "PostToolUse", "r"); out != nil {
		t.Fatalf("repeated %v", out)
	}
	h.send("s", "claude:r", "msg-two", false)
	second := h.hook("claude", "PostToolUse", "r").context()
	contains(t, second, "msg-two")
	notContains(t, second, "msg-one")
}

func TestStopBlocksOnce(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	if out := h.hook("claude", "Stop", "r", stopInactive); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("claude:r"), "idle")

	h.send("s", "claude:r", "please look", false)
	h.hook("claude", "UserPromptSubmit", "r") // already announced: Stop still blocks, counting it
	blocked := h.hook("claude", "Stop", "r", stopInactive)
	eq(t, blocked.str("decision"), "block")
	if !strings.HasPrefix(blocked.str("reason"), prefix+" "+fmt.Sprintf(texts.EarlierUnread, 1)) {
		t.Fatal(blocked)
	}
	notContains(t, blocked.str("reason"), "please look")
	contains(t, blocked.str("reason"), texts.MessageTrustNote+" "+texts.StopClosing)
	if strings.Contains(blocked.str("reason"), "Automatic turn") { // no limit by default, so no count
		t.Fatal(blocked)
	}
	eq(t, h.status("claude:r"), "working")

	if out := h.hook("claude", "Stop", "r", stopActive); out != nil {
		t.Fatal(out)
	}
	eq(t, h.status("claude:r"), "idle")
}

func TestStopShowsMessagesWholeAndMarksThemRead(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	asked := h.claude("r", "send", map[string]any{"to": "codex:s", "text": "status?"}).result["messageId"].(string)
	sent := h.codex("s", "reply", map[string]any{"messageId": asked, "text": "deploy it\nthen report"})
	eq(t, sent.status, 200)
	id := sent.result["messageId"].(string)

	blocked := h.hook("claude", "Stop", "r", stopInactive)
	eq(t, blocked.str("decision"), "block")
	contains(t, blocked.str("reason"), strings.Join([]string{
		fmt.Sprintf(texts.MessageReplyTo, asked),
		"deploy it\nthen report",
		fmt.Sprintf(texts.MessageEnd, id),
		fmt.Sprintf(texts.ReplyInstruction, id),
	}, "\n"))
	contains(t, blocked.str("reason"), texts.MessageTrustNote+" "+texts.StopClosing)
	notContains(t, blocked.str("reason"), texts.ReadRest)
	// Shown whole in the text that drives the turn: read, so read and the next Stop have nothing left.
	eq(t, len(h.claude("r", "read", nil).result["messages"].([]any)), 0)
	h.hook("claude", "Stop", "r", stopActive)
	if out := h.hook("claude", "Stop", "r", stopInactive); out != nil {
		t.Fatalf("Stop held again: %v", out)
	}
}

func TestReplyMarksTheAnsweredMessageRead(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "UserPromptSubmit", "r")
	id := h.send("s", "claude:r", "check the logs", false)
	// Shown during the turn: it stays unread, so a turn that ignores it is held at Stop ...
	contains(t, h.hook("claude", "PostToolUse", "r").context(), "check the logs")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread'", id), 1)
	// ... but answering it with reply marks it read: no Stop hold, no automatic turn, nothing for read.
	eq(t, h.claude("r", "reply", map[string]any{"messageId": id, "text": "logs are clean", "expectsReply": false}).status, 200)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'read' AND read_at IS NOT NULL", id), 1)
	if out := h.hook("claude", "Stop", "r", stopInactive); out != nil {
		t.Fatalf("Stop held for an answered message: %v", out)
	}
	eq(t, len(h.claude("r", "read", nil).result["messages"].([]any)), 0)
}

func TestNoReplyMessageReadOnlyWhenAPromptShowsIt(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "UserPromptSubmit", "r")
	// Shown after a tool call: the context can be a sub-agent's, so the message stays unread ...
	first := h.codex("s", "send", map[string]any{"to": "claude:r", "text": "done with part one", "expectsReply": false}).result["messageId"].(string)
	contains(t, h.hook("claude", "PostToolUse", "r").context(), "done with part one")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread'", first), 1)
	// ... the turn's Stop holds once for it, and the next prompt counts it, so the conversation can read it.
	contains(t, h.hook("claude", "Stop", "r", stopInactive).str("reason"), fmt.Sprintf(texts.EarlierUnread, 1))
	h.hook("claude", "Stop", "r", stopActive)
	second := h.codex("s", "send", map[string]any{"to": "claude:r", "text": "done with part two", "expectsReply": false}).result["messageId"].(string)
	ctx := h.hook("claude", "UserPromptSubmit", "r").context()
	contains(t, ctx, fmt.Sprintf(texts.EarlierUnread, 1))
	contains(t, ctx, "done with part two")
	// Shown with the prompt itself, the no-reply message is read; the earlier one waits for read.
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'read'", second), 1)
	read := h.claude("r", "read", nil).result["messages"].([]any)
	eq(t, len(read), 1)
	eq(t, read[0].(map[string]any)["messageId"], any(first))
}

func TestNotificationTextBudget(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	budget := testContract.Hook.Limits.NotifyTextChars
	emoji := "\U0001F600" // two UTF-16 units
	big := strings.Repeat("y", budget-1) + emoji + "tail"
	first := h.send("s", "claude:r", big, false)
	second := h.send("s", "claude:r", "small", false)

	reason := h.hook("claude", "Stop", "r", stopInactive).str("reason")
	// The emoji does not fit whole: the cut keeps budget-1 units and never splits it.
	contains(t, reason, " ---\n"+strings.Repeat("y", budget-1)+"\n"+fmt.Sprintf(texts.MessageCut, budget-1, budget+5)+"\n"+fmt.Sprintf(texts.MessageEnd, first))
	// The one unit left of the budget goes to the second message.
	contains(t, reason, " ---\ns\n"+fmt.Sprintf(texts.MessageCut, 1, 5)+"\n"+fmt.Sprintf(texts.MessageEnd, second))
	contains(t, reason, texts.ReadRest)
	// Cut messages stay unread: read returns them whole.
	read := h.claude("r", "read", nil).result["messages"].([]any)
	eq(t, len(read), 2)
	eq(t, read[0].(map[string]any)["text"], any(big))
	eq(t, read[1].(map[string]any)["text"], any("small"))
}

func TestClaudeApprovalsMatchCallIDs(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "UserPromptSubmit", "r")
	check := func(want int) {
		t.Helper()
		p := h.codex("s", "peers", nil).result["peers"].([]any)[0].(map[string]any)
		eq(t, p["status"], any("working"))
		eq(t, p["pendingApprovals"], any(float64(want)))
		value, exists := p["waitingForApproval"]
		eq(t, exists, want > 0)
		if want > 0 {
			eq(t, value, any(true))
		}
	}
	tool := func(event, call, digest string) {
		t.Helper()
		input := map[string]any{"tool_name": "Bash", "tool_input_digest": strings.Repeat(digest, 64)}
		if call != "" {
			input["tool_use_id"] = call
		}
		h.hook("claude", event, "r", input)
	}
	tool("PreToolUse", "a", "a")
	tool("PreToolUse", "b", "b")
	tool("PreToolUse", "c", "c")
	check(0)
	tool("PermissionRequest", "", "a")
	tool("PermissionRequest", "", "c")
	check(2)
	tool("PostToolUse", "b", "a")
	tool("PostToolUseFailure", "unknown", "a")
	tool("PostToolUse", "", "a")
	check(2)
	// Approval may change the arguments before execution. Only the call ID matters now.
	tool("PostToolUse", "a", "c")
	tool("PostToolUse", "a", "c")
	check(1)
	tool("PostToolUseFailure", "c", "")
	check(0)
	eq(t, h.count("SELECT COUNT(*) FROM tool_use_bindings"), 0)

	// Two calls share a fingerprint. Neither result alone identifies the request.
	tool("PreToolUse", "d", "d")
	tool("PermissionRequest", "", "d")
	tool("PreToolUse", "e", "d")
	tool("PostToolUse", "e", "d")
	tool("PostToolUseFailure", "d", "d")
	check(1)
	h.hook("claude", "PostToolBatch", "r")
	check(0)

	// Missing or malformed correlation data cannot justify clearing a pending dialog.
	for _, digest := range []string{"", "z"} {
		tool("PreToolUse", "x", digest)
		tool("PermissionRequest", "", digest)
		tool("PostToolUse", "x", digest)
		check(1)
		h.hook("claude", "PostToolBatch", "r")
	}
	tool("PermissionRequest", "", "a")
	tool("PreToolUse", "late", "a")
	tool("PostToolUse", "late", "a")
	check(1)
	h.hook("claude", "PostToolBatch", "r")
	check(0)
}

func TestClaudeApprovalOnlyObservesTheMainTurn(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "UserPromptSubmit", "r")
	waiting := func(want bool) {
		t.Helper()
		p := h.codex("s", "peers", nil).result["peers"].([]any)[0].(map[string]any)
		eq(t, p["status"], any("working"))
		value, exists := p["waitingForApproval"]
		eq(t, exists, want)
		if want {
			eq(t, value, any(true))
		}
	}
	bash := map[string]any{"tool_name": "Bash"}
	sub := map[string]any{"tool_name": "Bash", "agent_id": "sub"}
	h.hook("claude", "PermissionRequest", "r", sub)
	waiting(false)
	h.send("s", "claude:r", "pending", false)
	for range 2 {
		if out := h.hook("claude", "PermissionRequest", "r", bash); out != nil {
			t.Fatal(out)
		}
	}
	h.hook("claude", "PostToolUseFailure", "r", sub)
	h.hook("claude", "PostToolBatch", "r", sub)
	h.hook("claude", "PostToolUseFailure", "r", map[string]any{"tool_name": "Read"})
	if out := h.hook("claude", "PostToolUseFailure", "r", bash); out != nil {
		t.Fatal(out)
	}
	waiting(true)
	contains(t, h.hook("claude", "PostToolUse", "r", bash).context(), "pending")
	waiting(true)
	h.hook("claude", "PostToolBatch", "r")
	waiting(false)
	for _, event := range []string{"PostToolBatch", "UserPromptSubmit"} {
		h.hook("claude", "PermissionRequest", "r", bash)
		waiting(true)
		h.hook("claude", event, "r")
		waiting(false)
	}
}

func TestClaudeApprovalTurnBoundaries(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "PermissionRequest", "r")
	if h.session("claude:r") != nil {
		t.Fatal("created session from a late request")
	}
	for _, event := range []string{"Stop", "Interrupt", "StopFailure", "SessionEnd", "SessionStart", "expiry"} {
		h.hook("claude", "UserPromptSubmit", "r")
		h.hook("claude", "PermissionRequest", "r")
		if event == "expiry" {
			h.at(ms(timing.StaleSessionMs) + time.Second)
			h.codex("s", "peers", nil)
		} else {
			h.hook("claude", event, "r")
		}
		before := h.status("claude:r")
		h.hook("claude", "PermissionRequest", "r")
		eq(t, h.status("claude:r"), before)
		h.ag.mu.Lock()
		pending := len(h.ag.approvals["claude:r"])
		h.ag.mu.Unlock()
		if pending != 0 {
			t.Fatalf("approval left after %s", event)
		}
	}
}
