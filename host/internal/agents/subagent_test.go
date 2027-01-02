package agents

import (
	"context"
	"testing"
	"time"

	"nexus/host/internal/api"
)

// A sub-agent shares its conversation's session. Claude Code and Codex name it
// in the hook input (agent_id); Codex also in the tool call (threadId differs
// from sessionId). What is addressed to the conversation stays out of its reach.

// subagent is the hook input of a tool call a sub-agent makes.
var subagent = map[string]any{"agent_id": "agent-1", "tool_name": "Bash"}

func TestSubagentToolCallIsToldNothing(t *testing.T) {
	for _, client := range []string{"claude", "codex"} {
		t.Run(client, func(t *testing.T) {
			h := start(t)
			h.hook("codex", "SessionStart", "s")
			h.hook(client, "SessionStart", "r")
			h.hook(client, "UserPromptSubmit", "r")
			id := h.send("s", client+":r", "check the logs", false)
			if out := h.hook(client, "PostToolUse", "r", subagent); out != nil {
				t.Fatalf("a sub-agent's tool call was told %v", out)
			}
			// Not announced: the conversation's own tool call shows it as new.
			eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread' AND notified_at IS NULL", id), 1)
			eq(t, h.status(client+":r"), "working")
			contains(t, h.hook(client, "PostToolUse", "r").context(), "check the logs")
		})
	}
}

func TestSubagentToolCallIsToldNoMeetingNews(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "a")
	h.hook("claude", "SessionStart", "b")
	h.meeting("m1", map[string]string{"codex:a": "active", "claude:b": "active"})
	h.hook("claude", "UserPromptSubmit", "b")
	h.postInMeeting("m1", "codex:a", "while you work")
	if out := h.hook("claude", "PostToolUse", "b", subagent); out != nil {
		t.Fatalf("a sub-agent's tool call was told %v", out)
	}
	contains(t, h.hook("claude", "PostToolUse", "b").context(), "\nwhile you work\n")
}

func TestSubagentCannotReadOrAnswer(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	h.hook("codex", "SessionStart", "x")
	claudeSub := func(tool string, args map[string]any) toolReply {
		id := "toolu_sub_" + tool
		h.hook("claude", "PreToolUse", "r", map[string]any{"tool_use_id": id, "tool_name": "mcp__n2n-nexus__" + tool, "agent_id": "agent-1"})
		return h.call(map[string]any{"client": "claude", "toolUseId": id}, tool, args)
	}
	codexSub := func(tool string, args map[string]any) toolReply {
		return h.call(map[string]any{"client": "codex", "sessionId": "x", "threadId": "thread-child"}, tool, args)
	}
	forClaude := h.send("s", "claude:r", "for claude", false)
	forCodex := h.send("s", "codex:x", "for codex", false)

	for name, c := range map[string]struct {
		sub func(string, map[string]any) toolReply
		id  string
	}{"claude": {claudeSub, forClaude}, "codex": {codexSub, forCodex}} {
		for tool, args := range map[string]map[string]any{
			"read":  nil,
			"reply": {"messageId": c.id, "text": "answered by a sub-agent", "expectsReply": false},
		} {
			r := c.sub(tool, args)
			if r.status != 400 {
				t.Fatalf("%s sub-agent %s: status %d, result %v", name, tool, r.status, r.result)
			}
			eq(t, r.error, texts.SubagentError)
		}
		eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE id = ? AND status = 'unread'", c.id), 1)
	}
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE from_id IN ('claude:r', 'codex:x')"), 0)

	// The conversation itself still reads and answers; Codex's own calls carry its session id as the thread.
	eq(t, h.claude("r", "reply", map[string]any{"messageId": forClaude, "text": "on it", "expectsReply": false}).status, 200)
	own := h.call(map[string]any{"client": "codex", "sessionId": "x", "threadId": "x"}, "read", nil)
	eq(t, own.status, 200)
	eq(t, len(own.result["messages"].([]any)), 1)

	// A sub-agent may still send: that speaks for the conversation, it takes nothing from it.
	eq(t, claudeSub("send", map[string]any{"to": "codex:s", "text": "from the sub-agent", "notifyWhenIdle": false}).status, 200)
	eq(t, codexSub("peers", nil).status, 200)
}

