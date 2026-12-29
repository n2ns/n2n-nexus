-- The requestId with which a conversation created a task by assign_task, '' without
-- one (owned by internal/agents). Repeating the request finds the task again.
ALTER TABLE tasks ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_tasks_request ON tasks(creator_id, request_id) WHERE request_id != '';
