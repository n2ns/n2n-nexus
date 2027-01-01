-- Reserve a phone request before a computer is told to start a process.
CREATE TABLE project_launches (
    owner TEXT NOT NULL,
    request_id TEXT NOT NULL,
    launch_id TEXT NOT NULL UNIQUE,
    fingerprint TEXT NOT NULL,
    result TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (owner, request_id)
);
