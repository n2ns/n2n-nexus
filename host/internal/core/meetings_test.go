package core

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

func (h *harness) startMeeting(topic, instance string) string {
	h.t.Helper()
	return h.ok("start_meeting", map[string]any{"topic": topic, "seat": "none"}, instance)["meetingId"].(string)
}

func (h *harness) endMeeting(args map[string]any, instance string) map[string]any {
	h.t.Helper()
	args["confirmationId"] = h.ok("end_meeting", args, instance)["confirmationId"]
	return h.ok("end_meeting", args, instance)
}

func (h *harness) endMeetingAs(session, id string) {
	h.t.Helper()
	args := map[string]any{"meetingId": id}
	args["confirmationId"] = h.as(session, "end_meeting", args)["confirmationId"]
	if got := h.as(session, "end_meeting", args); got["status"] != "closed" {
		h.t.Fatalf("end meeting: %v", got)
	}
}

func (h *harness) activeMeeting() any {
	h.t.Helper()
	return h.ok("list_meetings", map[string]any{}, "")["activeMeetingId"]
}

func TestMeetingIDs(t *testing.T) {
	at := start.In(time.Local).Format("20060102150405")
	for topic, pattern := range map[string]string{
		"Release plan!":                         `-release-plan-[0-9a-z]{4}$`,
		"发布计划":                                  `-5yr5bid6-[0-9a-z]{4}$`,
		"--Hi--":                                `-hi-[0-9a-z]{4}$`,
		"a very long topic that goes on and on": `-a-very-long-topic-that-goes-on-[0-9a-z]{4}$`,
	} {
		pattern = "^" + at + pattern
		if id := meetingID(topic, start); !regexp.MustCompile(pattern).MatchString(id) {
			t.Errorf("%q: %s does not match %s", topic, id, pattern)
		}
	}
}

func TestMeetingLifecycle(t *testing.T) {
	h := newHarness(t)
	h.fails(400, "No active meeting found to end.", "end_meeting", map[string]any{}, "ide-a")
	id := h.startMeeting("Release plan", "ide-a")
	if h.activeMeeting() != id {
		t.Fatal("new meeting is not the active one")
	}

	h.fails(400, "is still active. End it first.", "archive_meeting", map[string]any{"meetingId": id}, "ide-a")
	h.fails(400, "is already active.", "reopen_meeting", map[string]any{"meetingId": id}, "ide-a")

	// Any instance may end, archive and reopen a meeting, not only the one that started it
	res := h.endMeeting(map[string]any{"summary": "shipped"}, "ide-b")
	if res["meetingId"] != id || res["status"] != "closed" || res["summary"] != "shipped" {
		t.Fatalf("end %v", res)
	}
	if h.activeMeeting() != nil {
		t.Fatal("ended meeting still active")
	}
	h.fails(400, "is already closed.", "end_meeting", map[string]any{"meetingId": id}, "ide-a")

	if res := h.ok("archive_meeting", map[string]any{"meetingId": id}, "ide-b"); res["status"] != "archived" {
		t.Fatalf("archive %v", res)
	}
	if res := h.ok("reopen_meeting", map[string]any{"meetingId": id}, "ide-b"); res["status"] != "active" {
		t.Fatalf("reopen %v", res)
	}
	if h.activeMeeting() != id {
		t.Fatal("reopened meeting is not the active one")
	}
	for _, tool := range []string{"end_meeting", "archive_meeting", "reopen_meeting"} {
		h.fails(400, "Meeting 'nope' not found.", tool, map[string]any{"meetingId": "nope"}, "ide-a")
	}

	// Another instance starts one; an instance ends it.
	anon := h.startMeeting("anon", "ide-b")
	h.endMeeting(map[string]any{"meetingId": anon}, "ide-a")

	got := h.eventActions("meeting")
	want := []string{"meeting.end", "meeting.start", "meeting.reopen", "meeting.archive", "meeting.end", "meeting.start"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %v", got)
	}
	ev := h.ok("list_events", map[string]any{"action": "meeting.end"}, "")["events"].([]any)
	// summary is in the detail only when one was given; end_meeting without one returns none.
	if d := ev[0].(map[string]any)["detail"].(map[string]any); len(d) != 1 || d["topic"] != "anon" {
		t.Fatalf("detail %v", d)
	}
	if d := ev[1].(map[string]any)["detail"].(map[string]any); d["summary"] != "shipped" {
		t.Fatalf("detail %v", d)
	}
}

