-- Empty work_id marks delegated work whose result belongs to another task.
CREATE TABLE call_work (
    task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    work_id TEXT NOT NULL,
    session_id TEXT NOT NULL
);
CREATE INDEX idx_call_work ON call_work(work_id);

CREATE TABLE call_immediate (
    turn_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE
);

-- The work ID also deduplicates offline retries after the user handled a result.
CREATE TABLE call_items (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    task_id TEXT NOT NULL,
    turn_id TEXT NOT NULL,
    reason TEXT NOT NULL CHECK(reason IN ('completed','failed','blocked','banner')),
    text TEXT NOT NULL,
    at INTEGER NOT NULL,
    due INTEGER NOT NULL,
    snoozed INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL CHECK(state IN ('waiting','queued','active','banner','missed','seen'))
);
CREATE INDEX idx_call_due ON call_items(state,due);
CREATE INDEX idx_call_session ON call_items(session_id);

-- Only this line can own the active items. Both change in one transaction.
CREATE TABLE call_line (
    slot INTEGER PRIMARY KEY CHECK(slot=1),
    id TEXT NOT NULL,
    device TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('claimed','ringing','answered')),
    expires INTEGER NOT NULL
);
CREATE INDEX idx_chat_turn ON chat_events(json_extract(payload,'$.turn.id'));
CREATE INDEX idx_chat_prompt ON chat_events(json_extract(payload,'$.prompt.turnId'));

-- Existing pending dispatches have no originating turn IDs. Only the roots
-- can call. Do not replay work completed before the upgrade.
WITH current_dispatch AS (
    SELECT d.* FROM task_dispatches d JOIN tasks t ON t.id=d.task_id
    WHERE t.status IN ('running','pending') AND d.seq=(
        SELECT MAX(last.seq) FROM task_dispatches last WHERE last.task_id=d.task_id)
)
INSERT INTO call_work(task_id,work_id,session_id)
SELECT d.task_id, CASE WHEN EXISTS(
    SELECT 1 FROM current_dispatch parent WHERE parent.assignee_id=d.owner_id
) THEN '' ELSE 'task:'||d.task_id END, d.owner_id FROM current_dispatch d;

-- Cancellation runs outside the session lock. Invalidate the pending
-- decision in that transaction, before another device can claim it.
CREATE TRIGGER call_cancelled AFTER UPDATE OF status ON tasks WHEN NEW.status='cancelled' BEGIN
    UPDATE call_items SET state='seen'
    WHERE id=(SELECT work_id FROM call_work WHERE task_id=NEW.id)
      AND reason='blocked' AND state!='seen'
      AND NOT EXISTS (SELECT 1 FROM call_line WHERE state='answered' AND call_items.state='active');
    DELETE FROM call_line WHERE NOT EXISTS(SELECT 1 FROM call_items WHERE state='active');
END;
