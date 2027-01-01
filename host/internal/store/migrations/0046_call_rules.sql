-- asked: the session was asked once whether what goes on belongs to the work. done: it said that the
-- work is done and only something like a server goes on.
ALTER TABLE call_done ADD COLUMN asked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE call_done ADD COLUMN done INTEGER NOT NULL DEFAULT 0;
-- The phone's guess whether the user asked for a call is not used any more.
DROP TABLE call_immediate;
-- A result does not ring any more unless the user asked for a call.
UPDATE call_items SET state='banner' WHERE state='waiting' AND held=0 AND snoozed=0 AND reason IN ('completed','failed');