func TestDefaultMeetingFollowsActivation(t *testing.T) {
	h := newHarness(t)
	a := h.startMeeting("a", "x")
	b := h.startMeeting("b", "x")
	c := h.startMeeting("c", "x")
	// Ending a meeting that is not the default hands the role to the latest activated one.
	h.endMeeting(map[string]any{"meetingId": a}, "x")
	if h.activeMeeting() != c {
		t.Fatal("want c")
	}
	h.endMeeting(map[string]any{}, "x") // ends c
	if h.activeMeeting() != b {
		t.Fatal("want b after ending c")
	}
	h.ok("reopen_meeting", map[string]any{"meetingId": a}, "x")
	if h.activeMeeting() != a {
		t.Fatal("want reopened a")
	}
	h.endMeeting(map[string]any{}, "x") // ends a
	if h.activeMeeting() != b {
		t.Fatal("want b again")
	}
	if n := h.count(`SELECT COUNT(*) FROM meetings WHERE is_default = 1`); n != 1 {
		t.Fatalf("%d default meetings", n)
	}
}

func TestMeetingMessagesAndList(t *testing.T) {
	h := newHarness(t)
	a := h.startMeeting("First", "ide-a")
	res := h.ok("send_message", map[string]any{"message": "p", "category": "PROPOSAL"}, "ide-b")
	if res["sentTo"] != "meeting" || res["meetingId"] != a {
		t.Fatalf("send %v", res)
	}
	if res["messageId"] != float64(h.count(`SELECT MAX(id) FROM meeting_messages`)) || res["identity"] != "instance" {
		t.Fatalf("send %v", res)
	}
	h.catchUp(a, "ide-a")
	h.ok("send_message", map[string]any{"message": "d", "category": "DECISION"}, "ide-a")
	h.catchUp(a, "ide-b")
	h.ok("send_message", map[string]any{"message": "plain"}, "ide-b")

	// Cursors per instance and meeting.
	if got := h.texts(map[string]any{"meetingId": a, "count": 2}, "reader"); !slices.Equal(got, []string{"p", "d"}) {
		t.Fatalf("read %v", got)
	}
	r := h.call("read_messages", map[string]any{"meetingId": a}, "reader")
	var raw struct {
		Source    string                       `json:"source"`
		MeetingID string                       `json:"meetingId"`
		Messages  []map[string]json.RawMessage `json:"messages"`
	}
	json.Unmarshal(r.result, &raw)
	// A meeting message without a category reads as category null.
	if raw.Source != "meeting" || raw.MeetingID != a || len(raw.Messages) != 1 || string(raw.Messages[0]["category"]) != "null" {
		t.Fatalf("read %s", r.result)
	}
	if got := h.texts(map[string]any{"meetingId": a}, "reader"); len(got) != 0 {
		t.Fatalf("re-read %v", got)
	}
	if got := h.texts(map[string]any{"meetingId": a}, "other"); len(got) != 3 {
		t.Fatalf("other reader %v", got)
	}
	// Meeting messages do not appear in global chat.
	if got := h.texts(map[string]any{}, "reader"); len(got) != 0 {
		t.Fatalf("global %v", got)
	}
	h.fails(400, "Meeting 'nope' not found.", "read_messages", map[string]any{"meetingId": "nope"}, "reader")
	h.fails(400, "Meeting 'nope' not found.", "send_message", map[string]any{"message": "x", "meetingId": "nope"}, "reader")

	h.endMeeting(map[string]any{"meetingId": a, "summary": "agreed"}, "ide-a")
	if res := h.ok("send_message", map[string]any{"message": "after"}, "ide-b"); res["sentTo"] != "global" {
		t.Fatalf("after end %v", res)
	}
	h.fails(400, "is closed, cannot add messages.", "send_message", map[string]any{"message": "late", "meetingId": a}, "ide-b")
	h.clock.Set(start.Add(1e9))
	b := h.startMeeting("Second", "ide-b")

	type listed struct {
		Count           int     `json:"count"`
		ActiveMeetingID *string `json:"activeMeetingId"`
		Meetings        []struct {
			ID            string   `json:"id"`
			Status        string   `json:"status"`
			Initiator     string   `json:"initiator"`
			EndTime       *string  `json:"endTime"`
			Participants  []string `json:"participants"`
			MessageCount  int      `json:"messageCount"`
			DecisionCount int      `json:"decisionCount"`
			Summary       *string  `json:"summary"`
		} `json:"meetings"`
	}
	var all listed
	json.Unmarshal(h.call("list_meetings", map[string]any{}, "").result, &all)
	if all.Count != 2 || *all.ActiveMeetingID != b || all.Meetings[0].ID != b || all.Meetings[1].ID != a {
		t.Fatalf("list %+v", all)
	}
	first, second := all.Meetings[1], all.Meetings[0]
	if first.Status != "closed" || first.MessageCount != 3 || first.DecisionCount != 1 || *first.Summary != "agreed" ||
		first.EndTime == nil || !slices.Equal(first.Participants, []string{"ide-a", "ide-b"}) || first.Initiator != "ide-a" {
		t.Fatalf("first %+v", first)
	}
	if second.EndTime != nil || second.Summary != nil || !slices.Equal(second.Participants, []string{"ide-b"}) {
		t.Fatalf("second %+v", second)
	}
	var active listed
	json.Unmarshal(h.call("list_meetings", map[string]any{"status": "active", "limit": 5}, "").result, &active)
	if active.Count != 1 || active.Meetings[0].ID != b {
		t.Fatalf("active %+v", active)
	}
	var limited listed
	json.Unmarshal(h.call("list_meetings", map[string]any{"limit": 1}, "").result, &limited)
	if limited.Count != 1 {
		t.Fatalf("limit %+v", limited)
	}
}

