-- The requestId with which a conversation sent a broadcast ('' without one),
-- and the receipts of report_task calls that carried a requestId so retries
-- return the original receipt without re-applying or sending another message
-- (owned by internal/agents).
ALTER TABLE broadcasts ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_broadcasts_request ON broadcasts(from_id, request_id) WHERE request_id != '';

CREATE TABLE task_report_requests (
    session_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    dispatch_id TEXT NOT NULL,
    status TEXT NOT NULL,
    revision INTEGER NOT NULL,
    applied INTEGER NOT NULL CHECK (applied IN (0, 1)),
    created_at TEXT NOT NULL,
    PRIMARY KEY (session_id, request_id)
);
