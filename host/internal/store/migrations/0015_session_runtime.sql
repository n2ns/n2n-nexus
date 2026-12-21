-- Keep profile retention independent of process-local presence.
DROP TABLE tool_use_bindings;
DROP TABLE pi_client_pids;
ALTER TABLE agent_sessions DROP COLUMN status;
ALTER TABLE agent_sessions DROP COLUMN stale_from;
ALTER TABLE agent_sessions RENAME COLUMN last_active_at TO retained_at;
