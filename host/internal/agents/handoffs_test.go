package agents

import (
	"strings"
	"testing"
	"time"
)

func in(project string) map[string]any { return map[string]any{"project": project} }

func TestAHandoffGoesFromOneConversationToAnother(t *testing.T) {
	h := start(t)
	notContains(t, h.hook("codex", "SessionStart", "old", in("web")).context(), "Handoffs in project")
	saved := h.codex("old", "save_handoff", map[string]any{"topic": "Login form", "content": "First text"})
	eq(t, saved.status, 200)
	id := saved.result["handoffId"]
	eq(t, saved.result["project"], any("web"))
	eq(t, h.codex("old", "save_handoff", map[string]any{"topic": "Login form", "content": "Whole text"}).result["handoffId"], id)

	// It is no task, and its own author is not told of it.
	eq(t, h.count("SELECT count(*) FROM tasks"), 0)
	notContains(t, h.hook("codex", "SessionStart", "old", in("web")).context(), "Login form")

	// A new conversation in the project hears of it: the topic, not the text. Elsewhere, or where the project is not known, nobody does.
	intro := h.hook("claude", "SessionStart", "new", in("web")).context()
	contains(t, intro, `"Login form"`)
	notContains(t, intro, "Whole text")
	for _, extra := range []map[string]any{in("api"), {}, {"project": "web", "source": "compact"}} {
		notContains(t, h.hook("claude", "SessionStart", "elsewhere", extra).context(), "Login form")
	}

	// Reading gives the text and changes nothing.
	for range 2 {
		read := h.claude("new", "read_handoff", map[string]any{})
		eq(t, read.status, 200)
		only := read.result["handoffs"].([]any)[0].(map[string]any)
		eq(t, only["content"], any("Whole text"))
		eq(t, only["status"], any("open"))
	}

	// Taken: the next one is not told of it, and cannot take, change or finish it without the user's word.
	eq(t, h.claude("new", "save_handoff", map[string]any{"handoffId": id, "status": "taken"}).status, 200)
	h.hook("codex", "SessionStart", "late", in("web"))
	notContains(t, h.hook("codex", "SessionStart", "late", in("web")).context(), "Login form")
	for _, args := range []map[string]any{{"status": "taken"}, {"status": "done"}, {"content": "Other"}} {
		args["handoffId"] = id
		refused := h.codex("late", "save_handoff", args)
		eq(t, refused.status, 400)
		contains(t, refused.error, h.session("claude:new").ID)
	}
	eq(t, h.codex("late", "save_handoff", map[string]any{"handoffId": id, "status": "taken", "takeOver": true}).status, 200)

	// Handed on again, then finished.
	again := h.codex("late", "save_handoff", map[string]any{"handoffId": id, "content": "Later text"})
	eq(t, again.result["status"], any("open"))
	eq(t, again.result["taker"], nil)
	eq(t, h.codex("late", "save_handoff", map[string]any{"handoffId": id, "status": "done"}).status, 200)
	eq(t, len(h.claude("new", "read_handoff", map[string]any{}).result["handoffs"].([]any)), 0)
	eq(t, h.codex("late", "save_handoff", map[string]any{"handoffId": id, "content": "x"}).status, 400)
	eq(t, h.codex("late", "save_handoff", map[string]any{"topic": "Login form", "content": "A new one"}).status, 200)
}

func TestHandoffsAreKeptApartByProjectAndTopic(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "a", in("web"))
	h.hook("codex", "SessionStart", "b", in("web"))
	h.hook("codex", "SessionStart", "nowhere")
	eq(t, h.codex("a", "save_handoff", map[string]any{"topic": "One", "content": "text one"}).status, 200)
	// Another conversation does not replace what it has not read.
	refused := h.codex("b", "save_handoff", map[string]any{"topic": "One", "content": "other"})
	eq(t, refused.status, 400)
	contains(t, refused.error, "read_handoff")
	eq(t, h.codex("b", "save_handoff", map[string]any{"topic": "Two", "content": "text two"}).status, 200)
	eq(t, h.codex("b", "save_handoff", map[string]any{"topic": "One", "content": "text", "project": "api"}).status, 200)

	list := h.codex("b", "read_handoff", map[string]any{}).result["handoffs"].([]any)
	eq(t, len(list), 2)
	for _, item := range list {
		eq(t, item.(map[string]any)["content"], nil)
	}
	eq(t, len(h.codex("b", "read_handoff", in("api")).result["handoffs"].([]any)), 1)

	noProject := h.codex("nowhere", "save_handoff", map[string]any{"topic": "T", "content": "c"})
	eq(t, noProject.status, 400)
	contains(t, noProject.error, "project")
	all := h.codex("nowhere", "read_handoff", map[string]any{})
	eq(t, len(all.result["handoffs"].([]any)), 3)
	eq(t, strings.Contains(h.hook("codex", "SessionStart", "nowhere").context(), "Handoffs in project"), false)

	// Kept over a restart of the host and after the sessions are gone.
	h.stop()
	h.open()
	h.at(time.Hour)
	eq(t, h.count("SELECT count(*) FROM handoffs WHERE status = 'open'"), 3)
}
