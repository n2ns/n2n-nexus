-- The answers that a session offers with its question, a JSON array of strings; empty without any.
ALTER TABLE call_items ADD COLUMN options TEXT NOT NULL DEFAULT '';
