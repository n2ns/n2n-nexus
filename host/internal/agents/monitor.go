package agents

import "time"

// A session gets a fresh monitor on resume. Until its first pulse, use
// normal expiry: a hook may be unable to locate or launch a monitor.
// All access, including timer callbacks, is under Agents.mu.
type sessionMonitor struct {
	client, token string
	until         time.Time
	timer, reaper *time.Timer
	postTurnWait  bool
	continued     bool
	shared        bool
}

// mrSix is the client of Mr Six, a voice companion that calls the host itself,
// without the npm adapter: it registers with SessionStart, stays online with
// SessionPulse, leaves with SessionEnd, and has no turns.
const mrSix = "mr-six"

// listenWhileRunning: Mr Six is its process, so a pulse of it proves what a
// background wait proves for a conversation, also after a break (mu held).
func (a *Agents) listenWhileRunning(id string) error {
	s, err := getSession(a.storage.db(), id)
	if err != nil || s == nil || s.Status == "listening" {
		return err
	}
	return a.storage.setStatus(id, "listening")
}

// A separate waiter can arrive on either side of a Stop decision.
// A blocked Stop continues the turn even if an ordinary wait arrives later.
func (a *Agents) monitorTurn(id string, continued bool) {
	if m := a.monitors[id]; m != nil {
		m.continued = continued
		m.postTurnWait = false
	}
}

func (a *Agents) forgetMonitor(id string) {
	if m := a.monitors[id]; m != nil && m.timer != nil {
		m.timer.Stop()
	}
	if m := a.monitors[id]; m != nil && m.reaper != nil {
		m.reaper.Stop()
	}
	delete(a.monitors, id)
	a.monitorOwners[id] = nil
}

func (a *Agents) offerMonitor(client string, input, out map[string]any) map[string]any {
	event, _ := input["hook_event_name"].(string)
	session, _ := input["session_id"].(string)
	agent, _ := input["agent_id"].(string)
	if session == "" || agent != "" || (event != "SessionStart" && event != "UserPromptSubmit") {
		return out
	}
	id := sessionKey(client, session)
	if event == "SessionStart" && input["source"] != "compact" {
		a.forgetMonitor(id)
	}
	token, _ := input["monitor_id"].(string)
	if token == "" {
		// A new prompt without an offer cannot confirm the disconnected owner.
		if event == "UserPromptSubmit" && a.monitorOwners[id] != nil {
			a.forgetMonitor(id)
		}
		return out
	}
	if m := a.monitors[id]; m != nil && m.timer != nil {
		return out
	}
	a.forgetMonitor(id)
	delete(a.monitorOwners, id)
	a.monitors[id] = &sessionMonitor{client: client, token: token}
	if out == nil {
		out = map[string]any{}
	}
	out["nexusMonitor"] = true
	return out
}

// A pulse reports process liveness, never activity or message delivery; only
// for Mr Six it also is its presence (listenWhileRunning).
// Old processes cannot end a resumed session, including after a host restart.
func (a *Agents) pulse(id string, input map[string]any, now time.Time) (map[string]any, error) {
	m := a.monitors[id]
	token, _ := input["monitor_id"].(string)
	if token == "" || a.closed || (m != nil && token != m.token) {
		return map[string]any{"active": false}, nil
	}
	if m != nil {
		if err := a.checkMonitor(id, m, now); err != nil {
			return nil, err
		}
		m = a.monitors[id]
	}
	if m == nil {
		// Never infer a live conversation from the process alone. A fresh
		// event or a reconnected waiter must establish presence first.
		owner, known := a.monitorOwners[id]
		if input["resume"] != true || (known && (owner == nil || owner.token != token)) {
			return map[string]any{"active": false}, nil
		}
		// An exit can precede the first heartbeat after a long outage. Only
		// a retained owner can end the session without reattaching first.
		if input["exited"] == true {
			if owner == nil {
				return map[string]any{"active": false}, nil
			}
			return map[string]any{"active": false}, a.endSession(owner.client, id, now)
		}
		s, err := getSession(a.storage.db(), id)
		if err != nil || s == nil {
			return map[string]any{"active": false}, err
		}
		if !s.HasRuntime || s.Status == "offline" {
			if s.HasRuntime && s.StaleFrom == "" {
				return map[string]any{"active": false}, nil
			}
			return map[string]any{"active": false, "retry": true}, nil
		}
		m = owner
		if m == nil {
			m = &sessionMonitor{client: s.Client, token: token}
		}
		delete(a.monitorOwners, id)
		a.monitors[id] = m
	}
	// Losing a sibling session does not prove the surviving one is live.
	m.shared = m.shared || input["shared"] == true
	if input["exited"] == true {
		return map[string]any{"active": false}, a.endSession(m.client, id, now)
	}
	if m.reaper != nil {
		m.reaper.Stop()
		m.reaper = nil
	}
	timeout := ms(a.o.Contract.Hook.Timing.SessionExpiryMs)
	m.until = now.Add(timeout)
	if m.timer == nil {
		m.timer = a.monitorTimer(id, m, timeout)
	} else {
		m.timer.Reset(timeout)
	}
	if m.client == mrSix {
		if err := a.listenWhileRunning(id); err != nil {
			return nil, err
		}
	}
	return map[string]any{"active": true}, nil
}

// A long wait may see no other requests before the deadline.
func (a *Agents) monitorTimer(id string, m *sessionMonitor, d time.Duration) *time.Timer {
	return time.AfterFunc(d, func() {
		a.mu.Lock()
		defer a.unlockAndNotifyPeers()
		if a.monitors[id] == m && !a.closed {
			a.logErr("monitor", a.checkMonitor(id, m, a.o.Clock.Now()))
		}
	})
}

// A missed heartbeat can mean a network interruption. Preserve the previous
// state for the same recovery paths as stale sessions. Only a real event
// can restore a working turn; a reconnecting wait proves idle reachability.
func (a *Agents) checkMonitor(id string, m *sessionMonitor, now time.Time) error {
	if m.until.IsZero() || now.Before(m.until) {
		return nil
	}
	if m.timer == nil {
		a.forgetMonitor(id)
		m.reaper = nil
		a.monitorOwners[id] = m
		return nil
	}
	_, err := a.storage.db().ExecContext(bg, `UPDATE session_runtime SET
        stale_from = CASE WHEN status = 'working' THEN 'working' ELSE 'idle' END,
        status = 'offline' WHERE id = ? AND status != 'offline'`, id)
	if err != nil {
		return err
	}
	m.timer.Stop()
	m.timer = nil
	m.until = m.until.Add(ms(a.o.Contract.Hook.Timing.StaleSessionMs) - ms(a.o.Contract.Hook.Timing.SessionExpiryMs))
	if now.Before(m.until) {
		m.reaper = a.monitorTimer(id, m, m.until.Sub(now))
	} else {
		a.forgetMonitor(id)
		a.monitorOwners[id] = m
	}
	delete(a.disconnected, id)
	delete(a.approvals, id)
	for _, w := range a.backgroundWaits(id) {
		a.endWait(w, map[string]any{"timeout": true})
	}
	subscribers, err := a.storage.fireIdle(id, "offline", now)
	a.wake(subscribers...)
	return err
}

func (a *Agents) expireMonitors(now time.Time) error {
	for id, m := range a.monitors {
		if err := a.checkMonitor(id, m, now); err != nil {
			return err
		}
	}
	return nil
}
