package agents

import (
	"encoding/json"
	"slices"
	"time"

	"nexus/host/internal/api"
)

// One shared view per host, only while links are watching. Agents.mu orders
// registration, snapshots and all changes, including wakes and wait timeouts.
type peerWatches struct {
	links    map[*api.PeerWatch]bool
	previous map[string]profile
	timer    *time.Timer
}

func (p *peerWatches) stopTimer() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

func (a *Agents) watchPeers(w *api.PeerWatch) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.peers
	if p.links == nil {
		p.links = make(map[*api.PeerWatch]bool)
	}
	p.links[w] = true
	if err := a.publishPeers(w); err != nil {
		delete(p.links, w)
		return nil, err
	}
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(p.links, w)
		if len(p.links) == 0 {
			p.stopTimer()
			p.previous = nil
		}
	}, nil
}

// askedFor returns the IDs whose known profiles this watch follows: those it names, then the ones that its
// clients have or had, in the order of their IDs.
func askedFor(w *api.PeerWatch, previous, current map[string]profile) []string {
	ids := slices.Clone(w.IDs)
	if len(w.Clients) == 0 {
		return ids
	}
	var theirs []string
	for _, all := range []map[string]profile{previous, current} {
		for id, item := range all {
			if slices.Contains(w.Clients, item.Client) && !slices.Contains(ids, id) {
				theirs = append(theirs, id)
			}
		}
	}
	slices.Sort(theirs)
	return append(ids, slices.Compact(theirs)...)
}

// Publish the final state of each event, never its intermediate writes.
func (a *Agents) unlockAndNotifyPeers() {
	defer a.mu.Unlock()
	if !a.closed {
		a.logErr("work time", a.trackWork())
		a.logErr("receipts", a.tellReceipts())
	}
	if !a.closed && len(a.peers.links) > 0 {
		if err := a.publishPeers(nil); err != nil {
			a.logErr("watch peers", err)
			for w := range a.peers.links {
				w.End()
			}
		}
	}
}

// An activity timestamp alone is not a presence or profile change.
func samePeer(a, b profile) bool {
	a.LastActiveAt = b.LastActiveAt
	return a == b
}

func (a *Agents) publishPeers(joining *api.PeerWatch) error {
	p := &a.peers
	now := a.o.Clock.Now()
	where, args := a.sessionExpiry(now).Condition()
	online, err := querySessions(a.storage.db(), "SELECT "+sessionColumns+` FROM session_states
        WHERE id IN (SELECT id FROM session_runtime WHERE status != 'offline' AND NOT (`+where+`))
        ORDER BY last_active_at DESC, id`, args...)
	if err != nil {
		return err
	}

	// Monitors have their own timers. For quiet sessions and disconnected
	// links, refresh at the next expiry even if there is no incoming activity.
	var next time.Time
	schedule := func(at time.Time) {
		if at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	current := make(map[string]profile, len(online))
	peers, upsert, removed := []profile{}, []profile{}, []string{}
	for _, s := range online {
		if s.Status == "idle" || s.Status == "working" {
			last, err := time.Parse(time.RFC3339Nano, s.LastActiveAt)
			if err != nil {
				return err
			}
			// sessionExpiry uses a strict comparison at millisecond precision.
			schedule(last.Add(ms(a.o.Contract.Hook.Timing.StaleSessionMs) + time.Millisecond))
		}
		schedule(a.disconnected[s.ID])
		item := profileOf(s)
		current[s.ID] = item
		peers = append(peers, item)
		if !samePeer(item, p.previous[s.ID]) {
			upsert = append(upsert, item)
		}
	}
	for id, old := range p.previous {
		if _, ok := current[id]; !ok && old.Status != "offline" {
			removed = append(removed, id)
		}
	}

	// A retained profile can be offline without a runtime row, or past
	// its deadline before the next hook has marked it offline.
	offline, clients := []string{}, []string{}
	for w := range p.links {
		for _, id := range w.IDs {
			if _, ok := current[id]; !ok {
				offline = append(offline, id)
			}
		}
		clients = append(clients, w.Clients...)
	}
	if len(offline)+len(clients) > 0 {
		ids, _ := json.Marshal(offline)
		names, _ := json.Marshal(clients)
		list, err := querySessions(a.storage.db(), "SELECT "+sessionColumns+` FROM session_states WHERE gone = 0
			AND (id IN (SELECT value FROM json_each(?)) OR client IN (SELECT value FROM json_each(?)))`, string(ids), string(names))
		if err != nil {
			return err
		}
		for _, s := range list {
			if _, ok := current[s.ID]; ok {
				continue
			}
			s.Status = "offline"
			current[s.ID] = profileOf(s)
		}
	}

	for w := range p.links {
		known := []profile{}
		changed := false
		for _, id := range askedFor(w, p.previous, current) {
			item, ok := current[id]
			if ok {
				known = append(known, item)
			}
			if !samePeer(item, p.previous[id]) {
				changed = true
			}
		}
		if w == joining {
			w.Snapshot(map[string]any{"peers": peers, "known": known})
		} else if changed || len(upsert)+len(removed) > 0 {
			w.Delta(map[string]any{"upsert": upsert, "removed": removed, "known": known})
		}
	}
	p.previous = current
	p.stopTimer()
	if !next.IsZero() {
		p.timer = time.AfterFunc(next.Sub(now), func() {
			a.mu.Lock()
			a.unlockAndNotifyPeers()
		})
	}
	return nil
}
