package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"nexus/host/internal/api"
)

type chatFrame struct {
	Status int
	Body   struct {
		Events    []chatEntry
		More, Gap bool
		Through   int64
	}
	ChatDelta struct{ Event chatEntry }
}
type chatEntry struct {
	Seq    int64
	Prompt *struct{ ID, Session, TurnID, Text, At string }
	Turn   *endedTurn
}

func openChat(t *testing.T, h *harness) (func(int64) chatFrame, func() chatEntry) {
	t.Helper()
	frames := make(chan chatFrame, 64)
	l := h.srv.Config.Handler.(*api.Server).OpenLink("device:chat", func(_ context.Context, frame any) error {
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		var f chatFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			return err
		}
		frames <- f
		return nil
	})
	t.Cleanup(l.Close)
	next := func() chatFrame {
		t.Helper()
		select {
		case f := <-frames:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("no chat frame")
			return chatFrame{}
		}
	}
	return func(after int64) chatFrame {
		t.Helper()
		if err := l.Receive([]byte(fmt.Sprintf(`{"id":1,"watchChat":{"after":%d}}`, after))); err != nil {
			t.Fatal(err)
		}
		f := next()
		eq(t, f.Status, 200)
		return f
	}, func() chatEntry { return next().ChatDelta.Event }
}

func TestChatReplay(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "r")
	page, next := openChat(t, h)
	eq(t, len(page(0).Body.Events), 0)
	for _, text := range []string{"First", "More"} {
		h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": text})
	}
	h.hook("claude", "Stop", "r", said("answer"))
	first, second, answer := next(), next(), next()
	eq(t, first.Prompt.Text, "First")
	eq(t, second.Prompt.Text, "More")
	eq(t, first.Prompt.TurnID, answer.Turn.ID)
	eq(t, second.Prompt.TurnID, answer.Turn.ID)
	eq(t, answer.Turn.Sources[0], "desktop")
	if first.Prompt.ID == second.Prompt.ID || first.Prompt.At == "" {
		t.Fatal("missing prompt identity")
	}
	for i := 0; i < 9; i++ {
		h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "again"})
		h.hook("claude", "Stop", "r", said("another"))
	}
	h.restart()
	page, next = openChat(t, h)
	a := page(second.Seq).Body
	eq(t, a.More, true)
	eq(t, len(a.Events), 16)
	eq(t, a.Events[0].Turn.ID, answer.Turn.ID)
	b := page(a.Through).Body
	eq(t, b.More, false)
	eq(t, len(b.Events), 3)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "last"})
	eq(t, next().Seq, b.Through+1)
}

func TestChatHeldStop(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("claude", "SessionStart", "r")
	page, next := openChat(t, h)
	page(0)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "Desktop"})
	receipt := h.direct("p", "send", map[string]any{"to": "claude:r", "text": "Phone", "requestId": "mobile", "replyInWindow": true})
	eq(t, receipt.status, 200)
	block := h.hook("claude", "Stop", "r", said("desktop answer"))
	contains(t, block.str("reason"), texts.WindowReplyInstruction)
	h.hook("claude", "Stop", "r", map[string]any{"stop_hook_active": true, "last_assistant_message": "phone answer"})
	p, a, b := next(), next(), next()
	eq(t, p.Prompt.TurnID, a.Turn.ID)
	eq(t, a.Turn.Text, "desktop answer")
	eq(t, b.Turn.Text, "phone answer")
	eq(t, b.Turn.Sources[0], "phone")
	eq(t, b.Turn.Received[0].MessageID, receipt.result["messageId"].(string))
	eq(t, b.Turn.Received[0].RequestID, "mobile")
	eq(t, b.Turn.Received[0].ReplyInWindow, true)
	if a.Turn.ID == b.Turn.ID {
		t.Fatal("two segments share an id")
	}
}

