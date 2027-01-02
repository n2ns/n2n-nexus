-- number: the phone number of the installation (phoneNumber in contract/errors.json), '' until it registers one.
ALTER TABLE event_devices ADD COLUMN number TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_event_devices_number ON event_devices(number) WHERE number!='';
-- The primary phone of this host, '' for none. revision goes up with every change, so that a choice made before
-- another one is refused when it arrives after it.
CREATE TABLE primary_phone (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    device TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 0
);
INSERT INTO primary_phone(id) VALUES(1);
-- The installation from which a direct client speaks as this session.
CREATE TABLE phone_sessions (
    session_id TEXT PRIMARY KEY,
    device TEXT NOT NULL
);
-- What a session works on now came from this phone, '' for a computer.
CREATE TABLE session_origins (
    session_id TEXT PRIMARY KEY REFERENCES agent_sessions(id) ON DELETE CASCADE,
    device TEXT NOT NULL
);
ALTER TABLE call_work ADD COLUMN device TEXT NOT NULL DEFAULT '';
-- device: the phone whose work the event is about, and the only one it is for. for_main: the work came from a
-- computer, and the event is for the primary phone, or for any while the host has none. Neither: it is for any.
ALTER TABLE user_events ADD COLUMN device TEXT NOT NULL DEFAULT '';
ALTER TABLE user_events ADD COLUMN for_main INTEGER NOT NULL DEFAULT 0;
-- Questions, requested calls and results from before are for any phone, as they were.
-- One request for each phone that the session has work of, '' for a computer.
CREATE TABLE call_done_new (
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    device TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL,
    asked INTEGER NOT NULL DEFAULT 0,
    done INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (session_id, device)
);
INSERT INTO call_done_new(session_id,at,asked,done) SELECT session_id,at,asked,done FROM call_done;
DROP TABLE call_done;
ALTER TABLE call_done_new RENAME TO call_done;
