-- The question waits only for the user's go-ahead. It has no options then.
ALTER TABLE call_items ADD COLUMN confirm INTEGER NOT NULL DEFAULT 0;
