package agents

import "time"

// web is the client of the conversations on AI web sites. The Chrome extension
// sends their events and holds their background waits on one link (internal/api, link.go).
const web = "web"

// linkGrace is how long the sessions of a link that ended have to come back
// before they count as offline: the browser may only have restarted the extension.
const linkGrace = time.Minute

// LinkClosed: the link of these sessions ended. A wake whose receipt was not
// confirmed (WakeResult) counts as not delivered.
func (a *Agents) LinkClosed(ids []string) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	for _, id := range ids {
		s, err := getSession(a.storage.db(), id)
		if err != nil {
			a.logErr("link closed", err)
		}
		if s == nil || s.Status == "offline" {
			continue
		}
		if d := a.dispatches[id]; d != nil {
			a.logErr("link closed", a.wakeResult(id, d.id, false))
		}
		a.disconnected[id] = a.o.Clock.Now().Add(linkGrace)
	}
}
