package relay

import (
	"maps"
	"sync"

	"nexus/link"
)

// devices brings the registrations of the devices from each relay to the others: the
// user adds or revokes a phone on one of them and it holds on all. A revoked phone
// never comes back. Only the relays store them; here they last as long as the host runs.
type devices struct {
	mu  sync.Mutex
	all map[string]link.Device // by the digest of the token
	// known is what each connected relay has said it knows.
	known map[*link.Conn]map[string]link.Device
}

func newDevices() devices {
	return devices{all: map[string]link.Device{}, known: map[*link.Conn]map[string]link.Device{}}
}

// heard takes the devices that a relay knows and tells every relay what it lacks.
func (p *devices) heard(from *link.Conn, list []link.Device) {
	p.mu.Lock()
	defer p.mu.Unlock()
	known := map[string]link.Device{}
	for _, phone := range list {
		known[phone.Token] = phone
		if old, found := p.all[phone.Token]; !found || old.RevokedAt == nil {
			p.all[phone.Token] = phone
		}
	}
	p.known[from] = known
	for conn, known := range p.known {
		var lacks []link.Device
		for token, phone := range p.all {
			if old, found := known[token]; !found || old.RevokedAt == nil && phone.RevokedAt != nil {
				lacks = append(lacks, phone)
			}
		}
		// A list that is too long ends the connection. At a few hundred bytes each that takes tens of thousands.
		if lacks != nil && conn.Send(link.Message{Devices: lacks}) == nil {
			// Told once is enough: what the relay does not take, it would not take the next time.
			p.known[conn] = maps.Clone(p.all)
		}
	}
}

func (p *devices) leave(conn *link.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.known, conn)
}