func TestChatBroadcast(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook(direct, "SessionStart", "other")
	for _, s := range []string{"a", "b"} {
		h.hook("codex", "SessionStart", s)
	}
	receipt := h.direct("p", "broadcast", map[string]any{"text": "together", "requestId": "group", "expectsReply": true, "replyInWindow": true})
	eq(t, receipt.status, 200)
	for _, s := range []string{"a", "b"} {
		prompt := h.hook("codex", "UserPromptSubmit", s, map[string]any{"user_prompt": "more"})
		contains(t, prompt.context(), texts.WindowReplyInstruction)
		h.hook("codex", "Stop", s, said(s))
	}
	msg := h.direct("other", "read", nil).result["messages"].([]any)[0].(map[string]any)
	eq(t, msg["expectsReply"], any(true))
	eq(t, msg["replyInWindow"], any(nil))
	page, _ := openChat(t, h)
	all := page(0).Body.Events
	eq(t, len(all), 4)
	for _, i := range []int{1, 3} {
		turn := all[i].Turn
		eq(t, turn.Session, "codex:"+turn.Text)
		eq(t, len(turn.Sources), 2)
		eq(t, turn.Received[0].MessageID, receipt.result["broadcastId"].(string))
		eq(t, turn.Received[0].Kind, "broadcast")
	}
}

func TestChatOneAnswer(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "First"})
	h.direct("p", "send", map[string]any{"to": "claude:r", "text": "Second", "requestId": "req", "replyInWindow": true})
	tool := h.hook("claude", "PostToolUse", "r")
	if tool != nil {
		t.Fatalf("window message shown before its own turn: %v", tool)
	}
	contains(t, h.hook("claude", "Stop", "r", said("A")).str("reason"), "Second")
}

func TestChatOrigins(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "r")
	h.meeting("m1", map[string]string{"codex:r": "active"})
	h.exec("INSERT INTO agent_notices (session_id,text,created_at) VALUES ('codex:r','notice','x')")
	h.send("s", "codex:r", "one", false)
	h.postInMeeting("m1", "codex:s", "meeting text")
	h.direct("p", "send", map[string]any{"to": "codex:r", "text": "question", "requestId": "mobile", "replyInWindow": true})
	_, next := watchTurns(t, h)
	h.hook("codex", "Stop", "r", said("done"))
	eq(t, next().TurnDelta.Turn.Sources[0], "unknown")
	messages := h.codex("r", "read", nil).result["messages"].([]any)
	eq(t, len(messages), 2)
	for _, m := range messages {
		item := m.(map[string]any)
		if item["text"] == "question" {
			eq(t, item["replyInWindow"], any(true))
			eq(t, item["expectsReply"], any(false))
		}
	}
	h.hook("codex", "Stop", "r", map[string]any{"stop_hook_active": true, "last_assistant_message": "answer"})
	delta := next().TurnDelta.Turn
	h.restart()
	turns, _ := watchTurns(t, h)
	page, _ := openChat(t, h)
	for _, turn := range []*endedTurn{delta, &turns[0], page(0).Body.Events[1].Turn} {
		eq(t, turn.ID, delta.ID)
		eq(t, len(turn.Received), 2)
		eq(t, len(turn.Sources), 4)
		for _, want := range []string{"meeting", "system", "agent", "phone"} {
			contains(t, fmt.Sprint(turn.Sources), want)
		}
	}
}

func TestChatGap(t *testing.T) {
	h := start(t)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "old"})
	h.exec("DELETE FROM chat_events")
	h.exec("UPDATE sqlite_sequence SET seq=4096 WHERE name='chat_events'")
	h.hook("claude", "Stop", "r", said("new"))
	for _, after := range []int64{1, 5000} {
		page, _ := openChat(t, h)
		data := page(after).Body
		eq(t, data.Gap, true)
		eq(t, len(data.Events), 1)
		eq(t, data.Through, int64(4097))
	}
}

func TestChatInterrupt(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "UserPromptSubmit", "r", map[string]any{"user_prompt": "first", "prompt_id": "p1"})
	h.send("r", "codex:s", "old", false)
	h.hook("codex", "Interrupt", "r", map[string]any{"prompt_id": "p1"})
	h.hook("codex", "UserPromptSubmit", "r", map[string]any{"user_prompt": "second", "prompt_id": "p2"})
	h.hook("codex", "Stop", "r", said("new"))
	page, _ := openChat(t, h)
	events := page(0).Body.Events
	eq(t, len(events), 3)
	eq(t, events[2].Turn.ID, events[1].Prompt.TurnID)
	eq(t, len(events[2].Turn.Sent), 0)
}

func TestChatBusyBroadcast(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "Desktop"})
	h.direct("p", "broadcast", map[string]any{"text": "Phone", "requestId": "q", "replyInWindow": true})
	contains(t, h.hook("claude", "Stop", "r", said("desktop answer")).str("reason"), "Phone")
}
