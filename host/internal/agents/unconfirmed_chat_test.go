package agents

import (
	"fmt"
	"strings"
	"testing"
)

// chat calls a chat or meeting tool as the direct session app; confirm asks to confirm the answer.
func (h *harness) chat(tool string, args map[string]any, confirm bool) map[string]any {
	h.t.Helper()
	status, payload, err := h.post(h.t.Context(), "/api/tools/call", map[string]any{"tool": tool, "args": args,
		"caller": map[string]any{"client": direct, "sessionId": "app"}, "confirm": confirm})
	if err != nil || status != 200 {
		h.t.Fatalf("%s: %d %v %v", tool, status, payload, err)
	}
	return payload["result"].(map[string]any)
}

func (h *harness) confirms(answer map[string]any) {
	h.t.Helper()
	id, _ := answer["dispatchId"].(string)
	if id == "" {
		h.t.Fatalf("no dispatchId: %v", answer)
	}
	h.hook(direct, "WakeResult", "app", wakeResult(id, true))
}

// textsOf are the texts of the messages in an answer, joined.
func textsOf(answer map[string]any, field string) string {
	var texts []string
	list, _ := answer[field].([]any)
	for _, m := range list {
		texts = append(texts, m.(map[string]any)["text"].(string))
	}
	return strings.Join(texts, ",")
}

// The global chat, a meeting that app takes part in, and one that it only reads.
func TestChatThatIsNotConfirmedIsUnreadAgain(t *testing.T) {
	for _, where := range []string{"", "member", "visitor"} {
		for name, lose := range losses {
			t.Run(where+" "+name, func(t *testing.T) {
				h := start(t)
				directSession(t, h)
				args := map[string]any{}
				post := func(text string) {
					t.Helper()
					eq(t, h.codex("s", "send_message", map[string]any{"message": text, "global": true}).status, 200)
				}
				if where != "" {
					members := map[string]string{}
					if where == "member" {
						members[direct+":app"] = "active"
					}
					h.meeting("m", members)
					args["meetingId"] = "m"
					post = func(text string) { h.postInMeeting("m", "codex:s", text) }
				}
				h.chat("read_messages", args, true) // the first read of the global chat starts there
				post("one")
				h.confirms(h.chat("read_messages", args, true))
				post("two")
				post("three")
				one := map[string]any{"count": 1}
				for k, v := range args {
					one[k] = v
				}
				eq(t, textsOf(h.chat("read_messages", one, true), "messages"), "two")
				eq(t, textsOf(h.chat("read_messages", args, true), "messages"), "three")
				if again := h.chat("read_messages", args, true); again["count"] != 0.0 || again["dispatchId"] != nil {
					t.Fatalf("read again: %v", again)
				}
				lose(h)
				eq(t, textsOf(h.chat("read_messages", args, true), "messages"), "two,three")
			})
		}
	}
}

// A refused send_message or stance brings what is unread; the withdrawal of a stance goes through with it.
func TestUnreadOfARefusalThatIsNotConfirmedComesAgain(t *testing.T) {
	calls := map[string]func(h *harness, draft any) map[string]any{
		"send_message": func(h *harness, _ any) map[string]any {
			return h.chat("send_message", map[string]any{"meetingId": "m", "message": "mine"}, true)
		},
		"endorse": func(h *harness, draft any) map[string]any {
			return h.chat("stance", map[string]any{"meetingId": "m", "messageId": draft, "stance": "endorse"}, true)
		},
		"withdraw": func(h *harness, draft any) map[string]any {
			return h.chat("stance", map[string]any{"meetingId": "m", "messageId": draft, "stance": "withdraw"}, true)
		},
	}
	for call, do := range calls {
		for name, lose := range losses {
			t.Run(call+" "+name, func(t *testing.T) {
				h := start(t)
				directSession(t, h)
				h.meeting("m", map[string]string{direct + ":app": "active"})
				read := map[string]any{"meetingId": "m"}
				draft := h.codex("s", "send_message", map[string]any{"meetingId": "m", "message": "draft", "draft": true}).result["messageId"]
				h.confirms(h.chat("read_messages", read, true))
				eq(t, h.chat("stance", map[string]any{"meetingId": "m", "messageId": draft, "stance": "endorse"}, true)["dispatchId"], nil)
				h.postInMeeting("m", "codex:s", "one")
				lost := do(h, draft)
				eq(t, textsOf(lost, "unread"), "one")
				if lost["dispatchId"] == nil {
					t.Fatalf("no dispatchId: %v", lost)
				}
				lose(h)
				again := h.chat("read_messages", read, true)
				eq(t, textsOf(again, "messages"), "one")
				h.confirms(again)
			})
		}
	}
}

