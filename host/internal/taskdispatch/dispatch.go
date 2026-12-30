// Package taskdispatch shares the task handoff rules used by task and inbox operations.
package taskdispatch

import (
	"database/sql"
	"time"

	"nexus/host/internal/store"
)

// These SQL expressions use t for the task and d for a dispatch.
const Deadline = "CAST(ROUND(unixepoch(t.created_at, 'subsec') * 1000) AS INTEGER) + t.ttl"
const LatestSeq = "(SELECT max(last.seq) FROM task_dispatches last WHERE last.task_id = t.id)"
const Current = "d.seq = " + LatestSeq

// Known: the assignee has reported on the dispatch or was shown its message, whole or cut.
const Known = `(d.status <> 'assigned' OR EXISTS (SELECT 1 FROM agent_messages m
	WHERE m.id = d.message_id AND (m.status = 'read' OR m.notified_at IS NOT NULL)))`

// NewTaskID returns a task ID: "task_", the host's local time to the second and four random characters.
func NewTaskID(now time.Time) string {
	return "task_" + store.CompactTime(now) + "_" + store.RandomSuffix()
}

// InvalidateMessage revokes the unread assignment in the caller's transaction.
func InvalidateMessage(tx *sql.Tx, messageID string) error {
	_, err := tx.Exec("UPDATE agent_messages SET status = 'expired' WHERE id = ? AND status = 'unread'", messageID)
	return err
}
