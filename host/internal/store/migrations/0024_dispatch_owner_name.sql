-- Keep the display name even after the owner's session is cleaned up.
ALTER TABLE task_dispatches ADD COLUMN owner_name TEXT NOT NULL DEFAULT '';
UPDATE task_dispatches SET owner_name = COALESCE(
    (SELECT COALESCE(NULLIF(title, ''), name) FROM agent_sessions WHERE id = owner_id), '');
