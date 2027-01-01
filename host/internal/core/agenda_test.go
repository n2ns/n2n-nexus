package core

import (
	"reflect"
	"testing"
)

func (h *harness) details(id string) map[string]any {
	h.t.Helper()
	list := h.ok("list_meetings", map[string]any{"meetingId": id}, "")["meetings"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != id {
		h.t.Fatalf("wrong meeting %v", list)
	}
	return list[0].(map[string]any)
}

func TestMeetingAgenda(t *testing.T) {
	h, id := seatMeeting(t)
	h.as("c", "start_meeting", map[string]any{"topic": "Another"})
	open := h.as("a", "send_message", map[string]any{"meetingId": id, "message": "Discuss first", "agendaTitle": "One"})["messageId"]
	draft := func(text string) any {
		h.catchUpAs("a", id)
		return h.as("a", "send_message", map[string]any{"meetingId": id, "message": text, "draft": true, "agendaId": open})["messageId"]
	}
	draft("original")
	other := h.post("a", id, "Other\nfull", true)["messageId"]
	m := h.details(id)
	items := m["agenda"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["status"] != "deferred" || m["proposal"].(map[string]any)["text"] != "Other\nfull" {
		t.Fatal(m)
	}
	revision := draft("revised")
	h.stanceAs("b", id, int(revision.(float64)), "object", "Needs more work, see #1")
	m = h.details(id)
	if len(m["proposal"].(map[string]any)["objections"].([]any)) != 1 {
		t.Fatal(m)
	}
	vote := h.stanceAs("a", id, int(revision.(float64)), "endorse", "yes")
	items = h.details(id)["agenda"].([]any)
	if !reflect.DeepEqual(items, []any{
		map[string]any{"id": open, "title": "One", "draftId": revision, "status": "approved", "resultId": vote["decisionId"], "decidedBy": "codex:a"},
		map[string]any{"id": other, "title": "Other", "draftId": other, "status": "deferred"},
	}) {
		t.Fatal(items)
	}
	h.failsAs("a", "unresolved", "send_message", map[string]any{"meetingId": id, "draft": true, "agendaId": open, "message": "too late"})
}

func TestDecideDraft(t *testing.T) {
	for _, stance := range []string{"endorse", "object"} {
		t.Run(stance, func(t *testing.T) {
			h, id := seatMeeting(t)
			h.as("b", "join_meeting", map[string]any{"meetingId": id, "mode": "async", "approver": "optional"})
			d := h.post("a", id, "first", true)["messageId"]
			args := map[string]any{"meetingId": id, "messageId": d, "stance": stance, "expectedSeat": "codex:a", "requestId": "test", "note": "user choice"}
			second := h.post("a", id, "second", true)["messageId"]
			if r := h.as("b", "decide_draft", args); r["ok"] != false || r["currentProposalId"] != second || r["seat"] != "codex:a" {
				t.Fatal(r)
			}
			args["messageId"] = second
			args["expectedSeat"] = "codex:c"
			if r := h.as("b", "decide_draft", args); r["ok"] != false || r["seat"] != "codex:a" {
				t.Fatal(r)
			}
			h.failsAs("b", "seat changed", "join_meeting", map[string]any{"meetingId": id, "seat": "user", "expectedSeat": "codex:c"})
			args["expectedSeat"] = "codex:a"
			if stance == "endorse" {
				h.failsAs("b", "unread", "decide_draft", args)
				h.catchUpAs("b", id)
			}
			if *h.listing(id).Seat != "codex:a" {
				t.Fatal("seat moved before confirmation")
			}
			before := h.count("SELECT count(*) FROM meeting_messages")
			result := h.as("b", "decide_draft", args)
			if result["ok"] != true || result["seat"] != "codex:b" || result["resultId"] == nil {
				t.Fatal(result)
			}
			if r := h.as("b", "decide_draft", args); !reflect.DeepEqual(r, result) || h.count("SELECT count(*) FROM meeting_messages") != before+2 {
				t.Fatal(r)
			}
			args["note"] = "changed"
			h.failsAs("b", "requestId", "decide_draft", args)
			m := h.details(id)
			item := m["agenda"].([]any)[1].(map[string]any)
			if m["proposal"] != nil || m["seat"] != "codex:b" || item["decidedBy"] != "codex:b" || item["draftId"] != second || item["resultId"] != result["resultId"] || item["status"] != map[string]string{"endorse": "approved", "object": "rejected"}[stance] {
				t.Fatal(m)
			}
		})
	}
}

func TestWatchMeetings(t *testing.T) {
	h, id := seatMeeting(t)
	l, frames := h.openLink()
	defer l.Close()
	if err := l.Receive([]byte(`{"id":7,"watchMeetings":{}}`)); err != nil {
		t.Fatal(err)
	}
	f := h.nextFrame(frames)
	if f["status"] != 200.0 {
		t.Fatal(f)
	}
	head := f["body"].(map[string]any)["meetings"].([]any)[0].(map[string]any)
	if head["id"] != id || head["seat"] != "codex:a" || head["draftId"] != nil {
		t.Fatal(head)
	}
	next := func() []any { return h.nextFrame(frames)["meetingDelta"].(map[string]any)["meetings"].([]any) }
	d := h.post("a", id, "draft", true)["messageId"]
	if head = next()[0].(map[string]any); head["draftId"] != d {
		t.Fatal(head)
	}
	h.stanceAs("a", id, int(d.(float64)), "object", "no")
	if head = next()[0].(map[string]any); head["draftId"] != nil {
		t.Fatal(head)
	}
	end := h.as("a", "end_meeting", map[string]any{"meetingId": id})
	h.as("a", "end_meeting", map[string]any{"meetingId": id, "confirmationId": end["confirmationId"], "summary": "done"})
	if len(next()) != 0 {
		t.Fatal("closed meeting retained")
	}
}

// A phone can inspect a meeting before joining. Joining does not move the
// seat, require a vote or turn earlier history into unread messages.
func TestPhoneJoinsAndTakesSeat(t *testing.T) {
	h, id := seatMeeting(t)
	draft := h.post("a", id, "Approve the change?", true)["messageId"]
	h.failsAs("phone", "Join the meeting", "decide_draft", map[string]any{"meetingId": id, "messageId": draft, "expectedSeat": "codex:a", "stance": "endorse", "requestId": "unjoined"})
	join := map[string]any{"meetingId": id, "mode": "async", "approver": "optional"}
	h.as("phone", "join_meeting", join)
	m := h.listing(id)
	if *m.Seat != "codex:a" || len(m.Proposal.Required) != 2 {
		t.Fatal(m)
	}
	h.as("phone", "send_message", map[string]any{"meetingId": id, "message": "user's words: I can chair"})
	join["seat"], join["expectedSeat"] = "user", "codex:a"
	h.as("phone", "join_meeting", join)
	m = h.listing(id)
	if *m.Seat != "codex:phone" || m.Proposal == nil || m.Proposal.MessageID != int64(draft.(float64)) {
		t.Fatal(m)
	}
}
