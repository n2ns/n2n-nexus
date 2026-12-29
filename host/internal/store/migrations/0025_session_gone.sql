-- The conversation said that it does not come back: its program was taken off the
-- computer (owned by internal/agents). Any later activity clears it.
ALTER TABLE agent_sessions ADD COLUMN gone INTEGER NOT NULL DEFAULT 0;
