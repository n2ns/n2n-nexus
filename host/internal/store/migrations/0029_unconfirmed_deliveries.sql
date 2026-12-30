-- The wakes and answers that a direct client has not confirmed, oldest first by rowid, to
-- deliver them again when the host was killed meanwhile (owned by internal/agents).
CREATE TABLE unconfirmed_deliveries (
    dispatch_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    -- JSON: what the delivery marked (keptDelivery)
    delivery TEXT NOT NULL
);
