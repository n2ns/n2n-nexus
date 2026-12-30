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

-- After an interrupted Claude turn, automatic turns can read new meeting
-- rows without advancing the durable cursor past the suspended backlog.
CREATE TEMP TABLE interrupted_reads (
    instance_id TEXT NOT NULL,
    context_id TEXT NOT NULL,
    after_id INTEGER NOT NULL,
    last_read_id INTEGER NOT NULL,
    send_refused INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (instance_id, context_id)
);

-- Persist only actual reads above the boundary. Undoing a failed wake
-- restores the previous end, including the case of an empty range.
CREATE TEMP TRIGGER record_interrupted_read AFTER UPDATE OF last_read_id ON interrupted_reads
BEGIN
    DELETE FROM meeting_read_ranges WHERE instance_id = NEW.instance_id
        AND context_id = NEW.context_id AND after_id = NEW.after_id;
    INSERT INTO meeting_read_ranges (instance_id, context_id, after_id, last_read_id)
        SELECT NEW.instance_id, NEW.context_id, NEW.after_id, NEW.last_read_id
        WHERE NEW.last_read_id > NEW.after_id;
END;

CREATE TEMP VIEW current_read_cursors AS
    SELECT instance_id, 'meeting' AS context_type, context_id, last_read_id, send_refused
    FROM interrupted_reads
    UNION ALL
    SELECT instance_id, context_type, context_id, last_read_id, send_refused
    FROM main.read_cursors r
    WHERE context_type != 'meeting' OR NOT EXISTS (
        SELECT 1 FROM interrupted_reads i WHERE i.instance_id = r.instance_id AND i.context_id = r.context_id
    );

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
    DELETE FROM interrupted_reads WHERE instance_id = OLD.id;
    DELETE FROM tool_use_bindings WHERE session_id = OLD.id;
    DELETE FROM pi_client_pids WHERE session_id = OLD.id;
END;

-- The caller must review the same discussion it is about to close.
CREATE TEMP TABLE meeting_end_confirmations (
    meeting_id TEXT NOT NULL,
    identity_kind TEXT NOT NULL,
    caller_id TEXT NOT NULL,
    confirmation_id TEXT NOT NULL,
    PRIMARY KEY (meeting_id, identity_kind, caller_id)
);

CREATE TEMP TRIGGER invalidate_meeting_end AFTER INSERT ON main.meeting_messages
BEGIN
    DELETE FROM meeting_end_confirmations WHERE meeting_id = NEW.meeting_id;
END;

CREATE TEMP TRIGGER clear_meeting_end AFTER UPDATE OF status ON main.meetings
BEGIN
    DELETE FROM meeting_end_confirmations WHERE meeting_id = NEW.id;
END;