func TestMeetingsPerSession(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	id := h.as("a", "start_meeting", map[string]any{"topic": "Plan", "seat": "none"})["meetingId"].(string)
	h.ok("send_message", map[string]any{"message": "m1"}, "mcp-0")
	h.catchUpAs("c", id)
	sent := h.as("c", "send_message", map[string]any{"message": "m2"})
	if sent["sentTo"] != "meeting" || sent["identity"] != "session" ||
		sent["messageId"] != float64(h.count(`SELECT MAX(id) FROM meeting_messages`)) {
		t.Fatalf("send %v", sent)
	}
	// Two sessions on the same instance each read every meeting message, from the start.
	for _, s := range []string{"a", "b"} {
		res := h.as(s, "read_messages", map[string]any{"meetingId": id})
		if got := messageTexts(res); !slices.Equal(got, []string{"m1", "m2"}) || res["note"] != nil || res["source"] != "meeting" {
			t.Fatalf("%s: %v", s, res)
		}
	}
	h.as("b", "send_message", map[string]any{"message": "m3"})
	if got := messageTexts(h.as("a", "read_messages", map[string]any{"meetingId": id})); !slices.Equal(got, []string{"m3"}) {
		t.Fatalf("a again %v", got)
	}
	if got := messageTexts(h.as("b", "read_messages", map[string]any{"meetingId": id})); len(got) != 0 {
		t.Fatalf("b again %v", got)
	}

	var listed struct {
		Meetings []struct {
			Initiator    string   `json:"initiator"`
			Participants []string `json:"participants"`
		} `json:"meetings"`
	}
	json.Unmarshal(h.call("list_meetings", map[string]any{}, "").result, &listed)
	m := listed.Meetings[0]
	if m.Initiator != "codex:a" || !slices.Equal(m.Participants, []string{"codex:a", "mcp-0", "codex:c", "codex:b"}) {
		t.Fatalf("meeting %+v", m)
	}

	// Meeting events name the acting identity.
	h.endMeetingAs("a", id)
	h.as("b", "archive_meeting", map[string]any{"meetingId": id})
	h.ok("reopen_meeting", map[string]any{"meetingId": id}, "mcp-0")
	var actors []string
	for _, e := range h.ok("list_events", map[string]any{"action": "meeting"}, "")["events"].([]any) {
		ev := e.(map[string]any)
		actors = append(actors, ev["action"].(string)+" "+ev["actor"].(string))
	}
	if want := []string{"meeting.reopen mcp-0", "meeting.archive codex:b", "meeting.end codex:a", "meeting.start codex:a"}; !slices.Equal(actors, want) {
		t.Fatalf("events %v", actors)
	}

	// An unresolved session cannot start a meeting or read one by cursor; history still works.
	if r := h.callAs("start_meeting", map[string]any{"topic": "x"}, "mcp-1", codex("lost")); r.status != 400 {
		t.Fatalf("start: %d", r.status)
	}
	if r := h.callAs("read_messages", map[string]any{"meetingId": id}, "mcp-1", codex("lost")); r.status != 400 {
		t.Fatalf("read: %d", r.status)
	}
	r := h.callAs("read_messages", map[string]any{"meetingId": id, "afterId": 0}, "mcp-1", codex("lost"))
	if r.status != 200 || !strings.Contains(string(r.result), `"text":"m3"`) {
		t.Fatalf("history: %d %s", r.status, r.err)
	}
}

