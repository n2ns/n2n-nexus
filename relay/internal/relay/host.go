package relay

import (
	"encoding/json"
	"errors"

	"nexus/link"
	"nexus/relay/internal/store"
)

// longestID limits the hostId and the requestId. Both are UUIDs or the like.
const longestID = 200

// hostEnd is a connection of the host. It carries one channel for each phone.
type hostEnd struct {
	end
	id string // the hostId, once it has said it
	// told are the phones as the host last got them (tellPhones alone uses it).
	told string
}

type hostState struct {
	Online bool   `json:"online"`
	ID     string `json:"id,omitempty"`
}

// serveHost takes the connection of a host. It counts from its first message on.
func (r *Relay) serveHost(e end) {
	h := &hostEnd{end: e}
	r.mu.Lock()
	r.hosts[h] = true
	r.mu.Unlock()
	ready := make(chan struct{})
	r.run(&h.end, func(raw []byte) error {
		var m link.Message
		if json.Unmarshal(raw, &m) != nil {
			return errMessage
		}
		if h.id == "" {
			if m.Host == nil || m.Host.ID == "" || len(m.Host.ID) > longestID {
				return errMessage
			}
			h.id = m.Host.ID
			r.hostIsHere(h)
			close(ready)
			h.look()
			r.tellPhones()
			return nil
		}
		return r.fromHost(h, m)
	}, func(after int64) (*link.Later, int64, error) {
		select {
		case <-ready:
			return r.store.Give(after)
		default:
			return nil, 0, nil
		}
	})
	r.hostIsGone(h)
}

// hostIsHere makes h the host. The phones connect again, as after a restart of the host.
func (r *Relay) hostIsHere(h *hostEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.host != nil {
		r.host.conn.End(errReplaced)
	}
	r.host, r.hostID = h, h.id
	for _, p := range r.phones {
		p.conn.End(errBack)
	}
}

func (r *Relay) hostIsGone(h *hostEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.hosts, h)
	if r.host != h {
		return
	}
	r.host = nil
	for _, p := range r.phones {
		_ = p.conn.Send(toPhone{Host: &hostState{ID: r.hostID}})
	}
}

func (r *Relay) fromHost(h *hostEnd, m link.Message) error {
	switch {
	case m.Beat:
		return h.conn.Send(link.Message{Beat: true})
	case m.On != 0 && m.Frame != nil:
		if p := r.channel(h, m.On); p != nil {
			_ = p.conn.Send(m.Frame) // the phone may be gone
		}
	case m.Close != 0:
		if p := r.channel(h, m.Close); p != nil {
			p.conn.End(errClosed)
		}
	case m.Later != nil:
		return r.answered(m.Later)
	case m.Devices != nil:
		if err := r.store.TakePhones(m.Devices); err != nil {
			return err
		}
		r.log.Info("got phones of another relay", "count", len(m.Devices))
		r.EndRevoked()
	}
	return nil
}

// tellPhones sends the phones to the host if they are not what it got last. The host
// brings them to the other relays of the user.
func (r *Relay) tellPhones() {
	r.telling.Lock()
	defer r.telling.Unlock()
	r.mu.Lock()
	h := r.host
	r.mu.Unlock()
	if h == nil {
		return
	}
	phones, err := r.store.Phones()
	if err != nil {
		r.log.Error("cannot read the phones", "error", err)
		return
	}
	raw, err := link.Encode(phones)
	if err != nil || string(raw) == h.told {
		return
	}
	if h.conn.Send(link.Message{Devices: phones}) == nil {
		h.told = string(raw)
	}
}

func (r *Relay) channel(h *hostEnd, number int64) *phoneEnd {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.phones[number]; p != nil && p.host == h {
		return p
	}
	return nil
}

// answered keeps the answer of the host for the phone.
func (r *Relay) answered(answer *link.Later) error {
	if answer.Status == 0 {
		return errMessage
	}
	device, err := r.store.Answer(answer)
	if errors.Is(err, store.ErrNoCall) {
		return nil
	}
	if err != nil {
		return err
	}
	r.log.Info("the host has answered a kept call", "device", device, "bytes", len(answer.Body))
	r.lookAtHost()
	r.lookAt(device)
	return nil
}

// lookAtHost wakes the connection of the host, if there is one.
func (r *Relay) lookAtHost() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.host != nil {
		r.host.look()
	}
}

// lookAt wakes the connections of a phone.
func (r *Relay) lookAt(device int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.phones {
		if p.device.ID == device {
			p.look()
		}
	}
}
