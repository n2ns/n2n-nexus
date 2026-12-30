-- The last wake of a direct client that it has not confirmed, to deliver it again
-- when the host was killed meanwhile (owned by internal/agents).
CREATE TABLE unconfirmed_wakes (
    session_id TEXT PRIMARY KEY,
    -- JSON: what the wake marked (keptWake)
    wake TEXT NOT NULL
);
