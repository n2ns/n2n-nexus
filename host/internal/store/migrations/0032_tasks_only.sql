-- A client declares this on each SessionStart. Earlier clients receive broadcasts.
ALTER TABLE agent_sessions ADD COLUMN tasks_only INTEGER NOT NULL DEFAULT 0 CHECK (tasks_only IN (0, 1));

-- A retry returns the original names, even after a rename or partial delivery cleanup.
ALTER TABLE broadcasts ADD COLUMN recipients TEXT NOT NULL DEFAULT '[]';
UPDATE broadcasts SET recipients = (
    SELECT json_group_array(json_object('id', d.to_id, 'name', s.name))
    FROM broadcast_deliveries d JOIN agent_sessions s ON s.id = d.to_id
    WHERE d.broadcast_id = broadcasts.id
) WHERE request_id != '';