// An Antigravity sub-agent is a conversation of its own whose calls name its root
// conversation (rootSessionId): they act for that session as a sub-agent.
func TestAntigravitySubConversationIsASubagent(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("antigravity", "SessionStart", "g")
	id := h.send("s", "antigravity:g", "for the conversation", false)
	sub := func(tool string, args map[string]any) toolReply {
		return h.call(map[string]any{"client": "antigravity", "sessionId": "g-sub", "rootSessionId": "g"}, tool, args)
	}
	for tool, args := range map[string]map[string]any{
		"read":  nil,
		"reply": {"messageId": id, "text": "answered by a sub-agent", "expectsReply": false},
	} {
		r := sub(tool, args)
		if r.status != 400 {
			t.Fatalf("sub-conversation %s: status %d, result %v", tool, r.status, r.result)
		}
		eq(t, r.error, texts.SubagentError)
	}
	eq(t, sub("peers", nil).status, 200)
	eq(t, h.count("SELECT COUNT(*) FROM agent_sessions WHERE id = 'antigravity:g-sub'"), 0)
	own := h.call(map[string]any{"client": "antigravity", "sessionId": "g", "rootSessionId": "g"}, "read", nil)
	eq(t, own.status, 200)
	eq(t, len(own.result["messages"].([]any)), 1)
}

// The chat and meeting tools learn from Identity that a sub-agent calls, whether
// or not the server already resolved the caller's session (Call.Session).
func TestIdentityNamesASubagent(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "c1")
	h.hook("claude", "PreToolUse", "c1", map[string]any{"tool_use_id": "toolu_main", "tool_name": "mcp__n2n-nexus__peers"})
	h.hook("claude", "PreToolUse", "c1", map[string]any{"tool_use_id": "toolu_sub", "tool_name": "mcp__n2n-nexus__peers", "agent_id": "agent-1"})
	h.hook("codex", "SessionStart", "x1")
	for name, c := range map[string]struct {
		caller  *api.Caller
		session string
		want    bool
	}{
		"claude conversation":  {&api.Caller{Client: "claude", ToolUseID: "toolu_main"}, "claude:c1", false},
		"claude sub-agent":     {&api.Caller{Client: "claude", ToolUseID: "toolu_sub"}, "claude:c1", true},
		"codex without thread": {&api.Caller{Client: "codex", SessionID: "x1"}, "codex:x1", false},
		"codex own thread":     {&api.Caller{Client: "codex", SessionID: "x1", ThreadID: "x1"}, "codex:x1", false},
		"codex sub-agent":      {&api.Caller{Client: "codex", SessionID: "x1", ThreadID: "thread-child"}, "codex:x1", true},
	} {
		for _, resolved := range []string{"", c.session} {
			id, err := h.ag.Identity(api.Call{Ctx: context.Background(), InstanceID: "mcp-1", Caller: c.caller, Session: resolved})
			if err != nil || id.Kind != api.IdentitySession || id.ID != c.session || id.Subagent != c.want {
				t.Fatalf("%s (Call.Session %q): %+v %v, want sub-agent %v", name, resolved, id, err, c.want)
			}
		}
	}
	// No session behind the caller: an instance, never a sub-agent.
	id, err := h.ag.Identity(api.Call{Ctx: context.Background(), InstanceID: "mcp-2", Caller: &api.Caller{Client: "codex", SessionID: "unknown", ThreadID: "t"}})
	if err != nil || id.Kind != api.IdentityInstance || id.Subagent {
		t.Fatalf("unknown session: %+v %v", id, err)
	}
}

// A sub-agent that goes on in the background after the turn has ended is no activity of the conversation:
// a message still wakes it.
func TestBackgroundSubagentKeepsTheWait(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	prompt(h, "claude", "r", "Have it checked")
	h.hook("claude", "Stop", "r", finished("Waiting for the agent"))
	wait := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.hook("claude", "PreToolUse", "r", map[string]any{"tool_use_id": "toolu_bg", "tool_name": "mcp__n2n-nexus__peers", "agent_id": "agent-1"})
	h.hook("claude", "PostToolUse", "r", subagent)
	eq(t, h.status("claude:r"), "listening")
	eq(t, h.codex("s", "send", map[string]any{"to": "claude:r", "text": "Are you there?"}).status, 200)
	contains(t, wait.wait(t).str("wake"), "Are you there?")
	// Woken: now its tool calls are part of a turn.
	h.hook("claude", "PostToolUse", "r", subagent)
	eq(t, h.status("claude:r"), "working")
}

// The same after a restart of the host, when the sub-agent is the first to be heard of. In a turn that goes on
// its tool calls still show that the conversation works.
func TestBackgroundSubagentAfterRestart(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	prompt(h, "claude", "r", "Have it checked")
	h.restart()
	h.hook("claude", "PostToolUse", "r", subagent)
	eq(t, h.status("claude:r"), "working")
	h.hook("claude", "Stop", "r", finished("Waiting for the agent"))
	h.restart()
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "PostToolUse", "r", subagent)
	wait := h.openHook("claude", texts0BackgroundWait(), "r")
	h.untilStatus("claude:r", "listening")
	h.hook("claude", "PostToolUse", "r", subagent)
	eq(t, h.codex("s", "send", map[string]any{"to": "claude:r", "text": "Are you there?"}).status, 200)
	contains(t, wait.wait(t).str("wake"), "Are you there?")
}
