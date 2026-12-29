-- The requestId with which a conversation sent a message by send, '' without one
-- (owned by internal/agents). Repeating the request finds the message again.
ALTER TABLE agent_messages ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_agent_messages_request ON agent_messages(from_id, request_id) WHERE request_id != '';