// The next message after a refusal goes through, whatever became of the refusal's answer.
func TestTheNextMessageAfterARefusalGoesThrough(t *testing.T) {
	mine := map[string]any{"meetingId": "m", "message": "mine"}
	for _, after := range []string{"confirmed", "not confirmed", "lost"} {
		t.Run(after, func(t *testing.T) {
			h := start(t)
			directSession(t, h)
			h.meeting("m", map[string]string{direct + ":app": "active"})
			h.postInMeeting("m", "codex:s", "one")
			refused := h.chat("send_message", mine, true)
			eq(t, refused["refused"], true)
			unread := "two"
			switch after {
			case "confirmed":
				h.confirms(refused)
			case "lost":
				h.ag.LinkClosed(h.link.Load())
				unread = "one,two"
			}
			h.postInMeeting("m", "codex:s", "two")
			eq(t, h.chat("send_message", mine, true)["ok"], true)
			eq(t, textsOf(h.chat("read_messages", map[string]any{"meetingId": "m"}, true), "messages"), unread)
			// It let one message through, not a second.
			h.postInMeeting("m", "codex:s", "three")
			eq(t, h.chat("send_message", mine, true)["refused"], true)
		})
	}
}

// Who does not ask to confirm keeps what it had, and an adapter without a session cannot ask.
func TestChatWithoutConfirmation(t *testing.T) {
	h := start(t)
	directSession(t, h)
	h.meeting("m", map[string]string{direct + ":app": "active"})
	read := map[string]any{"meetingId": "m"}
	h.postInMeeting("m", "codex:s", "one")
	if got := h.chat("read_messages", read, false); got["count"] != 1.0 || got["dispatchId"] != nil {
		t.Fatalf("read: %v", got)
	}
	h.postInMeeting("m", "codex:s", "two")
	if got := h.chat("send_message", map[string]any{"meetingId": "m", "message": "mine"}, false); got["refused"] != true || got["dispatchId"] != nil {
		t.Fatalf("send_message: %v", got)
	}
	h.ag.LinkClosed(h.link.Load())
	eq(t, h.chat("read_messages", read, false)["count"], 0.0)
	_, payload, err := h.post(t.Context(), "/api/tools/call", map[string]any{"tool": "read_messages", "args": read, "instanceId": "i", "confirm": true})
	if err != nil {
		t.Fatal(err)
	}
	if got := payload["result"].(map[string]any); got["count"] != 2.0 || got["dispatchId"] != nil {
		t.Fatalf("an instance: %v", got)
	}
}

// What was confirmed later stays read when an earlier answer or wake is taken back, in whichever order.
func TestTakenBackReadingKeepsWhatWasConfirmedLater(t *testing.T) {
	h := start(t)
	directSession(t, h)
	h.meeting("m", map[string]string{direct + ":app": "async"})
	read := map[string]any{"meetingId": "m"}
	var answers []map[string]any
	for i := range 4 {
		h.postInMeeting("m", "codex:s", fmt.Sprint(i))
		answers = append(answers, h.chat("read_messages", read, true))
	}
	h.confirms(answers[1])
	h.confirms(answers[3])
	h.hook(direct, "WakeResult", "app", wakeResult(answers[0]["dispatchId"].(string), false))
	h.hook(direct, "WakeResult", "app", wakeResult(answers[2]["dispatchId"].(string), false))
	h.postInMeeting("m", "codex:s", "4")
	// Reading past them is taken back too, twice.
	for range 2 {
		again := h.chat("read_messages", read, true)
		eq(t, textsOf(again, "messages"), "0,2,4")
		h.hook(direct, "WakeResult", "app", wakeResult(again["dispatchId"].(string), false))
	}
	out := h.hook(direct, "PostToolUse", "app", confirmed)
	if ids := fmt.Sprint(out["messageIds"]); ids != "[m/1 m/3 m/5]" {
		t.Fatalf("told again: %v", ids)
	}
	h.confirms(out)
	if got := h.chat("read_messages", read, true); got["count"] != 0.0 {
		t.Fatalf("read again: %v", got)
	}
}
