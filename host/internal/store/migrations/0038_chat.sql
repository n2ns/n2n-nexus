-- The cursor never restarts as the oldest rows leave the replay window.
CREATE TABLE chat_events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    payload TEXT NOT NULL
);
CREATE INDEX idx_chat_session ON chat_events(session_id);

ALTER TABLE session_turns ADD COLUMN origins TEXT NOT NULL DEFAULT '{"sources":["unknown"],"received":[]}';
ALTER TABLE session_turns ADD COLUMN pending_sent TEXT NOT NULL DEFAULT '[]';
-- Messages sent on either side of a held Stop may have the same timestamp.
-- Collect the actual inserts in the transaction that made them.
CREATE TRIGGER chat_sent AFTER INSERT ON agent_messages BEGIN
    UPDATE session_turns SET pending_sent=json_insert(pending_sent,'$[#]',NEW.id)
    WHERE session_id=NEW.from_id AND started_at!='';
END;
CREATE TRIGGER chat_broadcast AFTER INSERT ON broadcasts BEGIN
    UPDATE session_turns SET pending_sent=json_insert(pending_sent,'$[#]',NEW.id)
    WHERE session_id=NEW.from_id AND started_at!='';
END;

ALTER TABLE agent_messages ADD COLUMN reply_in_window INTEGER NOT NULL DEFAULT 0 CHECK(reply_in_window IN (0,1));
ALTER TABLE broadcast_deliveries ADD COLUMN reply_in_window INTEGER NOT NULL DEFAULT 0 CHECK(reply_in_window IN (0,1));
DROP VIEW agent_inbox;
CREATE VIEW agent_inbox AS
    SELECT 'direct' AS kind, m.id, m.from_id, m.to_id, m.text,
           COALESCE(m.reply_to, m.reply_to_broadcast) AS reply_to,
           CASE WHEN m.reply_to IS NOT NULL THEN 'direct' WHEN m.reply_to_broadcast IS NOT NULL THEN 'broadcast' END AS reply_kind,
           NULL AS scope, m.status, m.created_at, m.expires_at, m.notified_at, m.read_at, m.expects_reply, m.wake, m.rowid AS seq, m.report, m.request_id, m.reply_in_window
    FROM agent_messages m
    UNION ALL
    SELECT 'broadcast', b.id, b.from_id, d.to_id, b.text, NULL, NULL, b.project, d.status, b.created_at, b.expires_at,
           d.notified_at, d.read_at, CASE WHEN d.reply_in_window THEN 0 ELSE b.expects_reply END,
           d.wake, d.rowid, NULL, b.request_id, d.reply_in_window
    FROM broadcast_deliveries d JOIN broadcasts b ON b.id = d.broadcast_id;
