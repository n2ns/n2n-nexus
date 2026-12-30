package relay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"maps"
	"sync"
	"time"

	"nexus/link"
)

// devices brings the registrations of the devices from each relay to the others: the
// user adds or revokes a phone on one of them and it holds on all. A revoked phone
// never comes back. Only the relays store them; here they last as long as the host runs.
type devices struct {
	mu  sync.Mutex
	all map[string]link.Device // by the digest of the token
	// known is what each connected relay has said it knows, or was told.
	known map[*link.Conn]map[string]link.Device
	// ready are the relays that have said it, by their addresses, with their last list.
	ready map[string]listed
	// heardOf is closed when a relay says what it knows.
	heardOf chan struct{}
	// token is for the next phone, until one says that it has stored it.
	token string
}

type listed struct {
	conn    *link.Conn
	devices map[string]link.Device
}

func newDevices() devices {
	return devices{all: map[string]link.Device{}, known: map[*link.Conn]map[string]link.Device{}, ready: map[string]listed{}, heardOf: make(chan struct{})}
}

// heard takes the devices that the relay at address knows and tells every relay what it lacks.
func (p *devices) heard(address string, from *link.Conn, list []link.Device) {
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
	p.ready[address] = listed{from, known}
	close(p.heardOf)
	p.heardOf = make(chan struct{})
	p.tell()
}

// tell runs with mu held.
func (p *devices) tell() {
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
	maps.DeleteFunc(p.ready, func(_ string, it listed) bool { return it.conn == conn })
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// register makes the next phone known to the first of these relays that is connected, and waits
// until that one has it. Both answers are empty when none has within registerTime.
func (p *devices) register(ctx context.Context, addresses []string, now time.Time) (address, token string) {
	ctx, cancel := context.WithTimeout(ctx, registerTime)
	defer cancel()
	for {
		p.mu.Lock()
		if p.token == "" || p.all[digest(p.token)].RevokedAt != nil {
			secret := make([]byte, 32)
			_, _ = rand.Read(secret) // never fails
			p.token = base64.RawURLEncoding.EncodeToString(secret)
		}
		token, id := p.token, digest(p.token)
		if _, found := p.all[id]; !found {
			p.all[id] = link.Device{Token: id, Name: "phone", CreatedAt: now.Unix()}
			p.tell()
		}
		for _, address := range addresses {
			relay, connected := p.ready[address]
			if !connected {
				continue
			}
			if phone, has := relay.devices[id]; has && phone.RevokedAt == nil {
				p.mu.Unlock()
				return address, token
			}
			break
		}
		heard := p.heardOf
		p.mu.Unlock()
		select {
		case <-heard:
		case <-ctx.Done():
			return "", ""
		}
	}
}

// paired says whether this was the token for the next phone, which then gets another one.
func (p *devices) paired(tokenHash string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token == "" || digest(p.token) != tokenHash {
		return false
	}
	p.token = ""
	return true
}
