ALTER TABLE tasks ADD COLUMN project TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN creator_id TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_tasks_project ON tasks(project);

CREATE TABLE task_dispatches (
    seq INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    previous_id TEXT NOT NULL DEFAULT '',
    owner_id TEXT NOT NULL,
    assignee_id TEXT NOT NULL,
    assignee_name TEXT NOT NULL,
    brief TEXT NOT NULL,
    message_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'assigned'
        CHECK (status IN ('assigned', 'accepted', 'blocked', 'completed', 'failed')),
    revision INTEGER NOT NULL DEFAULT 0,
    report TEXT NOT NULL DEFAULT '',
    result_uri TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_task_dispatches_task ON task_dispatches(task_id, seq DESC);
CREATE INDEX idx_task_dispatches_owner ON task_dispatches(owner_id);
CREATE UNIQUE INDEX idx_task_dispatches_message ON task_dispatches(message_id);
