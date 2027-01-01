-- The user asked to be called when the work of this session is done. told: a call has said
-- that it stopped while something it started still ran.
CREATE TABLE call_done (
    session_id TEXT PRIMARY KEY REFERENCES agent_sessions(id) ON DELETE CASCADE,
    at INTEGER NOT NULL,
    told INTEGER NOT NULL DEFAULT 0
);
-- asked: a question the session called the user with, until the user says something to it.
ALTER TABLE call_items ADD COLUMN asked INTEGER NOT NULL DEFAULT 0;
-- held: the requested call waits for the next stop of the session: 1 while something it
-- started still runs, 2 while the session has more to handle.
ALTER TABLE call_items ADD COLUMN held INTEGER NOT NULL DEFAULT 0;
