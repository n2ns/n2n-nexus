-- asked: 1 the user has not answered, 2 they have said something to the session since, 3 the session was
-- asked whether that settled it, 4 answered while its call goes on. A settled question is deleted.
-- rung: its phone has rung, so it does not ring again by itself. viewed: the user has seen it.
ALTER TABLE call_items ADD COLUMN rung INTEGER NOT NULL DEFAULT 0;
ALTER TABLE call_items ADD COLUMN viewed INTEGER NOT NULL DEFAULT 0;
UPDATE call_items SET rung=1 WHERE state='missed';
-- A missed call about a blocked task was not taken back when the task went on. It is over with its task.
UPDATE call_items SET state='seen' WHERE reason='blocked' AND task_id!='' AND state IN ('missed','banner')
    AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id=call_items.task_id AND t.status IN ('pending','running'));
DELETE FROM call_items WHERE id LIKE 'ask:%' AND (asked=0 OR state='seen') AND state!='active';
