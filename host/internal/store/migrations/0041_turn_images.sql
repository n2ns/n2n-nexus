-- The images a turn links to, as in Turn of contract/errors.json.
ALTER TABLE session_turns ADD COLUMN images TEXT NOT NULL DEFAULT '[]';