// notes records the notifier calls; on each it counts the meeting's messages,
// which shows the call came after the commit.
type notes struct {
	h     *harness
	calls []string
}

func (n *notes) record(kind, meetingID string) {
	n.calls = append(n.calls, fmt.Sprintf("%s %s %d", kind, meetingID, n.h.count(`SELECT COUNT(*) FROM meeting_messages WHERE meeting_id = ?`, meetingID)))
}
func (n *notes) MeetingUpdated(meetingID string)   { n.record("updated", meetingID) }
func (n *notes) MeetingClosed(meetingID, _ string) { n.record("closed", meetingID) }
func (n *notes) MeetingNotice(meetingID string, to []string, text string, _ api.NoticeData) {
	n.calls = append(n.calls, fmt.Sprintf("notice %s %v %s", meetingID, to, text))
}

func newNotedHarness(t *testing.T) (*harness, *notes) {
	n := &notes{}
	h := newHarnessWith(t, fakeIdentities{}, n)
	n.h = h
	return h, n
}

func (h *harness) members(meetingID string) []map[string]any {
	h.t.Helper()
	for _, m := range h.ok("list_meetings", map[string]any{}, "")["meetings"].([]any) {
		if m := m.(map[string]any); m["id"] == meetingID {
			out := []map[string]any{}
			for _, x := range m["members"].([]any) {
				out = append(out, x.(map[string]any))
			}
			return out
		}
	}
	h.t.Fatalf("meeting %s not listed", meetingID)
	return nil
}

