package agents

import (
	"encoding/json"
	"testing"
)

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// How the user gave each sentence is the same live, in the history and after a meeting turn on reconnect.
func TestSaidOfEachInput(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.meeting("m1", map[string]string{"codex:r": "active", "codex:s": "active"})
	_, next := openChatLive(t, h)
	for _, m := range []map[string]any{
		{"text": "Does this link work?", "requestId": "1", "said": map[string]any{"input": "spoken", "callId": "call-1", "answers": "turn-0"}},
		{"text": "https://example.com", "requestId": "2", "said": map[string]any{"input": "typed", "callId": "call-1"}},
		{"text": "old phone", "requestId": "3"},
	} {
		m["to"], m["replyInWindow"] = "codex:r", true
		eq(t, h.direct("p", "send", m).status, 200)
	}
	h.hook("codex", "UserPromptSubmit", "r")
	h.postInMeeting("m1", "codex:s", "meeting text")
	eq(t, h.hook("codex", "Stop", "r", said("It works")).str("decision"), "block")
	live := next().Turn
	want := `[{"input":"spoken","answers":"turn-0","callId":"call-1"},{"input":"typed","callId":"call-1"},null]`
	got := func(turn endedTurn) string {
		how := []*howSaid{}
		for _, in := range turn.Received {
			how = append(how, in.Said)
		}
		return asJSON(t, how)
	}
	eq(t, got(*live), want)
	h.hook("codex", "Stop", "r", map[string]any{"stop_hook_active": true, "last_assistant_message": "In the meeting"})
	meeting := next().Turn
	eq(t, meeting.MeetingRole, "member")
	eq(t, meeting.UserTurn.ID, live.ID)
	h.restart()
	frame, _ := openTurnStream(t, h)
	kept := frame.Body
	eq(t, asJSON(t, kept.PriorTurns[0].turnOrigins), asJSON(t, live.turnOrigins))
	eq(t, asJSON(t, kept.Turns[0].turnOrigins), asJSON(t, meeting.turnOrigins))
	page, _ := openChat(t, h)
	eq(t, asJSON(t, page(0).Body.Events[0].Turn.turnOrigins), asJSON(t, live.turnOrigins))
}

// A turn that the end of background work began names the user's last words, also after a restart and an interrupt.
func TestUserTurnOfBackgroundWork(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("claude", "SessionStart", "r")
	_, next := openChatLive(t, h)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "Build it", "prompt_id": "1"})
	h.hook("claude", "Stop", "r", said("Building"))
	asked := next().Prompt
	eq(t, next().Turn.UserTurn == nil, true)
	h.restart()
	_, next = openChatLive(t, h)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"background_prompt": true, "prompt_id": "2"})
	h.hook("claude", "Stop", "r", said("Built"))
	built := next().Turn
	eq(t, built.Sources[0], "system")
	eq(t, asJSON(t, built.UserTurn), `{"id":"`+asked.TurnID+`","sources":["desktop"],"received":[]}`)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "Now test it", "prompt_id": "3"})
	h.hook("claude", "Interrupt", "r", map[string]any{"prompt_id": "3"})
	again := next().Prompt
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"background_prompt": true, "prompt_id": "4"})
	h.hook("claude", "Stop", "r", said("Tested"))
	eq(t, next().Turn.UserTurn.ID, again.TurnID)
}

// A message that an AI writes to the phone in a turn says which turn, before that turn ends.
func TestTurnOfMessage(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "p")
	h.hook("claude", "SessionStart", "r")
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "Typed"})
	eq(t, h.claude("r", "send", map[string]any{"to": direct + ":p", "text": "A letter"}).status, 200)
	eq(t, h.claude("r", "broadcast", map[string]any{"text": "To all"}).status, 200)
	_, next := openChatLive(t, h)
	items := h.wokenItems("p")
	h.hook("claude", "Stop", "r", said("Done"))
	turn := next().Turn
	eq(t, len(items.Messages), 2)
	for _, m := range items.Messages {
		var of sentTurn
		if err := json.Unmarshal(m.Turn, &of); err != nil {
			t.Fatal(err)
		}
		eq(t, of.ID, turn.ID)
		eq(t, asJSON(t, of.turnOrigins), asJSON(t, turn.turnOrigins))
	}
	refused := h.claude("r", "send", map[string]any{"to": direct + ":p", "text": "x", "said": map[string]any{"input": "typed"}})
	eq(t, refused.status, 400)
}

func openChatLive(t *testing.T, h *harness) (func(int64) chatFrame, func() chatEntry) {
	t.Helper()
	page, next := openChat(t, h)
	page(0)
	return page, next
}
