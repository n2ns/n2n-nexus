package agents

import "nexus/host/internal/api"

// ListOnlineSessions returns the sessions that are not offline without
// creating or modifying any session row.
func (a *Agents) ListOnlineSessions() ([]api.OnlineSession, error) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	now := a.o.Clock.Now()
	if err := a.expireMonitors(now); err != nil {
		return nil, err
	}
	where, args := a.sessionExpiry(now).Condition()
	rows, err := a.storage.db().QueryContext(bg,
		"SELECT id, name, client FROM session_states WHERE status != 'offline' AND NOT ("+where+") ORDER BY last_active_at DESC, id ASC",
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.OnlineSession{}
	for rows.Next() {
		var s api.OnlineSession
		if err := rows.Scan(&s.ID, &s.Name, &s.Client); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
