package agents

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"
)

// offered are the options of the only item, in the list and in the call.
func offered(t *testing.T, v phoneView) []string {
	t.Helper()
	eq(t, len(v.Items), 1)
	if v.Call != nil {
		eq(t, slices.Equal(v.Call.Items[0].Options, v.Items[0].Options), true)
	}
	return v.Items[0].Options
}

func choose(text string, options ...string) map[string]any {
	return map[string]any{"question": text, "options": options}
}

// The user gets the words of the session on the buttons, and the session gets the words on the one they tap.
func TestQuestionOptions(t *testing.T) {
	h := start(t)
	h.hook(direct, "SessionStart", "phone")
	p, _ := dialPhone(t, h, "p", false)
	options := []string{"1 直接删（推荐）", "2 先备份 \"a\" & <b>,\n再删"}
	prompt(h, "codex", "a", "Move it")
	callUser(t, h, "codex", "a", choose("Delete it?", options...), "calling")
	h.hook("codex", "Stop", "a", said("Delete it?"))
	h.restart()
	p, v := dialPhone(t, h, "p", false)
	eq(t, slices.Equal(offered(t, v), options), true)
	h.at(5 * time.Minute)
	v = p.action("claim", "busy", false)
	eq(t, slices.Equal(offered(t, v), options), true)
	p.action("answered", "callId", v.Call.ID)
	h.direct("phone", "send", map[string]any{"to": "codex:a", "text": options[1], "requestId": "1", "replyInWindow": true, "said": map[string]any{"input": "button", "answers": v.Items[0].ID}})
	eq(t, len(p.action("ended", "callId", v.Call.ID).Items), 0)
	contains(t, h.wokenText("a", h.openHook("codex", texts0BackgroundWait(), "a").wait(t)), "\n"+options[1]+"\n")
}

// A question that is asked again keeps its options unless the session gives others.
func TestQuestionOptionsAgain(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", choose("Delete it?", "Yes", "No"), "calling")
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	id := p.action("presence", "busy", false).Items[0].ID
	for _, c := range []struct {
		given any
		want  []string
	}{{nil, []string{"Yes", "No"}}, {[]string{"Keep", "Drop"}, []string{"Keep", "Drop"}}, {[]string{}, nil}} {
		prompt(h, "claude", "a", "Why?")
		stopAsked(t, h, "a", "Nobody reads it", "elete it")
		args := again("Shall I delete it?")
		if c.given != nil {
			args["options"] = c.given
		}
		callUser(t, h, "claude", "a", args, "calling")
		stopHeld(h, "a", "Asked")
		v := p.action("presence", "busy", false)
		eq(t, v.Items[0].ID, id)
		if got := offered(t, v); !slices.Equal(got, c.want) {
			t.Fatalf("got %q, want %q", got, c.want)
		}
	}
}

