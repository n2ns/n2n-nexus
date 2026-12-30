-- Any program can connect under a client name of its own, so agent_sessions.client loses its list of
-- names: the protocol checks their form (owned by internal/agents).

-- SQLite cannot change a CHECK constraint, so the table is rebuilt as in 0019.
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
    SELECT id, client, name, note, cwd, created_at, retained_at,
    title, title_source, hostname, platform, utc_offset, label, environment, gone FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX idx_agent_sessions_name ON agent_sessions(name);
