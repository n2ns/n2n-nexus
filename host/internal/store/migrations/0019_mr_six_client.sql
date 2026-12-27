-- Mr Six, a voice companion that talks to the host itself (owned by internal/agents).

-- agent_sessions.client gains 'mr-six'. SQLite cannot change a CHECK
-- constraint, so the table is rebuilt as in 0011, with the columns that 0015
-- and 0018 left; foreign keys are off while migrating, and the tables that
-- refer to agent_sessions keep their references by name.
CREATE TABLE agent_sessions_new (
    id TEXT PRIMARY KEY,
    client TEXT NOT NULL CHECK(client IN ('claude', 'codex', 'pi', 'antigravity', 'mr-six')),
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
    environment TEXT NOT NULL DEFAULT ''
);
INSERT INTO agent_sessions_new (id, client, name, note, cwd, created_at, retained_at,
    title, title_source, hostname, platform, utc_offset, label, environment)
    SELECT id, client, name, note, cwd, created_at, retained_at,
    title, title_source, hostname, platform, utc_offset, label, environment FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX idx_agent_sessions_name ON agent_sessions(name);
