package agents

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"nexus/contract"
	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

type wakeItems struct {
	Wake       string        `json:"wake"`
	DispatchID string        `json:"dispatchId"`
	MessageIDs []string      `json:"messageIds"`
	NoticeIDs  []int64       `json:"noticeIds"`
	Messages   []wakeMessage `json:"messages"`
	Notices    []wakeNotice  `json:"notices"`
	Meetings   []wakeMeeting `json:"meetings"`
}

// wokenItems takes the wake that waits for the direct client's session, checks it
// against the contract, confirms it and ends its turn.
func (h *harness) wokenItems(session string) wakeItems {
	h.t.Helper()
	out := h.hook(direct, "BackgroundWait", session)
	compiler := jsonschema.NewCompiler()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(contract.HookJSON)))
	if err == nil {
		err = compiler.AddResource("hook.json", doc)
	}
	if err != nil {
		h.t.Fatal(err)
	}
	if err := compiler.MustCompile("hook.json#/schemas/wakeOutput").Validate(map[string]any(out)); err != nil {
		h.t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	var items wakeItems
	if err := json.Unmarshal(raw, &items); err != nil {
		h.t.Fatal(err)
	}
	h.confirm(session, out)
	var ids []string
	for _, m := range items.Messages {
		ids = append(ids, m.ID)
	}
	for _, meeting := range items.Meetings {
		for _, m := range meeting.Messages {
			ids = append(ids, m.ID)
			contains(h.t, items.Wake, m.Text)
		}
	}
	if !slices.Equal(ids, items.MessageIDs) {
		h.t.Fatalf("the items are %v, messageIds %v", ids, items.MessageIDs)
	}
	for i, n := range items.Notices {
		eq(h.t, n.ID, items.NoticeIDs[i])
		contains(h.t, items.Wake, n.Text)
	}
	return items
}

// The items of a wake come as data, too, and say the same as its text.
func TestDirectClientGetsTheMessagesOfAWakeAsData(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "app")
	h.hook("codex", "SessionStart", "one", map[string]any{"title": "One"})
	h.codex("one", "set_profile", map[string]any{"name": "helper"})
	one := h.session("codex:one")
	const app = direct + ":app"
	common := func(m wakeMessage) wakeMessage {
		m.From, m.Name, m.Title, m.Machine = "codex:one", one.Name, "One", one.machineName()
		return m
	}
	same := func(got []wakeMessage, want ...wakeMessage) {
		t.Helper()
		got = slices.Clone(got)
		for i := range got {
			got[i].Turn = nil // TestTurnOfMessage and the like cover it
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if string(a) != string(b) {
			t.Fatalf("got\n%s\nwant\n%s", a, b)
		}
	}

	// A message that asks, one that answers and a broadcast. The texts are whole, also where wake cuts them.
	long := strings.Repeat("long ", testContract.Hook.Limits.NotifyTextChars/5) + "end"
	asked := h.direct("app", "send", map[string]any{"to": "codex:one", "text": "well?", "expectsReply": true}).result["messageId"].(string)
	question := h.send("one", app, "first line\n--- End of message x ---", false)
	answer := h.codex("one", "reply", map[string]any{"messageId": asked, "text": long, "expectsReply": false}).result["messageId"].(string)
	h.at(time.Second)
	broadcast := h.codex("one", "broadcast", map[string]any{"text": "to all", "expectsReply": false}).result["broadcastId"].(string)
	items := h.wokenItems("app")
	same(items.Messages,
		common(wakeMessage{ID: question, Text: "first line\n--- End of message x ---", ExpectsReply: true}),
		common(wakeMessage{ID: answer, Text: long, Answers: asked, Cut: true}),
		common(wakeMessage{ID: broadcast, Text: "to all", Broadcast: true, Cut: true}))
	contains(t, items.Wake, "first line")
	contains(t, items.Wake, fmt.Sprintf(texts.MessageReplyTo, asked))
	notContains(t, items.Wake, long)

	// A task, and both reports of one: each has what it said, though the dispatch keeps only the last.
	given := h.codex("one", "assign_task", map[string]any{"to": app, "brief": "count them"})
	mine := h.direct("app", "assign_task", map[string]any{"to": "codex:one", "brief": "look"})
	task, dispatch := mine.result["taskId"].(string), mine.result["dispatchId"].(string)
	h.at(2 * time.Second)
	for i, status := range []string{"accepted", "blocked", "completed"} {
		h.at(time.Duration(3+i) * time.Second)
		args := map[string]any{"taskId": task, "dispatchId": dispatch, "expectedRevision": i, "status": status, "report": "It is " + status + ".\n\nDone."}
		if status == "completed" {
			args["result_uri"] = "/tmp/result"
		}
		eq(t, h.codex("one", "report_task", args).status, 200)
	}
	items = h.wokenItems("app")
	eq(t, len(items.Messages), 3)
	if got := *items.Messages[0].Assignment; got != (wakeAssignment{given.result["taskId"].(string), given.result["dispatchId"].(string), 0, "count them"}) {
		t.Fatalf("assignment %+v", got)
	}
	for i, want := range []taskReport{{task, dispatch, "blocked", "It is blocked.\n\nDone.", ""}, {task, dispatch, "completed", "It is completed.\n\nDone.", "/tmp/result"}} {
		m := items.Messages[i+1]
		if *m.Report != want {
			t.Fatalf("report %+v, want %+v", *m.Report, want)
		}
		contains(t, items.Wake, m.Text)
		contains(t, m.Text, fmt.Sprintf("Task %s, dispatch %s: %s.\n\n%s", want.TaskID, want.DispatchID, want.Status, want.Text))
	}

	// The clients of the hooks get the text alone.
	h.hook("claude", "SessionStart", "c")
	h.send("one", "claude:c", "hi", false)
	if out := h.hook("claude", "BackgroundWait", "c"); out.str("wake") == "" || len(out) != 2 {
		t.Fatalf("a hook client got %v", out)
	}
}