func TestJoinAndLeaveMeeting(t *testing.T) {
	h, n := newNotedHarness(t)
	id := h.as("a", "start_meeting", map[string]any{"topic": "t", "seat": "none"})["meetingId"].(string)
	if got := h.members(id); len(got) != 1 || got[0]["id"] != "codex:a" || got[0]["mode"] != "active" || got[0]["approver"] != "required" {
		t.Fatalf("initiator %v", got)
	}
	for i := range 3 {
		h.as("a", "send_message", map[string]any{"meetingId": id, "message": fmt.Sprintf("m%d", i+1)})
	}
	// Joining: default active/required, reading from the latest message; delivery by identity and mode.
	j := h.as("b", "join_meeting", map[string]any{"meetingId": id})
	if j["mode"] != "active" || j["approver"] != "required" || j["delivery"] != "wake" || j["identity"] != "session" {
		t.Fatalf("join %v", j)
	}
	if got := messageTexts(h.as("b", "read_messages", map[string]any{"meetingId": id})); len(got) != 0 {
		t.Fatalf("latest start %v", got)
	}
	if j := h.as("c", "join_meeting", map[string]any{"meetingId": id, "mode": "async", "since": "beginning"}); j["approver"] != "optional" || j["delivery"] != "next-hook" {
		t.Fatalf("async join %v", j)
	}
	if got := messageTexts(h.as("c", "read_messages", map[string]any{"meetingId": id})); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Fatalf("beginning %v", got)
	}
	h.as("d", "join_meeting", map[string]any{"meetingId": id, "since": 2})
	if got := messageTexts(h.as("d", "read_messages", map[string]any{"meetingId": id})); !slices.Equal(got, []string{"m3"}) {
		t.Fatalf("since 2 %v", got)
	}
	h.fails(400, "has no message 9", "join_meeting", map[string]any{"meetingId": id, "since": 9}, "mcp-1")
	if j := h.ok("join_meeting", map[string]any{"meetingId": id}, "mcp-plain"); j["delivery"] != "unavailable" || j["identity"] != "instance" {
		t.Fatalf("instance join %v", j)
	}
	// The join watermark: messages from before the join are not announced.
	if w := h.count(`SELECT notified_id FROM meeting_members WHERE meeting_id = ? AND member_id = 'codex:b'`, id); w != h.count(`SELECT MAX(id) FROM meeting_messages`) {
		t.Fatalf("watermark %d", w)
	}
	// A later join changes how the member takes part and keeps its watermark and cursor.
	h.as("a", "send_message", map[string]any{"meetingId": id, "message": "m4"})
	before := h.count(`SELECT notified_id FROM meeting_members WHERE meeting_id = ? AND member_id = 'codex:b'`, id)
	h.as("b", "join_meeting", map[string]any{"meetingId": id, "mode": "async"})
	if w := h.count(`SELECT notified_id FROM meeting_members WHERE meeting_id = ? AND member_id = 'codex:b'`, id); w != before {
		t.Fatalf("watermark moved %d -> %d", before, w)
	}
	if got := messageTexts(h.as("b", "read_messages", map[string]any{"meetingId": id})); !slices.Equal(got, []string{"m4"}) {
		t.Fatalf("cursor after rejoin %v", got)
	}
	// Leaving; leaving twice fails; reopening does not bring the member back; joining again does.
	h.as("b", "leave_meeting", map[string]any{"meetingId": id})
	h.fails(400, "is not a member", "leave_meeting", map[string]any{"meetingId": id}, "mcp-9")
	if r := h.callAs("leave_meeting", map[string]any{"meetingId": id}, "mcp-1", codex("b")); r.status != 400 {
		t.Fatalf("second leave %d", r.status)
	}
	ids := func() []string {
		out := []string{}
		for _, m := range h.members(id) {
			out = append(out, m["id"].(string))
		}
		return out
	}
	if got := ids(); slices.Contains(got, "codex:b") {
		t.Fatalf("left member listed %v", got)
	}
	h.endMeetingAs("a", id)
	h.fails(400, "cannot join", "join_meeting", map[string]any{"meetingId": id}, "mcp-1")
	h.as("a", "reopen_meeting", map[string]any{"meetingId": id})
	if got := ids(); slices.Contains(got, "codex:b") {
		t.Fatalf("reopen restored %v", got)
	}
	h.as("b", "join_meeting", map[string]any{"meetingId": id})
	if got := ids(); !slices.Contains(got, "codex:b") {
		t.Fatalf("rejoin %v", got)
	}
	joins, leaves := 0, 0
	for _, a := range h.eventActions("meeting") {
		joins += map[bool]int{true: 1}[a == "meeting.join"]
		leaves += map[bool]int{true: 1}[a == "meeting.leave"]
	}
	if joins != 6 || leaves != 1 {
		t.Fatalf("events: %d joins, %d leaves", joins, leaves)
	}
	// The notifier heard every meeting message and the end, after each was committed.
	want := []string{}
	for i := 1; i <= 4; i++ {
		want = append(want, fmt.Sprintf("updated %s %d", id, i))
	}
	want = append(want, fmt.Sprintf("closed %s 4", id))
	if !slices.Equal(n.calls, want) {
		t.Fatalf("notifier %v, want %v", n.calls, want)
	}
}

// A member that comes back after leaving joins anew: it reads from the newest
// message, unless it says where to start.
func TestRejoinAfterLeaveStartsFromLatest(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	id := h.as("a", "start_meeting", map[string]any{"topic": "t", "seat": "none"})["meetingId"].(string)
	h.as("b", "join_meeting", map[string]any{"meetingId": id})
	h.as("b", "leave_meeting", map[string]any{"meetingId": id})
	h.as("a", "send_message", map[string]any{"meetingId": id, "message": "m1"})
	h.as("a", "send_message", map[string]any{"meetingId": id, "message": "m2"})
	h.as("b", "join_meeting", map[string]any{"meetingId": id})
	if got := messageTexts(h.as("b", "read_messages", map[string]any{"meetingId": id})); len(got) != 0 {
		t.Fatalf("cursor after rejoin %v", got)
	}
	h.as("b", "send_message", map[string]any{"meetingId": id, "message": "m3"})
	// An explicit since on a rejoin is still honoured (own messages are never unread).
	h.as("b", "leave_meeting", map[string]any{"meetingId": id})
	h.as("b", "join_meeting", map[string]any{"meetingId": id, "since": "beginning"})
	if got := messageTexts(h.as("b", "read_messages", map[string]any{"meetingId": id})); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("since beginning after rejoin %v", got)
	}
}

