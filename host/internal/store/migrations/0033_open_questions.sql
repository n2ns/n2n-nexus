-- What a session asks its user and goes on without the answer (owned by internal/agents), while it is open:
-- the host sends it to the links again after a restart. The other approvals come back with their hooks.
CREATE TABLE open_questions (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    -- the tool call that asked
    call_id TEXT NOT NULL,
    asked_at TEXT NOT NULL,
    tool TEXT NOT NULL,
    -- JSON: the input of the call, '' when it was too long
    input TEXT NOT NULL,
    -- JSON: the questions that are not answered yet, and the number of each in the call
    questions TEXT NOT NULL,
    numbers TEXT NOT NULL
);
