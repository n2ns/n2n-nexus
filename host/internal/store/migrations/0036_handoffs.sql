-- Handoffs of work from one conversation to a later one (owned by internal/agents). They are no tasks:
-- task lists and their subscriptions do not show them. The sessions may be gone, so their names are kept.
CREATE TABLE handoffs (
    id TEXT PRIMARY KEY,
    project TEXT NOT NULL,
    topic TEXT NOT NULL,
    content TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('open', 'taken', 'done')),
    author_id TEXT NOT NULL,
    author_name TEXT NOT NULL,
    -- who took it, '' while nobody has
    taker_id TEXT NOT NULL DEFAULT '',
    taker_name TEXT NOT NULL DEFAULT '',
    taken_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_handoffs_unfinished ON handoffs(project, topic) WHERE status <> 'done';

-- The repository a session works in, as its client names it at SessionStart; '' when it is in none or did not say.
ALTER TABLE agent_sessions ADD COLUMN project TEXT NOT NULL DEFAULT '';
