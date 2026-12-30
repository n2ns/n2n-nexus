-- Any program can connect under a client name of its own, so agent_sessions.client loses its list of
-- names: the protocol checks their form (owned by internal/agents). The sessions of 'mr-six' belong to
-- two programs, which have their own names now: 'mr-six:worker' becomes 'ai-worker:worker', and every
-- other session one of 'sixer'. The worker of each computer registers under an ID of its own now, so the
-- old one does not come back.

-- SQLite cannot change a CHECK constraint, so the table is rebuilt as in 0019. The ids and the names of
-- the renamed sessions change with it, here and wherever another table holds them. Texts and events stay.
CREATE TABLE agent_sessions_new (
    id TEXT PRIMARY KEY,
    client TEXT NOT NULL,
    name TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    cwd TEXT NOT NULL,
    created_at TEXT NOT NULL,
    retained_at TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    title_source TEXT NOT NULL DEFAULT '' CHECK (title_source IN ('', 'client', 'self')),
    hostname TEXT NOT NULL,
    platform TEXT NOT NULL CHECK (platform IN ('darwin', 'linux', 'wsl', 'win32')),
    utc_offset INTEGER NOT NULL CHECK (utc_offset BETWEEN -1440 AND 1440),
    label TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT '',
    gone INTEGER NOT NULL DEFAULT 0
);
INSERT INTO agent_sessions_new (id, client, name, note, cwd, created_at, retained_at,
    title, title_source, hostname, platform, utc_offset, label, environment, gone)
    SELECT CASE WHEN id = 'mr-six:worker' THEN 'ai-worker:worker' WHEN id LIKE 'mr-six:%' THEN 'sixer' || substr(id, 7) ELSE id END,
    CASE WHEN id = 'mr-six:worker' THEN 'ai-worker' WHEN client = 'mr-six' THEN 'sixer' ELSE client END,
    CASE WHEN name NOT LIKE 'mr-six@%' THEN name WHEN id = 'mr-six:worker' THEN 'ai-worker' || substr(name, 7) ELSE 'sixer' || substr(name, 7) END,
    note, cwd, created_at, retained_at,
    title, title_source, hostname, platform, utc_offset, label, environment,
    CASE WHEN id = 'mr-six:worker' THEN 1 ELSE gone END FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX idx_agent_sessions_name ON agent_sessions(name);

-- The names first: whose name it is shows in the old id beside it.
UPDATE task_dispatches SET assignee_name = CASE assignee_id WHEN 'mr-six:worker' THEN 'ai-worker' ELSE 'sixer' END || substr(assignee_name, 7) WHERE assignee_name LIKE 'mr-six@%';
UPDATE task_dispatches SET owner_name = CASE owner_id WHEN 'mr-six:worker' THEN 'ai-worker' ELSE 'sixer' END || substr(owner_name, 7) WHERE owner_name LIKE 'mr-six@%';
UPDATE meeting_members SET name = CASE member_id WHEN 'mr-six:worker' THEN 'ai-worker' ELSE 'sixer' END || substr(name, 7) WHERE name LIKE 'mr-six@%';
UPDATE meeting_messages SET sender_name = CASE sender WHEN 'mr-six:worker' THEN 'ai-worker' ELSE 'sixer' END || substr(sender_name, 7) WHERE sender_name LIKE 'mr-six@%';
UPDATE global_messages SET sender_name = CASE sender WHEN 'mr-six:worker' THEN 'ai-worker' ELSE 'sixer' END || substr(sender_name, 7) WHERE sender_name LIKE 'mr-six@%';

UPDATE agent_messages SET from_id = CASE from_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(from_id, 7) END WHERE from_id LIKE 'mr-six:%';
UPDATE agent_messages SET to_id = CASE to_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(to_id, 7) END WHERE to_id LIKE 'mr-six:%';
UPDATE agent_notices SET session_id = CASE session_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(session_id, 7) END WHERE session_id LIKE 'mr-six:%';
UPDATE agent_idle_subscriptions SET subscriber_id = CASE subscriber_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(subscriber_id, 7) END WHERE subscriber_id LIKE 'mr-six:%';
UPDATE agent_idle_subscriptions SET target_id = CASE target_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(target_id, 7) END WHERE target_id LIKE 'mr-six:%';
UPDATE broadcasts SET from_id = CASE from_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(from_id, 7) END WHERE from_id LIKE 'mr-six:%';
UPDATE broadcast_deliveries SET to_id = CASE to_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(to_id, 7) END WHERE to_id LIKE 'mr-six:%';
UPDATE tasks SET creator_id = CASE creator_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(creator_id, 7) END WHERE creator_id LIKE 'mr-six:%';
UPDATE task_dispatches SET owner_id = CASE owner_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(owner_id, 7) END WHERE owner_id LIKE 'mr-six:%';
UPDATE task_dispatches SET assignee_id = CASE assignee_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(assignee_id, 7) END WHERE assignee_id LIKE 'mr-six:%';
UPDATE meetings SET initiator = CASE initiator WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(initiator, 7) END WHERE initiator LIKE 'mr-six:%';
UPDATE meetings SET seat_member_id = CASE seat_member_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(seat_member_id, 7) END WHERE seat_member_id LIKE 'mr-six:%';
UPDATE meeting_members SET member_id = CASE member_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(member_id, 7) END WHERE member_id LIKE 'mr-six:%';
UPDATE meeting_approvers SET member_id = CASE member_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(member_id, 7) END WHERE member_id LIKE 'mr-six:%';
UPDATE meeting_stances SET member_id = CASE member_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(member_id, 7) END WHERE member_id LIKE 'mr-six:%';
UPDATE meeting_messages SET sender = CASE sender WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(sender, 7) END WHERE sender LIKE 'mr-six:%';
UPDATE meeting_read_ranges SET instance_id = CASE instance_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(instance_id, 7) END WHERE instance_id LIKE 'mr-six:%';
UPDATE global_messages SET sender = CASE sender WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(sender, 7) END WHERE sender LIKE 'mr-six:%';
UPDATE global_docs SET updated_by = CASE updated_by WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(updated_by, 7) END WHERE updated_by LIKE 'mr-six:%';
UPDATE read_cursors SET instance_id = CASE instance_id WHEN 'mr-six:worker' THEN 'ai-worker:worker' ELSE 'sixer' || substr(instance_id, 7) END WHERE instance_id LIKE 'mr-six:%';

UPDATE meetings SET participants = replace(replace(participants, '"mr-six:worker"', '"ai-worker:worker"'), '"mr-six:', '"sixer:') WHERE participants LIKE '%"mr-six:%';
UPDATE module_data SET value = replace(replace(value, '"mr-six:worker"', '"ai-worker:worker"'), '"mr-six:', '"sixer:') WHERE value LIKE '%"mr-six:%';
