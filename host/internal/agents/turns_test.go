package agents

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/api"
)

type turnFrame struct {
	Status    int
	Body      struct{ Turns []endedTurn }
	TurnDelta struct {
		Turn *endedTurn
		Gone string
	}
}

// watchTurns opens a link and returns the snapshot and what reads the next frame.
func watchTurns(t *testing.T, h *harness) ([]endedTurn, func() turnFrame) {
	t.Helper()
	frames := make(chan turnFrame, 16)
	l := h.srv.Config.Handler.(*api.Server).OpenLink("device:turns", func(_ context.Context, frame any) error {
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		var f turnFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			return err
		}
		frames <- f
		return nil
	})
	t.Cleanup(l.Close)
	if err := l.Receive([]byte(`{"id":1,"watchTurns":{}}`)); err != nil {
		t.Fatal(err)
	}
	next := func() turnFrame {
		t.Helper()
		select {
		case f := <-frames:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("no frame about a turn")
			return turnFrame{}
		}
	}
	first := next()
	eq(t, first.Status, 200)
	return first.Body.Turns, next
}

func said(text string) map[string]any {
	return map[string]any{"stop_hook_active": false, "last_assistant_message": text}
}

func TestWatchTurns(t *testing.T) {
	for _, client := range testContract.Hook.Clients {
		t.Run(client, func(t *testing.T) {
			h := start(t)
			id := client + ":s"
			h.hook(client, "SessionStart", "s")
			turns, next := watchTurns(t, h)
			eq(t, len(turns), 0)

			h.hook(client, "UserPromptSubmit", "s")
			h.at(2 * time.Second)
			text := "Done.\n" + strings.Repeat("界", 6000) + "\nShall I go on?"
			h.hook(client, "Stop", "s", said(text))
			got := next().TurnDelta.Turn
			if got == nil {
				t.Fatal("no turn")
			}
			s := h.session(id)
			eq(t, got.Session, id)
			eq(t, got.Name, s.Name)
			eq(t, got.Machine.Hostname, s.Hostname)
			eq(t, got.Outcome, "stopped")
			eq(t, got.Text, text)
			eq(t, len(got.Sent), 0)

			// A new link gets it whole, also from the next host.
			h.restart()
			turns, next = watchTurns(t, h)
			eq(t, len(turns), 1)
			eq(t, turns[0].ID, got.ID)
			eq(t, turns[0].Text, text)
			eq(t, turns[0].EndedAt, got.EndedAt)

			h.hook(client, "UserPromptSubmit", "s")
			eq(t, next().TurnDelta.Gone, id)
			turns, _ = watchTurns(t, h)
			eq(t, len(turns), 0)
		})
	}
}

func TestTurnText(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "s")
	h.hook("claude", "UserPromptSubmit", "s")
	limit := testContract.Hook.Limits.MaxTurnTextChars
	h.hook("claude", "Stop", "s", said("start"+strings.Repeat("界", limit)+"end"))
	turns, _ := watchTurns(t, h)
	eq(t, turns[0].Text, strings.Repeat("界", limit-3)+"end")

	// A failed request to the model. A direct client has no turns here.
	h.hook("claude", "UserPromptSubmit", "s")
	h.hook("claude", "StopFailure", "s", map[string]any{"last_assistant_message": "API Error: 529"})
	h.hook(direct, "SessionStart", "d")
	h.hook(direct, "UserPromptSubmit", "d")
	h.hook(direct, "Stop", "d", said("mine"))
	turns, _ = watchTurns(t, h)
	eq(t, len(turns), 1)
	eq(t, turns[0].Outcome, "failed")
	eq(t, turns[0].Text, "API Error: 529")
}

func TestTurnOfAHeldStop(t *testing.T) {
	h := start(t, listenWait(2*time.Second))
	h.hook("codex", "SessionStart", "other")
	h.hook("claude", "SessionStart", "s")
	_, next := watchTurns(t, h)
	h.hook("claude", "UserPromptSubmit", "s")
	message := h.claude("s", "send", map[string]any{"to": "codex:other", "text": "hi"}).result["messageId"].(string)
	h.send("other", "claude:s", "one more thing", false)
	eq(t, h.hook("claude", "Stop", "s", said("not the end")).str("decision"), "block")
	h.hook("claude", "Stop", "s", map[string]any{"stop_hook_active": true, "last_assistant_message": "the end"})
	first := next().TurnDelta.Turn
	eq(t, first.Text, "the end")
	eq(t, len(first.Sent), 1)
	eq(t, first.Sent[0], message)

	// A message begins the next turn: nothing the user said, so the last text stays until that turn ends.
	waiting := h.openHook("claude", texts0BackgroundWait(), "s")
	h.untilStatus("claude:s", "listening")
	h.at(time.Second)
	h.send("other", "claude:s", "and another", false)
	contains(t, waiting.wait(t).str("wake"), "and another")
	h.hook("claude", "UserPromptSubmit", "s")
	turns, _ := watchTurns(t, h)
	eq(t, turns[0].ID, first.ID)
	h.hook("claude", "Stop", "s", said("answered"))
	second := next().TurnDelta.Turn
	eq(t, second.Text, "answered")
	eq(t, len(second.Sent), 0)
}

// Claude Code ended the Stop hook at its time limit: the turn is over, and what was said is not known.
func TestTurnOfALostStop(t *testing.T) {
	h := start(t, listenWait(5*time.Second))
	h.hook("codex", "SessionStart", "s")
	h.hook("claude", "SessionStart", "r")
	_, next := watchTurns(t, h)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"prompt_id": "p1"})
	waiting := waitAtTurnEnd(h, false)
	h.at(lostStop())
	h.send("s", "claude:r", "hi", false)
	contains(t, waiting.wait(t).str("wake"), "hi")
	got := next().TurnDelta.Turn
	eq(t, got.Session, "claude:r")
	eq(t, got.Outcome, "stopped")
	eq(t, got.Text, "")
}
