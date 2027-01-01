package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/api"
)

type turnFrame struct {
	Status    int
	Body      struct{ Turns, PriorTurns []endedTurn }
	TurnDelta struct {
		Turn *endedTurn
		Gone string
	}
}

// watchTurns opens a link and returns the snapshot and what reads the next frame.
func watchTurns(t *testing.T, h *harness) ([]endedTurn, func() turnFrame) {
	first, next := openTurnStream(t, h)
	return first.Body.Turns, next
}

func openTurnStream(t *testing.T, h *harness) (turnFrame, func() turnFrame) {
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
	return first, next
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
	eq(t, first.Text, "not the end")
	eq(t, len(first.Sent), 1)
	eq(t, first.Sent[0], message)
	first = next().TurnDelta.Turn
	eq(t, first.Text, "the end")
	eq(t, len(first.Sent), 0)
	eq(t, first.Sources[0], "agent")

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

// A meeting wake can reach Stop directly (Claude) or start a new prompt (Codex).
func TestMeetingTurnRole(t *testing.T) {
	for _, test := range []struct {
		client, role string
		submit       bool
	}{
		{"claude", "member", false}, {"codex", "member", true}, {"codex", "seat", true},
	} {
		t.Run(test.client+"/"+test.role, func(t *testing.T) {
			h := start(t)
			id := test.client + ":r"
			h.hook(test.client, "SessionStart", "r")
			h.meeting("m", map[string]string{id: "active"})
			if test.role == "seat" {
				h.exec("UPDATE meetings SET seat_member_id=? WHERE id='m'", id)
			}
			_, next := watchTurns(t, h)
			h.postInMeeting("m", "codex:s", "issue")
			contains(t, h.openHook(test.client, texts0BackgroundWait(), "r").wait(t).str("wake"), "Topic m")
			if test.submit {
				h.hook(test.client, "UserPromptSubmit", "r")
			}
			h.hook(test.client, "Stop", "r", said("Choose A or B?"))
			got := next().TurnDelta.Turn
			eq(t, got.MeetingRole, test.role)
			h.hook(test.client, "UserPromptSubmit", "r")
			eq(t, next().TurnDelta.Gone, id)
			h.hook(test.client, "Stop", "r", said("private question"))
			turns, _ := watchTurns(t, h)
			eq(t, turns[0].MeetingRole, "")
			eq(t, turns[0].Text, "private question")
		})
	}
}

func TestMeetingHeldStopPreservesQuestion(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "r")
	h.meeting("m", map[string]string{"claude:r": "active"})
	_, next := watchTurns(t, h)
	h.hook("claude", "UserPromptSubmit", "r", map[string]any{"user_prompt": "Review"})
	h.postInMeeting("m", "codex:s", "discuss")
	eq(t, h.hook("claude", "Stop", "r", said("Keep this change?")).str("decision"), "block")
	h.hook("claude", "Stop", "r", map[string]any{"stop_hook_active": true, "last_assistant_message": "No comment"})
	question := next().TurnDelta.Turn
	eq(t, question.Text, "Keep this change?")
	eq(t, question.MeetingRole, "")
	eq(t, next().TurnDelta.Turn.MeetingRole, "member")
	// After a seat transfer a meeting reply must still preserve the private question.
	h.exec("UPDATE meetings SET seat_member_id='claude:r' WHERE id='m'")
	h.postInMeeting("m", "codex:s", "more")
	h.openHook("claude", texts0BackgroundWait(), "r").wait(t)
	h.hook("claude", "Stop", "r", said("Another reply"))
	h.restart()
	first, next := openTurnStream(t, h)
	eq(t, len(first.Body.Turns), 1)
	eq(t, first.Body.Turns[0].Text, "Another reply")
	eq(t, first.Body.Turns[0].MeetingRole, "seat")
	eq(t, len(first.Body.PriorTurns), 1)
	eq(t, first.Body.PriorTurns[0].ID, question.ID)
	eq(t, first.Body.PriorTurns[0].Sources[0], "desktop")
	eq(t, first.Body.Turns[0].Sources[0], "meeting")
	eq(t, first.Body.PriorTurns[0].Text, question.Text)
	eq(t, first.Body.PriorTurns[0].MeetingRole, "")
	eq(t, first.Body.PriorTurns[0].EndedAt, question.EndedAt)
	h.hook("claude", "UserPromptSubmit", "r")
	eq(t, next().TurnDelta.Gone, "claude:r")
	after, _ := openTurnStream(t, h)
	eq(t, len(after.Body.PriorTurns)+len(after.Body.Turns), 0)
}

func TestMeetingTurnWithDirectMessage(t *testing.T) {
	for _, when := range []string{"wake", "during", "read", "hold"} {
		t.Run(when, func(t *testing.T) {
			h := start(t)
			h.hook("claude", "SessionStart", "r")
			h.hook("codex", "SessionStart", "s")
			h.meeting("m", map[string]string{"claude:r": "active"})
			h.postInMeeting("m", "codex:s", "news")
			send := func() { h.send("s", "claude:r", "private", false) }
			if when == "wake" {
				send()
			}
			h.openHook("claude", texts0BackgroundWait(), "r").wait(t)
			h.hook("claude", "UserPromptSubmit", "r")
			if when != "wake" {
				send()
			}
			switch when {
			case "during":
				h.hook("claude", "PostToolUse", "r")
			case "read":
				h.claude("r", "read", nil)
			case "hold":
				eq(t, h.hook("claude", "Stop", "r", said("meeting")).str("decision"), "block")
			}
			h.hook("claude", "Stop", "r", map[string]any{"stop_hook_active": true, "last_assistant_message": "private answer"})
			turns, _ := watchTurns(t, h)
			eq(t, turns[0].Text, "private answer")
			eq(t, turns[0].MeetingRole, "")
		})
	}
}

func TestTurnImages(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "s")
	_, next := watchTurns(t, h)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(h.srv.URL+"/api/attachments", "application/octet-stream", &picture)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var upload struct {
		ID string `json:"attachmentId"`
	}
	if err := json.NewDecoder(res.Body).Decode(&upload); err != nil {
		t.Fatal(err)
	}
	h.hook("claude", "UserPromptSubmit", "s")
	stop := said("[One](a.png) or [Two](b.png)?")
	stop["images"] = []any{
		map[string]any{"name": "One", "filename": "a.png", "attachmentId": upload.ID},
		map[string]any{"name": "Two", "filename": "b.png"},
	}
	h.hook("claude", "Stop", "s", stop)
	want := []turnImage{{Name: "One", AttachmentID: upload.ID, Width: 3, Height: 2}, {Name: "Two"}}
	if got := next().TurnDelta.Turn.Images; !slices.Equal(got, want) {
		t.Fatalf("images %+v", got)
	}
	eq(t, h.count("SELECT count(*) FROM module_data WHERE key = ? AND json_extract(value, '$.inTurn')", "meta/"+upload.ID), 1)

	// The turn before a reply to a meeting keeps its images, and that reply has none.
	if err := h.ag.storage.endTurn("claude:s", "noted", nil, turnStopped, meetingMember, &chatRun{id: "m"}, h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	kept, err := h.ag.storage.keptTurns("")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept.PriorTurns[0].Images, want) || len(kept.Turns[0].Images) != 0 {
		t.Fatalf("kept %+v", kept)
	}
}
