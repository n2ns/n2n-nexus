package agents

import (
	"database/sql"
	"errors"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// identityRetryError: the call's instance has acted as a hooked conversation
// within the stale-session window, but this call's conversation cannot be
// resolved right now.
const identityRetryError = "The conversation session of this call cannot be resolved right now (the n2n-nexus hooks are installed for this adapter, but the session is not known yet). Retry the call; no unread cursor was moved."

// Identity resolves who a chat or meeting call acts as (api.IdentityResolver):
// the hooked conversation the caller names, else the adapter instance, and
// whether a sub-agent of that conversation makes the call. It only
// reads the session tables: no refresh, expiry or revival as for the
// direct-message tools, and an expired tool-use binding is left in place.
// Call it outside any store transaction.
func (a *Agents) Identity(c api.Call) (api.Identity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// The caller also says whether a sub-agent of the session makes the call.
	named, subagent, err := a.callerAgent(c, false)
	if err != nil {
		return api.Identity{}, err
	}
	id := c.Session
	if id == "" {
		id = named
	}
	if id != "" {
		s, err := getSession(a.storage.db(), id)
		if err != nil {
			return api.Identity{}, err
		}
		if s != nil {
			if c.InstanceID != "" {
				if _, err := a.storage.db().ExecContext(bg, `INSERT INTO hooked_instances (instance_id, last_seen_at) VALUES (?, ?)
					ON CONFLICT (instance_id) DO UPDATE SET last_seen_at = excluded.last_seen_at`,
					c.InstanceID, store.ISO(a.o.Clock.Now())); err != nil {
					return api.Identity{}, err
				}
			}
			return api.Identity{Kind: api.IdentitySession, ID: s.ID, Name: s.Name, Instance: c.Actor(),
				Subagent: subagent && named == s.ID, UserClient: a.isDirect(s.Client) && s.Client != web && !s.TasksOnly}, nil
		}
	}
	if c.InstanceID != "" {
		var one int
		since := store.ISO(a.o.Clock.Now().Add(-ms(a.o.Contract.Hook.Timing.StaleSessionMs)))
		err := a.storage.db().QueryRowContext(bg, "SELECT 1 FROM hooked_instances WHERE instance_id = ? AND last_seen_at > ?", c.InstanceID, since).Scan(&one)
		if err == nil {
			return api.Identity{}, api.Errorf("%s", identityRetryError)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return api.Identity{}, err
		}
	}
	return api.Identity{Kind: api.IdentityInstance, ID: c.Actor(), Instance: c.Actor()}, nil
}

// SessionOf is the conversation a tool caller belongs to (api.Options.SessionOf),
// "" when it cannot be identified or the lookup fails: the call is then rate
// limited per instance. Read-only, like Identity; call it outside any store
// transaction.
func (a *Agents) SessionOf(c *api.Caller) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	id, err := a.callerSession(api.Call{Caller: c}, false)
	if err != nil {
		return ""
	}
	return id
}

// callerSession is the session key the caller names: a Claude toolUseId bound
// within the binding TTL, the session id of a Codex or Antigravity conversation or of a direct client, or a pi process; "" when there is none. With
// prune, expired tool-use bindings are removed first.
func (a *Agents) callerSession(c api.Call, prune bool) (string, error) {
	id, _, err := a.callerAgent(c, prune)
	return id, err
}

// callerAgent is callerSession and whether the call comes from a sub-agent of
// that session rather than the conversation itself: Claude Code names it in the
// PreToolUse hook that bound the toolUseId, Codex in the call (a thread that is
// not the session's own), Antigravity too (a sub-conversation naming another
// conversation as its root). pi does not say; false for it.
func (a *Agents) callerAgent(c api.Call, prune bool) (id string, subagent bool, err error) {
	if c.Caller == nil {
		return "", false, nil
	}
	if c.Caller.Client == "claude" {
		if c.Caller.ToolUseID == "" {
			return "", false, nil
		}
		cutoff := store.ISO(a.o.Clock.Now().Add(-ms(a.o.Contract.Hook.Timing.ToolUseBindingTtlMs)))
		if prune {
			if _, err := a.storage.db().ExecContext(bg, "DELETE FROM tool_use_bindings WHERE created_at <= ?", cutoff); err != nil {
				return "", false, err
			}
		}
		var agentID string
		err := a.storage.db().QueryRowContext(bg, "SELECT session_id, agent_id FROM tool_use_bindings WHERE tool_use_id = ? AND created_at > ?",
			c.Caller.ToolUseID, cutoff).Scan(&id, &agentID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return id, agentID != "", err
	}
	id, err = a.otherCallerSession(c)
	subagent = c.Caller.Client == "codex" && c.Caller.ThreadID != "" && c.Caller.ThreadID != c.Caller.SessionID ||
		c.Caller.Client == "antigravity" && antigravitySubConversation(c.Caller)
	return id, id != "" && subagent, err
}

// antigravitySubConversation: the call comes from an Antigravity sub-agent, a
// conversation of its own that names another conversation as its root.
func antigravitySubConversation(c *api.Caller) bool {
	return c.RootSessionID != "" && c.RootSessionID != c.SessionID
}

// otherCallerSession is callerSession for the clients whose call names the session itself.
func (a *Agents) otherCallerSession(c api.Call) (string, error) {
	switch c.Caller.Client {
	case "codex":
		if c.Caller.SessionID == "" {
			return "", nil
		}
		return sessionKey("codex", c.Caller.SessionID), nil
	case "antigravity":
		if c.Caller.SessionID == "" {
			return "", nil
		}
		if antigravitySubConversation(c.Caller) {
			return sessionKey("antigravity", c.Caller.RootSessionID), nil
		}
		return sessionKey("antigravity", c.Caller.SessionID), nil
	case "pi":
		// The session the nearest of the adapter's ancestors that is a pi process on this
		// machine last reported in a hook event; no expiry, as the process reports on every
		// prompt and every tool result it runs.
		if c.Caller.Machine == nil {
			return "", nil
		}
		m := c.Caller.Machine
		key := a.piMachineKey(m.Hostname, m.Platform, m.Environment)
		for _, pid := range c.Caller.ClientPIDs {
			var id string
			err := a.storage.db().QueryRowContext(bg, "SELECT session_id FROM pi_client_pids WHERE machine = ? AND client_pid = ?", key, pid).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return id, err
		}
		return "", nil
	}
	// A direct client names its session (api.parseCaller lets no other name through).
	return sessionKey(c.Caller.Client, c.Caller.SessionID), nil
}
