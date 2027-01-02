-- What has happened for the user (Event in contract/errors.json). type names it, and the program of the user
-- decides what to do with it. status is that of a task or of the work. data has the sessions and the end of a
-- used up quota, and the fields of a draft.
-- held: the end of the work waits for the next stop of its session: 1 while something it started still runs,
-- 2 while the session has more to handle, until due.
-- asked, of a question: 1 the user has not answered, 2 they have said something to the session since, 3 the
-- session was asked whether that settled it.
-- rung: a device has rung for it since it came or was repeated. in_call: the line is about it.
-- state: the last one a device reported. told: the last one the session was told of.
-- gone: why it is not in the list any more (eventRemoved in contract/errors.json). The row of a result stays, so
-- that the same report does not bring it back.
CREATE TABLE user_events (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT '',
    task_id TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL,
    options TEXT NOT NULL DEFAULT '',
    confirm INTEGER NOT NULL DEFAULT 0,
    data TEXT NOT NULL DEFAULT '{}',
    at INTEGER NOT NULL,
    held INTEGER NOT NULL DEFAULT 0,
    due INTEGER NOT NULL DEFAULT 0,
    asked INTEGER NOT NULL DEFAULT 0,
    seen INTEGER NOT NULL DEFAULT 0,
    rung INTEGER NOT NULL DEFAULT 0,
    in_call INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT '',
    state_at INTEGER NOT NULL DEFAULT 0,
    told TEXT NOT NULL DEFAULT '',
    gone TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_user_events_gone ON user_events(gone);
CREATE INDEX idx_user_events_session ON user_events(session_id);

-- Questions, requested calls and results of tasks go on. Stalls, approvals and quotas are found anew.
INSERT INTO user_events(id,session_id,type,status,task_id,turn_id,text,options,confirm,at,held,due,asked,seen,rung,gone)
SELECT id,session_id,
    CASE WHEN asked BETWEEN 1 AND 3 THEN 'question' WHEN id LIKE 'exit:%' THEN 'exited' WHEN task_id!='' AND held=0 THEN 'task' ELSE 'work_done' END,
    CASE WHEN asked BETWEEN 1 AND 3 OR id LIKE 'exit:%' THEN '' WHEN reason='banner' THEN 'completed' ELSE reason END,
    task_id,turn_id,text,options,confirm,at,held,due,asked,viewed,rung OR (asked=0 AND held=0),
    -- What a phone judged by itself was no request of the user.
    CASE WHEN asked IN (2,3) THEN 'taken_back' WHEN asked=1 THEN '' WHEN state='seen' OR state='banner' AND held=0 AND task_id='' THEN 'seen' ELSE '' END
FROM call_items WHERE asked<4 AND id NOT LIKE 'stall:%' AND id NOT LIKE 'quota:%' AND id NOT LIKE 'running:%';

DROP TRIGGER call_cancelled;
DROP TABLE call_items;
DELETE FROM call_line;
ALTER TABLE call_line ADD COLUMN at INTEGER NOT NULL DEFAULT 0;

-- Cancellation runs outside the session lock. Take the pending decision back in that transaction, before a
-- device can claim it.
CREATE TRIGGER event_cancelled AFTER UPDATE OF status ON tasks WHEN NEW.status='cancelled' BEGIN
    UPDATE user_events SET gone='taken_back'
    WHERE id=(SELECT work_id FROM call_work WHERE task_id=NEW.id) AND type='task' AND status='blocked' AND gone='';
END;

-- The times that the program of a device has set (Limits in contract/errors.json), as JSON.
CREATE TABLE event_devices (
    id TEXT PRIMARY KEY,
    limits TEXT NOT NULL
);
-- kind: limit, missed or later. due: when it is repeated on the device; of limit, the time of the event it was for.
CREATE TABLE event_repeats (
    event_id TEXT NOT NULL REFERENCES user_events(id) ON DELETE CASCADE,
    device TEXT NOT NULL,
    kind TEXT NOT NULL,
    due INTEGER NOT NULL,
    done INTEGER NOT NULL,
    PRIMARY KEY (event_id, device, kind)
);
-- What came anew under the same ID begins anew.
CREATE TRIGGER event_anew AFTER UPDATE OF at ON user_events WHEN NEW.at!=OLD.at BEGIN
    DELETE FROM event_repeats WHERE event_id=NEW.id;
END;
-- The turns and files that a device of the user has received, and those the user has looked at.
CREATE TABLE said_states (
    id TEXT PRIMARY KEY,
    seen INTEGER NOT NULL,
    at INTEGER NOT NULL
);

-- A file says what it is, like all that comes on the other watches.
UPDATE module_data SET value=json_set(value,'$.type','file','$.way','media')
WHERE module='nexus-attachments' AND key LIKE 'meta/%';