func TestListMeetingsMembers(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	h.exec(`INSERT INTO agent_sessions (id, client, name, title, cwd, created_at, retained_at, hostname, platform, utc_offset) VALUES ('codex:a', 'codex', 'alice', 'Fix login', '/w', 'x', 'x', 'box', 'linux', 0)`)
	h.exec(`INSERT INTO session_runtime (id, status, last_active_at) VALUES ('codex:a', 'listening', 'x')`)
	id := h.as("a", "start_meeting", map[string]any{"topic": "t", "seat": "none"})["meetingId"].(string)
	h.ok("join_meeting", map[string]any{"meetingId": id, "mode": "async"}, "mcp-plain")
	h.exec(`UPDATE meeting_members SET wakes = 3, last_woken_at = 'w' WHERE member_id = 'codex:a'`)
	got := h.members(id)
	if len(got) != 2 {
		t.Fatalf("members %v", got)
	}
	if m := got[0]; m["name"] != "alice" || m["title"] != "Fix login" || m["status"] != "listening" || m["wakes"] != 3.0 || m["lastWokenAt"] != "w" {
		t.Fatalf("session member %v", m)
	}
	if title, ok := got[1]["title"]; !ok || title != nil {
		t.Fatalf("instance member title %v", got[1])
	}
	if m := got[1]; m["id"] != "mcp-plain" || m["name"] != nil || m["status"] != nil || m["mode"] != "async" || m["approver"] != "optional" || m["lastWokenAt"] != nil {
		t.Fatalf("instance member %v", m)
	}
	for _, m := range h.ok("list_meetings", map[string]any{}, "")["meetings"].([]any) {
		if m := m.(map[string]any); m["id"] == id && m["wakes"] != 3.0 {
			t.Fatalf("meeting wakes %v", m["wakes"])
		}
	}
	h.exec(`DELETE FROM session_runtime WHERE id = 'codex:a'`)
	if m := h.members(id)[0]; m["status"] != "offline" || m["name"] != "alice" || m["title"] != "Fix login" {
		t.Fatalf("member without runtime state %v", m)
	}
}

// A member's session that is idle or working without activity past the stale
// limit is listed as offline, as /health counts it; a listening one is not.
func TestListMeetingsMemberStatusGoesStale(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	limit := time.Duration(h.core.d.Contract.Hook.Timing.StaleSessionMs) * time.Millisecond
	stale, fresh := store.ISO(start.Add(-limit-time.Second)), store.ISO(start.Add(-limit+time.Second))
	for _, s := range [][3]string{{"a", "idle", stale}, {"b", "working", stale}, {"c", "listening", stale}, {"d", "idle", fresh}, {"e", "working", fresh}} {
		h.exec(`INSERT INTO agent_sessions (id, client, name, cwd, created_at, retained_at, hostname, platform, utc_offset) VALUES (?, 'codex', ?, '/w', 'x', ?, 'box', 'linux', 0)`,
			"codex:"+s[0], s[0], fresh)
		h.exec(`INSERT INTO session_runtime (id, status, last_active_at) VALUES (?, ?, ?)`, "codex:"+s[0], s[1], s[2])
	}
	id := h.as("a", "start_meeting", map[string]any{"topic": "t", "seat": "none"})["meetingId"].(string)
	for _, s := range []string{"b", "c", "d", "e"} {
		h.as(s, "join_meeting", map[string]any{"meetingId": id})
	}
	got := map[string]any{}
	for _, m := range h.members(id) {
		got[m["id"].(string)] = m["status"]
	}
	want := map[string]any{"codex:a": "offline", "codex:b": "offline", "codex:c": "listening", "codex:d": "idle", "codex:e": "working"}
	if !maps.Equal(got, want) {
		t.Fatalf("statuses %v, want %v", got, want)
	}
}