// Other words in the same turn are the question now: the options of the earlier words do not fit them.
func TestQuestionOptionsOfNewWords(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", choose("Delete it?", "Yes", "No"), "calling")
	callUser(t, h, "claude", "a", choose("Which one?", "Old", "New"), "calling")
	eq(t, slices.Equal(offered(t, p.action("presence", "busy", false)), []string{"Old", "New"}), true)
	eq(t, h.claude("a", "call_user", map[string]any{"question": "What name?", "options": []string{}}).status, 400)
	eq(t, slices.Equal(offered(t, p.action("presence", "busy", false)), []string{"Old", "New"}), true)
	callUser(t, h, "claude", "a", map[string]any{"question": "What name?", "options": []string{}}, "calling")
	eq(t, len(offered(t, p.action("presence", "busy", false))), 0)
	// A phone that knows no options sees what it saw before.
	raw, err := json.Marshal(h.ag.calls.previous.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	notContains(t, string(raw), "options")
}

// A new question without options is refused, and the session is told how to give them. One that is asked again keeps its own.
func TestNewQuestionNeedsOptions(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Move it")
	for _, args := range []map[string]any{{"question": "1 delete, 2 keep?"}, again("1 delete, 2 keep?")} {
		r := h.claude("a", "call_user", args)
		eq(t, r.status, 400)
		contains(t, r.error, testContract.Hook.Texts.CallUserOptions)
	}
	eq(t, h.count("SELECT COUNT(*) FROM call_items"), 0)
	for _, args := range []map[string]any{choose("Delete it?", "Yes", "No"), {"question": "Delete it?"}, again("Shall I delete it?")} {
		eq(t, h.claude("a", "call_user", args).status, 200)
	}
	eq(t, h.count(`SELECT COUNT(*) FROM call_items WHERE options='["Yes","No"]'`), 1)
	// Other words without again are another question.
	eq(t, h.claude("a", "call_user", map[string]any{"question": "Which one?"}).status, 400)
}

// A question said to have no choices comes back once in a turn, before anything is kept or rings.
func TestQuestionWithoutChoicesIsConfirmed(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	none := map[string]any{"question": "1 delete, 2 keep?", "options": []string{}}
	for range 2 {
		prompt(h, "claude", "a", "Move it")
		r := h.claude("a", "call_user", none)
		eq(t, r.status, 400)
		contains(t, r.error, testContract.Hook.Texts.CallUserNoOptions)
		eq(t, len(p.action("presence", "busy", false).Items), 0)
		callUser(t, h, "claude", "a", none, "calling")
		eq(t, len(offered(t, p.action("presence", "busy", false))), 0)
		prompt(h, "claude", "a", "Keep")
		stopAsked(t, h, "a", "Kept", "1 delete, 2 keep?")
		stopHeld(h, "a", "Yes")
	}
	// With the choices in it, it is taken at once.
	prompt(h, "claude", "a", "Move it")
	eq(t, h.claude("a", "call_user", none).status, 400)
	callUser(t, h, "claude", "a", choose("1 delete, 2 keep?", "1 delete", "2 keep"), "calling")
	eq(t, len(offered(t, p.action("presence", "busy", false))), 2)
}

// A question that waits only for the go-ahead has no options. One that is asked again stays as it is unless the session gives something else.
func TestQuestionConfirm(t *testing.T) {
	h := start(t)
	p, _ := dialPhone(t, h, "p", false)
	prompt(h, "claude", "a", "Move it")
	callUser(t, h, "claude", "a", map[string]any{"question": "Delete it?", "confirm": true}, "calling")
	h.hook("claude", "Stop", "a", finished("Delete it?"))
	for _, c := range []struct {
		given   map[string]any
		confirm bool
		options int
	}{
		{nil, true, 0}, {map[string]any{"options": []string{"Keep", "Drop"}}, false, 2}, {nil, false, 2},
		{map[string]any{"confirm": true, "options": []string{}}, true, 0}, {map[string]any{"options": []string{}}, false, 0},
	} {
		prompt(h, "claude", "a", "Why?")
		stopAsked(t, h, "a", "Nobody reads it", "elete it")
		args := again("Shall I delete it?")
		maps.Copy(args, c.given)
		callUser(t, h, "claude", "a", args, "calling")
		stopHeld(h, "a", "Asked")
		v := p.action("presence", "busy", false)
		eq(t, len(offered(t, v)), c.options)
		eq(t, v.Items[0].Confirm, c.confirm)
	}
	// Other words in the same turn take its place.
	prompt(h, "claude", "b", "Move it")
	callUser(t, h, "claude", "b", choose("Which one?", "Old", "New"), "calling")
	callUser(t, h, "claude", "b", ask("The old one, then?"), "calling")
	eq(t, h.count("SELECT COUNT(*) FROM call_items WHERE session_id='claude:b' AND options='' AND confirm=1"), 1)
}

// One choice is no choice: the session is sent to confirm.
func TestSingleOptionIsRefused(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Move it")
	r := h.claude("a", "call_user", choose("Delete it?", "Yes"))
	eq(t, r.status, 400)
	contains(t, r.error, testContract.Hook.Texts.CallUserOneOption)
	eq(t, h.claude("a", "call_user", map[string]any{"question": "Delete it?", "confirm": true, "options": []string{"Yes", "No"}}).status, 400)
	eq(t, h.claude("a", "call_user", map[string]any{"whenDone": true, "confirm": true}).status, 400)
	eq(t, h.count("SELECT COUNT(*) FROM call_items"), 0)
}

func TestOptionsNeedAQuestion(t *testing.T) {
	h := start(t)
	prompt(h, "claude", "a", "Move it")
	eq(t, h.claude("a", "call_user", map[string]any{"whenDone": true, "options": []string{"Yes"}}).status, 400)
	for _, bad := range [][]string{{" "}, {""}, {"Yes", "Yes"}} {
		eq(t, h.claude("a", "call_user", choose("Delete it?", bad...)).status, 400)
	}
}
