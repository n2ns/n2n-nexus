package store

import "strings"

// SessionExpiry captures the host's presence rules before a database transaction.
type SessionExpiry struct {
	StaleBefore                      string
	Disconnected, Protected, Expired []string
}

// Condition matches stale session_runtime rows without changing their status.
func (e SessionExpiry) Condition() (string, []any) {
	where := "status IN ('idle', 'working') AND last_active_at < ?"
	args := []any{e.StaleBefore}
	list := func(ids []string) string {
		for _, id := range ids {
			args = append(args, id)
		}
		return "(?" + strings.Repeat(",?", len(ids)-1) + ")"
	}
	if len(e.Disconnected) > 0 {
		where += " OR (status = 'idle' AND id IN " + list(e.Disconnected) + ")"
	}
	if len(e.Protected) > 0 {
		where = "(" + where + ") AND (status != 'working' OR id NOT IN " + list(e.Protected) + ")"
	}
	if len(e.Expired) > 0 {
		where += " OR id IN " + list(e.Expired)
	}
	return where, args
}
