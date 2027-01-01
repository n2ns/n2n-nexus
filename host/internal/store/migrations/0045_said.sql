-- How the user said the words of a message and what they answer (said in contract/errors.json), as JSON.
ALTER TABLE agent_messages ADD COLUMN said TEXT;
ALTER TABLE broadcasts ADD COLUMN said TEXT;
-- The turn in which a conversation wrote a message to a direct client, as JSON.
ALTER TABLE agent_messages ADD COLUMN turn TEXT;
ALTER TABLE broadcasts ADD COLUMN turn TEXT;
DROP VIEW agent_inbox;
CREATE VIEW agent_inbox AS
    SELECT 'direct' AS kind, m.id, m.from_id, m.to_id, m.text,
           COALESCE(m.reply_to, m.reply_to_broadcast) AS reply_to,
           CASE WHEN m.reply_to IS NOT NULL THEN 'direct' WHEN m.reply_to_broadcast IS NOT NULL THEN 'broadcast' END AS reply_kind,
           NULL AS scope, m.status, m.created_at, m.expires_at, m.notified_at, m.read_at, m.expects_reply, m.wake, m.rowid AS seq, m.report, m.request_id, m.reply_in_window,
           m.said, m.turn
    FROM agent_messages m
    UNION ALL
    SELECT 'broadcast', b.id, b.from_id, d.to_id, b.text, NULL, NULL, b.project, d.status, b.created_at, b.expires_at,
           d.notified_at, d.read_at, CASE WHEN d.reply_in_window THEN 0 ELSE b.expects_reply END,
           d.wake, d.rowid, NULL, b.request_id, d.reply_in_window, b.said, b.turn
    FROM broadcast_deliveries d JOIN broadcasts b ON b.id = d.broadcast_id;
-- The last turn in which the user said something to a session, as userTurn of a Turn.
CREATE TABLE user_turns (
    session_id TEXT PRIMARY KEY REFERENCES agent_sessions(id) ON DELETE CASCADE,
    turn TEXT NOT NULL
);