func TestJoinSinceZeroIsTheBeginning(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	id := h.as("a", "start_meeting", map[string]any{"topic": "t", "seat": "none"})["meetingId"].(string)
	h.as("a", "send_message", map[string]any{"meetingId": id, "message": "m1"})
	h.as("b", "join_meeting", map[string]any{"meetingId": id, "since": 0})
	if got := messageTexts(h.as("b", "read_messages", map[string]any{"meetingId": id})); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("since 0 %v", got)
	}
}

func TestSendMessageGlobalWhileAMeetingIsActive(t *testing.T) {
	h := newHarness(t)
	a := h.startMeeting("Busy", "ide-a")
	h.ok("send_message", map[string]any{"message": "in meeting"}, "ide-b")
	// global posts to the global chat although a meeting is active and ide-c has not read it.
	res := h.ok("send_message", map[string]any{"message": "to all", "global": true}, "ide-c")
	if res["sentTo"] != "global" || res["ok"] != true || res["meetingId"] != nil {
		t.Fatalf("global %v", res)
	}
	if got := h.texts(map[string]any{}, "reader"); !slices.Equal(got, []string{"to all"}) {
		t.Fatalf("global chat %v", got)
	}
	if n := h.count(`SELECT COUNT(*) FROM meeting_messages WHERE meeting_id = ? AND text = 'to all'`, a); n != 0 {
		t.Fatalf("%d copies in the meeting", n)
	}
	// Without it the active meeting still gets the message.
	h.catchUp(a, "ide-c")
	if res := h.ok("send_message", map[string]any{"message": "default"}, "ide-c"); res["sentTo"] != "meeting" {
		t.Fatalf("default %v", res)
	}
	h.fails(400, "global posts to the global chat: leave out meetingId and draft, or global.", "send_message", map[string]any{"message": "x", "global": true, "meetingId": a}, "ide-c")
	h.fails(400, "global posts to the global chat: leave out meetingId and draft, or global.", "send_message", map[string]any{"message": "x", "global": true, "draft": true}, "ide-c")
}

func TestMeetingDefaultsToUserSeat(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	id := h.as("a", "start_meeting", map[string]any{"topic": "User asked me to chair"})["meetingId"].(string)
	if m := h.listing(id); m.Seat == nil || *m.Seat != "codex:a" {
		t.Fatalf("missing user seat: %+v", m)
	}
}

func TestEndingRequiresConfirmation(t *testing.T) {
	h, id := seatMeeting(t)
	args := map[string]any{"meetingId": id, "summary": "discussion complete"}
	before := h.count("SELECT count(*) FROM meeting_messages")
	first := h.as("a", "end_meeting", args)
	token, _ := first["confirmationId"].(string)
	if first["ok"] != false || first["status"] != "active" || token == "" || h.activeMeeting() != id {
		t.Fatalf("first call should only prompt the chair: %v", first)
	}
	if h.count("SELECT count(*) FROM meeting_messages") != before || len(h.eventActions("meeting.end")) != 0 {
		t.Fatal("confirmation reached other participants or recorded a closure")
	}
	h.post("b", id, "One more point", false)
	args["confirmationId"] = token
	h.failsAs("a", "read_messages", "end_meeting", args)
	h.catchUpAs("a", id)
	delete(args, "confirmationId")
	args["confirmationId"] = h.as("a", "end_meeting", args)["confirmationId"]
	if got := h.as("a", "end_meeting", args); got["status"] != "closed" {
		t.Fatalf("confirmed end: %v", got)
	}
}

func TestEndConfirmationScope(t *testing.T) {
	h := newHarnessWith(t, fakeIdentities{})
	startAI := func() string {
		return h.as("a", "start_meeting", map[string]any{"topic": "AI discussion", "seat": "none"})["meetingId"].(string)
	}
	id := startAI()
	token := h.as("a", "end_meeting", map[string]any{})["confirmationId"]
	other := startAI()
	args := map[string]any{"confirmationId": token}
	h.failsAs("a", "no longer valid", "end_meeting", args)
	args["meetingId"] = id
	h.failsAs("b", "no longer valid", "end_meeting", args)
	if got := h.as("a", "end_meeting", args); got["status"] != "closed" || h.activeMeeting() != other {
		t.Fatalf("end: %v", got)
	}
	h.as("a", "reopen_meeting", map[string]any{"meetingId": id})
	h.failsAs("a", "no longer valid", "end_meeting", args)
}
