package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

type chatPage struct {
	Events    []chatEntry
	More, Gap bool
	Through   int64
}

func (p *testPhone) chat(key string, args map[string]any) chatPage {
	p.t.Helper()
	var page chatPage
	if err := json.Unmarshal(p.request(key, args, 200), &page); err != nil {
		p.t.Fatal(err)
	}
	return page
}

func numbers(events []chatEntry) string {
	var out []string
	for _, e := range events {
		out = append(out, fmt.Sprint(e.Seq))
	}
	return strings.Join(out, ",")
}

// The chat can be read again for three days. After that an old cursor is told of the gap once, also when nothing is left.
func TestChatIsKeptForThreeDays(t *testing.T) {
	h := start(t)
	hook := func(session, event string, in map[string]any) { h.t.Helper(); h.hook("claude", event, session, in) }
	hook("a", "UserPromptSubmit", map[string]any{"user_prompt": "one"})
	hook("a", "Stop", said("two"))
	h.at(48 * time.Hour)
	hook("b", "UserPromptSubmit", map[string]any{"user_prompt": "three"})
	watch := func(args map[string]any) chatPage {
		t.Helper()
		return dialPhone(t, h, "p", nil).chat("watchChat", args)
	}
	clean := func() {
		t.Helper()
		if _, err := h.ag.Cleanup(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	}
	clean()
	eq(t, numbers(watch(map[string]any{}).Events), "1,2,3")
	h.at(73 * time.Hour)
	clean()
	page := watch(map[string]any{"after": 1})
	eq(t, page.Gap, true)
	eq(t, numbers(page.Events), "3")
	eq(t, watch(map[string]any{"after": 2}).Gap, false)
	h.at(200 * time.Hour)
	clean()
	page = watch(map[string]any{"after": 1})
	eq(t, page.Gap, true)
	eq(t, page.Through, int64(3))
	eq(t, watch(map[string]any{"after": 3}).Gap, false)
	page = watch(map[string]any{"recent": 5})
	eq(t, page.Gap, false)
	eq(t, page.Through, int64(3))
}

func TestChatRecentAndHistory(t *testing.T) {
	h := start(t)
	for i := range 4 {
		h.hook("claude", "UserPromptSubmit", "a", map[string]any{"user_prompt": fmt.Sprint("a", i)})
		h.hook("claude", "UserPromptSubmit", "b", map[string]any{"user_prompt": fmt.Sprint("b", i)})
	}
	p := dialPhone(t, h, "p", nil)
	p.request("watchChat", map[string]any{"after": 1, "recent": 2}, 400)
	p.request("watchChat", map[string]any{"recent": 0}, 400)
	page := p.chat("watchChat", map[string]any{"recent": 2})
	eq(t, numbers(page.Events), "7,8")
	eq(t, page.Gap, false)
	eq(t, page.More, false)
	old := p.chat("chatHistory", map[string]any{"session": "claude:a", "limit": 3})
	eq(t, numbers(old.Events), "3,5,7")
	eq(t, old.More, true)
	old = p.chat("chatHistory", map[string]any{"session": "claude:a", "before": 3})
	eq(t, numbers(old.Events), "1")
	eq(t, old.More, false)
	p.request("chatHistory", map[string]any{"session": "claude:a", "limit": 65}, 400)
}

// A phone that lost its link, or whose host started anew, learns what became of what it sent and sends nothing twice.
func TestRequestStateAfterReconnect(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "x")
	prompt(h, "claude", "a", "Work")
	prompt(h, "claude", "b", "Work")
	caller := map[string]any{"client": direct, "sessionId": "x"}
	call := func(p *testPhone, tool string, args map[string]any) {
		t.Helper()
		p.request("call", map[string]any{"tool": tool, "instanceId": "i", "caller": caller, "args": args}, 200)
	}
	hello := map[string]any{"to": "claude:a", "text": "Hello", "requestId": "m"}
	p := dialPhone(t, h, "p", nil)
	call(p, "send", hello)
	call(p, "send", map[string]any{"to": "claude:b", "text": "Hello", "requestId": "late"})
	call(p, "broadcast", map[string]any{"text": "All", "requestId": "g"})
	call(p, "assign_task", map[string]any{"to": "claude:b", "brief": "Do it", "requestId": "t"})
	h.restart()
	ask := func(p *testPhone) string {
		t.Helper()
		var body struct{ Requests []requestState }
		if err := json.Unmarshal(p.request("requestState", map[string]any{"caller": caller, "requestIds": []string{"m", "late", "g", "t", "none"}}, 200), &body); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range body.Requests {
			s := strings.TrimSpace(r.Kind + " " + r.State)
			for _, to := range r.Recipients {
				s += " " + to.Session + "=" + to.State
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	p = dialPhone(t, h, "p", nil)
	eq(t, ask(p), "send waiting, send waiting, broadcast claude:a=waiting claude:b=waiting, task accepted, unknown")
	h.hook("claude", "PostToolUse", "a", map[string]any{"tool_name": "Read", "tool_use_id": "t"})
	eq(t, strings.Join(p.sync().receipts, ","), "taken")
	again := dialPhone(t, h, "q", nil)
	call(again, "send", hello)
	eq(t, strings.Join(again.sync().receipts, ","), "taken")
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE request_id='m'"), 1)
	h.at(25 * time.Hour)
	if _, err := h.ag.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	eq(t, strings.Join(p.sync().receipts, ","), "taken,expired")
	contains(t, ask(again), "send taken, send expired")
	p.request("requestState", map[string]any{"caller": caller, "requestIds": []string{}}, 400)
}

// A link that has ended is told nothing more, and one that asks twice is told once.
func TestReceiptsEndWithTheirLink(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "x")
	prompt(h, "claude", "a", "Work")
	caller := map[string]any{"client": direct, "sessionId": "x"}
	ask := func(p *testPhone) {
		p.request("requestState", map[string]any{"caller": caller, "requestIds": []string{"m"}}, 200)
	}
	following := func(want int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			h.ag.mu.Lock()
			n := 0
			for _, links := range h.ag.receipts {
				n += len(links)
			}
			h.ag.mu.Unlock()
			if n == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d links follow the message, want %d", n, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	p := dialPhone(t, h, "p", nil)
	p.request("call", map[string]any{"tool": "send", "instanceId": "i", "caller": caller, "args": map[string]any{"to": "claude:a", "text": "Hello", "requestId": "m"}}, 200)
	for range 3 {
		p.conn.CloseNow()
		following(0)
		p = dialPhone(t, h, "p", nil)
		ask(p)
		ask(p)
		following(1)
	}
	p.sync()
	p.receipts = nil
	prompt(h, "claude", "a", "More")
	eq(t, strings.Join(p.sync().receipts, ","), "taken")
	following(0)
}
