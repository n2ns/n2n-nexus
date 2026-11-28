-- Which agent made a tool call (owned by internal/agents).

-- A Claude Code sub-agent shares its conversation's session; its PreToolUse
-- hook names it in agent_id. '' is the conversation itself.
ALTER TABLE tool_use_bindings ADD COLUMN agent_id TEXT NOT NULL DEFAULT '';
