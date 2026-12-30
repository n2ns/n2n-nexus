-- The turn of each session of a coding client (owned by internal/agents): when it began, and what the
-- session said at the end of its last one until its user prompts it again.
CREATE TABLE session_turns (
    session_id TEXT PRIMARY KEY,
    -- '' when no prompt was seen
    started_at TEXT NOT NULL,
    -- '' while no ended turn is kept; the rest belongs to it
    turn_id TEXT NOT NULL DEFAULT '',
    ended_at TEXT NOT NULL DEFAULT '',
    outcome TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL DEFAULT '',
    -- JSON: the ids of the messages sent during it
    sent TEXT NOT NULL DEFAULT '[]'
);
