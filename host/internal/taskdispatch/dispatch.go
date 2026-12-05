// Package taskdispatch shares the task handoff rules used by task and inbox operations.
package taskdispatch

import "database/sql"

// These SQL expressions use t for the task and d for a dispatch.
const Deadline = "CAST(ROUND(unixepoch(t.created_at, 'subsec') * 1000) AS INTEGER) + t.ttl"
const LatestSeq = "(SELECT max(last.seq) FROM task_dispatches last WHERE last.task_id = t.id)"
const Current = "d.seq = " + LatestSeq

// InvalidateMessage revokes the unread assignment in the caller's transaction.
func InvalidateMessage(tx *sql.Tx, messageID string) error {
	_, err := tx.Exec("UPDATE agent_messages SET status = 'expired' WHERE id = ? AND status = 'unread'", messageID)
	return err
}
