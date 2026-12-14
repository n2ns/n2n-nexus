-- A notice an assignee sends its task's owner (send with expectsReply false, not
-- a reply) does not wake the owner or hold its Stop: agent_messages gets back a
-- wake column, 1 for every other direct message. accept_reminded marks a
-- dispatch whose owner was told that it was not accepted in time.
DROP VIEW agent_inbox;
ALTER TABLE agent_messages ADD COLUMN wake INTEGER NOT NULL DEFAULT 1 CHECK (wake IN (0, 1));
ALTER TABLE task_dispatches ADD COLUMN accept_reminded INTEGER NOT NULL DEFAULT 0 CHECK (accept_reminded IN (0, 1));

-- As in 0008, with each direct message's own wake.
CREATE VIEW agent_inbox AS
    SELECT 'direct' AS kind, m.id, m.from_id, m.to_id, m.text,
           COALESCE(m.reply_to, m.reply_to_broadcast) AS reply_to,
           CASE WHEN m.reply_to IS NOT NULL THEN 'direct' WHEN m.reply_to_broadcast IS NOT NULL THEN 'broadcast' END AS reply_kind,
           NULL AS scope, m.status, m.created_at, m.expires_at, m.notified_at, m.read_at, m.expects_reply, m.wake, m.rowid AS seq
    FROM agent_messages m
    UNION ALL
    SELECT 'broadcast', b.id, b.from_id, d.to_id, b.text, NULL, NULL, b.project, d.status, b.created_at, b.expires_at,
           d.notified_at, d.read_at, b.expects_reply, d.wake, d.rowid
    FROM broadcast_deliveries d JOIN broadcasts b ON b.id = d.broadcast_id;
