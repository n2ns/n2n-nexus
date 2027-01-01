-- A member's meeting reply can arrive while a phone with a pending question is offline.
-- Keep the last non-member reply alongside it until the next prompt or non-member reply.
ALTER TABLE session_turns ADD COLUMN meeting_role TEXT NOT NULL DEFAULT '' CHECK (meeting_role IN ('', 'member', 'seat'));
ALTER TABLE session_turns ADD COLUMN prior_turn TEXT;
