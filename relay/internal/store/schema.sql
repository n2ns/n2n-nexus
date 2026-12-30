CREATE TABLE IF NOT EXISTS devices (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('host', 'phone')),
    token_hash TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    revoked_at INTEGER,
    last_seen_at INTEGER
);

CREATE TABLE IF NOT EXISTS hosts (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    device INTEGER NOT NULL REFERENCES devices (id)
);

-- Tool calls that the host has not answered yet. The numbers are never used twice:
-- a connection remembers how far it has got.
CREATE TABLE IF NOT EXISTS calls (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    device INTEGER NOT NULL REFERENCES devices (id),
    host TEXT NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    request_id TEXT NOT NULL,
    call BLOB NOT NULL,
    -- A host has got it, or may have.
    given INTEGER NOT NULL DEFAULT 0,
    UNIQUE (host, device, request_id)
);

CREATE INDEX IF NOT EXISTS calls_in_order ON calls (host, seq);

-- Answers that the device has not confirmed yet. Each has taken the place of its call.
CREATE TABLE IF NOT EXISTS answers (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    device INTEGER NOT NULL REFERENCES devices (id),
    host TEXT NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    request_id TEXT NOT NULL,
    status INTEGER NOT NULL,
    body BLOB,
    UNIQUE (host, device, request_id)
);
CREATE INDEX IF NOT EXISTS answers_in_order ON answers (host, device, seq);

CREATE TABLE IF NOT EXISTS admin_login (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    password_hash TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_sessions (
    token_hash TEXT PRIMARY KEY,
    expires_at INTEGER NOT NULL
);

PRAGMA user_version = 2;
