-- Public meeting message numbers identify the opening, latest draft and outcome.
-- Open/current/deferred follow from the draft and the meeting's current proposal.
CREATE TABLE meeting_agenda (
    meeting_id TEXT NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    id INTEGER NOT NULL,
    title TEXT NOT NULL,
    draft_id INTEGER,
    outcome TEXT CHECK (outcome IN ('approved', 'rejected')),
    result_id INTEGER,
    decided_by TEXT,
    request_id TEXT,
    request_body TEXT,
    PRIMARY KEY (meeting_id, id),
    UNIQUE (meeting_id, draft_id),
    UNIQUE (meeting_id, decided_by, request_id),
    CHECK ((outcome IS NULL) = (result_id IS NULL) AND (outcome IS NULL) = (decided_by IS NULL)),
    CHECK (outcome IS NULL OR draft_id IS NOT NULL),
    CHECK ((request_id IS NULL) = (request_body IS NULL) AND (request_id IS NULL OR outcome IS NOT NULL))
);

-- Only the pending draft is identifiable in old meetings. Do not infer
-- earlier agenda items or user decisions from free-form messages.
INSERT INTO meeting_agenda (meeting_id, id, title, draft_id)
SELECT m.id, p.seq, substr(trim(p.text), 1, min(200, instr(trim(p.text) || char(10), char(10)) - 1)), p.seq
FROM meetings m JOIN meeting_messages p ON p.id = m.current_proposal_id
WHERE m.status = 'active';
