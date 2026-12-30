package agents

import "testing"

// A conversation that goes on in another directory works there: peers shows it, and a broadcast to the project reaches it.
func TestSessionMovesToAnotherDirectory(t *testing.T) {
	in := func(dir string) map[string]any { return map[string]any{"cwd": dir} }
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		h := start(t)
		h.hook("codex", "SessionStart", "s", in("/work/other"))
		h.hook("claude", "SessionStart", "r", in("/work/old"))
		name := h.session("claude:r").Name
		// The directory a command happened to run in is not a move.
		h.hook("claude", "PostToolUse", "r", in("/tmp"))
		eq(t, h.session("claude:r").Cwd, "/work/old")
		h.hook("claude", event, "r", in("/work/new"))
		eq(t, h.session("claude:r").Cwd, "/work/new")
		eq(t, h.session("claude:r").Name, name)
		h.hook("claude", event, "r", map[string]any{"cwd": nil})
		eq(t, h.session("claude:r").Cwd, "/work/new")
		for _, project := range []string{"/work/old", "/work/new"} {
			eq(t, h.codex("s", "broadcast", map[string]any{"text": "for " + project, "project": project}).status, 200)
		}
		text := h.hook("claude", "UserPromptSubmit", "r", in("/work/new")).context()
		contains(t, text, "for /work/new")
		notContains(t, text, "for /work/old")
	}
}
