package agents

import (
	"maps"
	"slices"
	"time"

	"nexus/host/internal/api"
)

// web is the client of the conversations on AI web sites. The Chrome extension
// sends their events and holds their background waits on one link (internal/api, link.go).
const web = "web"

// linkGrace is how long the sessions of a link that ended have to come back
// before they count as offline: the browser may only have restarted the extension.
const linkGrace = time.Minute

// late: the frame f of the session id is handled only after a SessionStart that
// came in a later frame, or after an event on a later link. Its program has
// started anew since: the frame changes nothing, and nothing is handed over in
// its answer, which nobody waits for (mu held).
func (a *Agents) late(id string, f api.Frame) bool {
	at := a.frames[id]
	return f.Link != 0 && (f.Link < at.Link || f.Link == at.Link && f.N < at.N)
}

// follows notes the frame f of an event of the session id, which is not late (mu held).
func (a *Agents) follows(id, event string, f api.Frame) {
	if f.Link == 0 {
		return
	}
	if event != "SessionStart" {
		if a.frames[id].Link == f.Link {
			return
		}
		f.N = 0
	}
	a.frames[id] = f
}

// LinkClosed: a link ended. What was handed over on it and not confirmed
// (WakeResult) counts as not delivered, and the sessions that have not moved to
// a later link are without one.
func (a *Agents) LinkClosed(link int64) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	a.receipts.leave(link)
	for id, list := range maps.Clone(a.delivery.dispatches) {
		list = slices.DeleteFunc(slices.Clone(list), func(d *dispatch) bool { return d.link != link && a.frames[id].Link != link })
		a.logErr("link closed", a.undeliver(id, list))
	}
	for id, at := range a.frames {
		if at.Link != link {
			continue
		}
		delete(a.frames, id)
		a.leaveGrace(id)
	}
}

// LeftBehind gives a device that left a call at the relay time to reconnect.
// A delayed call must never disconnect the session on its new link.
func (a *Agents) LeftBehind(id string) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	if a.frames[id].Link == 0 {
		a.leaveGrace(id)
	}
}

// leaveGrace runs with mu held.
func (a *Agents) leaveGrace(id string) {
	s, err := getSession(a.storage.db(), id)
	if err != nil {
		a.logErr("link closed", err)
		return
	}
	if s != nil && s.Status != "offline" {
		a.disconnected[id] = a.o.Clock.Now().Add(linkGrace)
	}
}
