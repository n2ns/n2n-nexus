-- Sessions that need the user: a command that runs too long, or a session that
-- does not respond. The host drops them at start, but for a replacement under way.
CREATE TABLE stalls (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	state TEXT NOT NULL,
	command TEXT NOT NULL DEFAULT '',
	command_id TEXT NOT NULL DEFAULT '',
	since INTEGER NOT NULL,
	work TEXT NOT NULL DEFAULT '',
	tried TEXT NOT NULL DEFAULT '',
	handoff_id TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT ''
);
