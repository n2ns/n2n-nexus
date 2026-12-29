package relay

import (
	"maps"
	"sync"

	"nexus/link"
)

// phones brings the registrations of the phones from each relay to the others: the
// user adds or revokes a phone on one of them and it holds on all. A revoked phone
// never comes back. Only the relays store them; here they last as long as the host runs.
type phones struct {
	mu  sync.Mutex
	all map[string]link.Phone // by the digest of the token
	// known is what each connected relay has said it knows.
	known map[*link.Conn]map[string]link.Phone
}

func newPhones() phones {
	return phones{all: map[string]link.Phone{}, known: map[*link.Conn]map[string]link.Phone{}}
}

// heard takes the phones that a relay knows and tells every relay what it lacks.
func (p *phones) heard(from *link.Conn, list []link.Phone) {
	p.mu.Lock()
	defer p.mu.Unlock()
	known := map[string]link.Phone{}
	for _, phone := range list {
		known[phone.Token] = phone
		if old, found := p.all[phone.Token]; !found || old.RevokedAt == nil {
			p.all[phone.Token] = phone
		}
	}
	p.known[from] = known
	for conn, known := range p.known {
		var lacks []link.Phone
		for token, phone := range p.all {
			if old, found := known[token]; !found || old.RevokedAt == nil && phone.RevokedAt != nil {
				lacks = append(lacks, phone)
			}
		}
		// A list that is too long ends the connection. At a few hundred bytes each that takes tens of thousands.
		if lacks != nil && conn.Send(link.Message{Phones: lacks}) == nil {
			// Told once is enough: what the relay does not take, it would not take the next time.
			p.known[conn] = maps.Clone(p.all)
		}
	}
}

func (p *phones) leave(conn *link.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.known, conn)
}