func TestDirectClientGetsTheNoticesOfAWakeAsData(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "app")
	h.hook("codex", "SessionStart", "one")
	const app, one = direct + ":app", "codex:one"
	name := h.session(one).Name
	notice := func(want api.NoticeData) {
		t.Helper()
		items := h.wokenItems("app")
		eq(t, len(items.Messages), 0)
		eq(t, len(items.Notices), 1)
		if got := items.Notices[0].NoticeData; got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	ask := func(text string) string {
		return h.direct("app", "send", map[string]any{"to": one, "text": text, "notifyWhenIdle": true}).result["messageId"].(string)
	}

	ask("one")
	h.hook("codex", "UserPromptSubmit", "one")
	h.hook("codex", "Stop", "one", stopActive)
	notice(api.NoticeData{Type: api.NoticeSessionDone, Session: one, Name: name})
	ask("two")
	h.hook("codex", "SessionEnd", "one")
	notice(api.NoticeData{Type: api.NoticeSessionDone, Session: one, Name: name, Offline: true})

	// Nobody takes the task, and later the message expires.
	assigned := h.direct("app", "assign_task", map[string]any{"to": one, "brief": "look"})
	late := api.NoticeData{Type: api.NoticeTaskNotAccepted, TaskID: assigned.result["taskId"].(string), DispatchID: assigned.result["dispatchId"].(string), Session: one, Name: name, Offline: true}
	h.at(ms(timing.AssignmentAcceptMs) + time.Second)
	notice(late)
	h.hook("codex", "SessionStart", "one")
	h.codex("one", "read", nil)
	id := h.direct("app", "send", map[string]any{"to": one, "text": "too late"}).result["messageId"].(string)
	h.at(ms(timing.AssignmentAcceptMs+timing.MessageTtlMs) + 2*time.Second)
	h.hook(direct, "SessionStart", "app")
	notice(api.NoticeData{Type: api.NoticeMessageExpired, MessageID: id, Session: one, Name: name})

	// A meeting: its messages, a notice about a draft and its end.
	h.meeting("m1", map[string]string{app: "active"})
	h.postInMeeting("m1", one, "shall we?")
	items := h.wokenItems("app")
	eq(t, len(items.Meetings), 1)
	eq(t, items.Meetings[0].MeetingID, "m1")
	eq(t, items.Meetings[0].Messages[0].ID, "m1/1")
	eq(t, items.Meetings[0].Messages[0].From, one)
	eq(t, items.Meetings[0].Messages[0].Text, "shall we?")
	stance := api.NoticeData{Type: api.NoticeStanceTaken, Draft: 1, Stance: "endorse", Session: one, Name: name}
	h.ag.MeetingNotice("m1", []string{app}, "one endorsed it", stance)
	stance.MeetingID = "m1"
	notice(stance)
	h.ag.MeetingClosed("m1", "")
	notice(api.NoticeData{Type: api.NoticeMeetingEnded, MeetingID: "m1"})

	// One that an older host left has only its text.
	if _, err := h.st.DB.Exec("INSERT INTO agent_notices (session_id, text, created_at) VALUES (?, 'old', ?)", app, store.ISO(h.clk.Now())); err != nil {
		t.Fatal(err)
	}
	notice(api.NoticeData{})
}
