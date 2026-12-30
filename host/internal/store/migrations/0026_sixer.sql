-- The client 'mr-six' is called 'sixer', like the application (owned by internal/agents).

-- SQLite cannot change a CHECK constraint, so the table is rebuilt as in 0019. The ids and the names of
-- its sessions change with it, here and wherever another table holds them. Texts and events stay.
CREATE TABLE agent_sessions_new (
    id TEXT PRIMARY KEY,
    client TEXT NOT NULL CHECK(client IN ('claude', 'codex', 'pi', 'antigravity', 'sixer', 'web')),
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
    SELECT CASE WHEN id LIKE 'mr-six:%' THEN 'sixer' || substr(id, 7) ELSE id END,
    CASE client WHEN 'mr-six' THEN 'sixer' ELSE client END,
    CASE WHEN name LIKE 'mr-six@%' THEN 'sixer' || substr(name, 7) ELSE name END,
    note, cwd, created_at, retained_at,
    title, title_source, hostname, platform, utc_offset, label, environment, gone FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX idx_agent_sessions_name ON agent_sessions(name);

UPDATE agent_messages SET from_id = 'sixer' || substr(from_id, 7) WHERE from_id LIKE 'mr-six:%';
UPDATE agent_messages SET to_id = 'sixer' || substr(to_id, 7) WHERE to_id LIKE 'mr-six:%';
UPDATE agent_notices SET session_id = 'sixer' || substr(session_id, 7) WHERE session_id LIKE 'mr-six:%';
UPDATE agent_idle_subscriptions SET subscriber_id = 'sixer' || substr(subscriber_id, 7) WHERE subscriber_id LIKE 'mr-six:%';
UPDATE agent_idle_subscriptions SET target_id = 'sixer' || substr(target_id, 7) WHERE target_id LIKE 'mr-six:%';
UPDATE broadcasts SET from_id = 'sixer' || substr(from_id, 7) WHERE from_id LIKE 'mr-six:%';
UPDATE broadcast_deliveries SET to_id = 'sixer' || substr(to_id, 7) WHERE to_id LIKE 'mr-six:%';
UPDATE tasks SET creator_id = 'sixer' || substr(creator_id, 7) WHERE creator_id LIKE 'mr-six:%';
UPDATE task_dispatches SET owner_id = 'sixer' || substr(owner_id, 7) WHERE owner_id LIKE 'mr-six:%';
UPDATE task_dispatches SET assignee_id = 'sixer' || substr(assignee_id, 7) WHERE assignee_id LIKE 'mr-six:%';
UPDATE meetings SET initiator = 'sixer' || substr(initiator, 7) WHERE initiator LIKE 'mr-six:%';
UPDATE meetings SET seat_member_id = 'sixer' || substr(seat_member_id, 7) WHERE seat_member_id LIKE 'mr-six:%';
UPDATE meeting_members SET member_id = 'sixer' || substr(member_id, 7) WHERE member_id LIKE 'mr-six:%';
UPDATE meeting_approvers SET member_id = 'sixer' || substr(member_id, 7) WHERE member_id LIKE 'mr-six:%';
UPDATE meeting_stances SET member_id = 'sixer' || substr(member_id, 7) WHERE member_id LIKE 'mr-six:%';
UPDATE meeting_messages SET sender = 'sixer' || substr(sender, 7) WHERE sender LIKE 'mr-six:%';
UPDATE meeting_read_ranges SET instance_id = 'sixer' || substr(instance_id, 7) WHERE instance_id LIKE 'mr-six:%';
UPDATE global_messages SET sender = 'sixer' || substr(sender, 7) WHERE sender LIKE 'mr-six:%';
UPDATE global_docs SET updated_by = 'sixer' || substr(updated_by, 7) WHERE updated_by LIKE 'mr-six:%';
UPDATE read_cursors SET instance_id = 'sixer' || substr(instance_id, 7) WHERE instance_id LIKE 'mr-six:%';

UPDATE task_dispatches SET assignee_name = 'sixer' || substr(assignee_name, 7) WHERE assignee_name LIKE 'mr-six@%';
UPDATE task_dispatches SET owner_name = 'sixer' || substr(owner_name, 7) WHERE owner_name LIKE 'mr-six@%';
UPDATE meeting_members SET name = 'sixer' || substr(name, 7) WHERE name LIKE 'mr-six@%';
UPDATE meeting_messages SET sender_name = 'sixer' || substr(sender_name, 7) WHERE sender_name LIKE 'mr-six@%';
UPDATE global_messages SET sender_name = 'sixer' || substr(sender_name, 7) WHERE sender_name LIKE 'mr-six@%';

UPDATE meetings SET participants = replace(participants, '"mr-six:', '"sixer:') WHERE participants LIKE '%"mr-six:%';
UPDATE module_data SET value = replace(value, '"mr-six:', '"sixer:') WHERE value LIKE '%"mr-six:%';
