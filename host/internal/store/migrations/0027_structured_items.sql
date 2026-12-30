-- What a report message and a notice are about, as data beside the text written for a model, for the
-- clients that read the items of a wake themselves (owned by internal/agents). NULL: nothing is known.
--   agent_messages.report: {"taskId", "dispatchId", "status", "text", "resultUri"} of a task report.
--   agent_notices.data: {"type", ...}, see schemas.wakeOutput in contract/hook.json.
DROP VIEW agent_inbox;
ALTER TABLE agent_messages ADD COLUMN report TEXT;
ALTER TABLE agent_notices ADD COLUMN data TEXT;

-- The reports that wait for their owner during the upgrade: only one whose text is what its dispatch
-- says now. An older report of the same dispatch cannot be told apart from it otherwise.
UPDATE agent_messages SET report = (
    SELECT json_object('taskId', d.task_id, 'dispatchId', d.id, 'status', d.status, 'text', d.report, 'resultUri', d.result_uri)
    FROM task_dispatches d
    WHERE d.owner_id = agent_messages.to_id AND d.assignee_id = agent_messages.from_id
        AND agent_messages.text = 'Task ' || d.task_id || ', dispatch ' || d.id || ': ' || d.status || '.' || char(10) || char(10) || d.report
            || CASE WHEN d.result_uri = '' THEN '' ELSE char(10) || char(10) || 'Evidence: ' || d.result_uri END)
    WHERE status = 'unread';

-- As in 0014, with the report of a direct message.
CREATE VIEW agent_inbox AS
    SELECT 'direct' AS kind, m.id, m.from_id, m.to_id, m.text,
           COALESCE(m.reply_to, m.reply_to_broadcast) AS reply_to,
           CASE WHEN m.reply_to IS NOT NULL THEN 'direct' WHEN m.reply_to_broadcast IS NOT NULL THEN 'broadcast' END AS reply_kind,
           NULL AS scope, m.status, m.created_at, m.expires_at, m.notified_at, m.read_at, m.expects_reply, m.wake, m.rowid AS seq, m.report
    FROM agent_messages m
    UNION ALL
    SELECT 'broadcast', b.id, b.from_id, d.to_id, b.text, NULL, NULL, b.project, d.status, b.created_at, b.expires_at,
           d.notified_at, d.read_at, b.expects_reply, d.wake, d.rowid, NULL
    FROM broadcast_deliveries d JOIN broadcasts b ON b.id = d.broadcast_id;
