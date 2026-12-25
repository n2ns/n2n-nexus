-- A conversation may read newer messages while an interruption holds older
-- ones back. Keep those reads across restarts until its ordinary cursor catches up.
CREATE TABLE meeting_read_ranges (
    instance_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    context_id TEXT NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    after_id INTEGER NOT NULL,
    last_read_id INTEGER NOT NULL CHECK (last_read_id > after_id),
    PRIMARY KEY (instance_id, context_id, after_id)
);

CREATE TRIGGER discard_covered_reads AFTER UPDATE OF last_read_id ON read_cursors
WHEN NEW.context_type = 'meeting'
BEGIN
    DELETE FROM meeting_read_ranges WHERE instance_id = NEW.instance_id
        AND context_id = NEW.context_id AND last_read_id <= NEW.last_read_id;
END;
