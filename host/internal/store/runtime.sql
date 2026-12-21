-- These objects live only on the host's single SQLite connection.
PRAGMA temp_store = MEMORY;

CREATE TEMP TABLE session_runtime (
    id TEXT PRIMARY KEY,
    status TEXT NOT NULL DEFAULT 'offline' CHECK(status IN ('working', 'idle', 'listening', 'offline')),
    stale_from TEXT NOT NULL DEFAULT '' CHECK(stale_from IN ('', 'working', 'idle')),
    last_active_at TEXT NOT NULL
);

CREATE TEMP VIEW session_states AS
    SELECT s.*, COALESCE(r.status, 'offline') AS status,
           COALESCE(r.stale_from, '') AS stale_from,
           COALESCE(r.last_active_at, s.retained_at) AS last_active_at,
           r.id IS NOT NULL AS has_runtime
    FROM main.agent_sessions s LEFT JOIN session_runtime r ON r.id = s.id;

CREATE TEMP TABLE tool_use_bindings (
    tool_use_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    agent_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX temp.idx_tool_use_bindings_created ON tool_use_bindings(created_at);

CREATE TEMP TABLE pi_client_pids (
    machine TEXT NOT NULL,
    client_pid INTEGER NOT NULL,
    session_id TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (machine, client_pid)
);

-- A TEMP table cannot reference a main table via a foreign key.
CREATE TEMP TRIGGER clear_session_runtime AFTER DELETE ON main.agent_sessions
BEGIN
    DELETE FROM session_runtime WHERE id = OLD.id;
    DELETE FROM tool_use_bindings WHERE session_id = OLD.id;
    DELETE FROM pi_client_pids WHERE session_id = OLD.id;
END;
