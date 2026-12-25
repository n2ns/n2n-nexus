-- Pre-existing dispatches have no record of presence at assignment time.
ALTER TABLE task_dispatches ADD COLUMN assignee_status TEXT
    CHECK (assignee_status IN ('working', 'idle', 'listening', 'offline'));
