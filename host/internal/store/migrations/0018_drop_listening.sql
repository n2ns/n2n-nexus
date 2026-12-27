-- The listen tool is gone: the background wait wakes an idle session.
ALTER TABLE agent_sessions DROP COLUMN listening;
