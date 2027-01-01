-- What each response of a model used, as the computers report it from the records of their clients.
CREATE TABLE usage_records (
    id TEXT PRIMARY KEY,
    computer TEXT NOT NULL,
    client TEXT NOT NULL,
    session_id TEXT NOT NULL,
    model TEXT NOT NULL,
    fast INTEGER NOT NULL,
    project TEXT NOT NULL,
    began INTEGER NOT NULL,
    at INTEGER NOT NULL,
    input INTEGER NOT NULL,
    cache_read INTEGER NOT NULL,
    cache_write INTEGER NOT NULL,
    cache_write_long INTEGER NOT NULL,
    output INTEGER NOT NULL
);
CREATE INDEX idx_usage_records_at ON usage_records(at);
CREATE INDEX idx_usage_records_session ON usage_records(session_id, at);
CREATE INDEX idx_usage_records_computer ON usage_records(computer, at);
-- When a session worked, without the time it waited for the user.
CREATE TABLE work_spans (
    id INTEGER PRIMARY KEY,
    session_id TEXT NOT NULL,
    turn_id TEXT NOT NULL,
    project TEXT NOT NULL,
    started INTEGER NOT NULL,
    ended INTEGER NOT NULL
);
CREATE INDEX idx_work_spans_ended ON work_spans(ended);
CREATE INDEX idx_work_spans_turn ON work_spans(turn_id);
-- When a session had an assigned task in hand: accepted to the next report. ended is NULL until then.
CREATE TABLE task_spans (
    id INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL,
    dispatch_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    project TEXT NOT NULL,
    started INTEGER NOT NULL,
    ended INTEGER
);
CREATE INDEX idx_task_spans_task ON task_spans(task_id);
CREATE INDEX idx_task_spans_session ON task_spans(session_id);
-- Nothing before this moment counts.
CREATE TABLE usage_start (at INTEGER NOT NULL);
