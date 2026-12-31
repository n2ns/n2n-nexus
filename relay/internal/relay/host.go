package relay

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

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
	link.Host
	Online bool `json:"online"`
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
		if m.Host != nil {
			first := h.id == ""
			if err := r.identify(h, *m.Host); err != nil {
				return err
			}
			if first {
				close(ready)
				h.look()
				r.tellPhones()
			}
			return nil
		}
		if h.id == "" {
			return errMessage
		}
		return r.fromHost(h, m)
	}, func(after int64) (*link.Later, int64, error) {
		select {
		case <-ready:
			return r.store.Give(h.id, after)
		default:
			return nil, 0, nil
		}
	})
	r.hostIsGone(h)
}

// identify registers a computer or changes its display name. A reconnect
// invalidates only the phone sessions that were using that computer.
func (r *Relay) identify(h *hostEnd, info link.Host) error {
	if strings.TrimSpace(info.ID) == "" || len(info.ID) > longestID || strings.TrimSpace(info.Name) == "" {
		return errMessage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if h.id != "" && (h.id != info.ID || r.online[h.id] != h) {
		return errMessage
	}
	if err := r.store.RememberHost(h.device.ID, info); err != nil {
		return err
	}
	if h.id == "" {
		h.id = info.ID
		if previous := r.online[h.id]; previous != nil {
			previous.conn.End(errReplaced)
		}
		r.online[h.id] = h
		for _, p := range r.phones {
			if p.id == h.id {
				p.conn.End(errBack)
			}
		}
	}
	r.refreshHosts()
	return nil
}

func (r *Relay) hostIsGone(h *hostEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.hosts, h)
	for id := range r.queries {
		r.pairAnswer(h, id, "")
	}
	if r.online[h.id] == h {
		delete(r.online, h.id)
		r.refreshHosts()
	}
}

// refreshHosts runs with mu held, keeping the first list and later updates in order.
func (r *Relay) refreshHosts() {
	hosts, err := r.store.Hosts()
	if err != nil {
		r.log.Error("cannot read registered hosts")
		return
	}
	list := make([]hostState, len(hosts))
	for i, h := range hosts {
		list[i] = hostState{Host: h, Online: r.online[h.ID] != nil}
	}
	if r.list != nil && slices.Equal(list, r.list) {
		return
	}
	r.list = list
	for _, p := range r.phones {
		_ = p.conn.Send(toPhone{Hosts: list})
	}
}

func (r *Relay) fromHost(h *hostEnd, m link.Message) error {
	switch {
	case m.Beat:
		return h.conn.Send(link.Message{Beat: true})
	case m.On != 0 && m.Frame != nil:
		if p := r.channel(h, m.On); p != nil {
			_ = p.conn.SendEncoded(m.Frame) // the phone may be gone
		}
	case m.Close != 0:
		if p := r.channel(h, m.Close); p != nil {
			p.conn.End(errClosed)
		}
	case m.Later != nil:
		return r.answered(h.id, m.Later)
	case m.Pair != nil && m.Pair.Link != nil:
		r.mu.Lock()
		r.pairAnswer(h, m.Pair.ID, *m.Pair.Link)
		r.mu.Unlock()
	case m.Devices != nil:
		if err := r.store.TakePhones(m.Devices); err != nil {
			return err
		}
		r.log.Info("got phones of another relay", "count", len(m.Devices))
		r.EndRevoked()
		r.tellPhones()
	}
	return nil
}

// tellPhones sends the phones to the host if they are not what it got last. The host
// brings them to the other relays of the user.
func (r *Relay) tellPhones() {
	r.telling.Lock()
	defer r.telling.Unlock()
	r.mu.Lock()
	hosts := make([]*hostEnd, 0, len(r.online))
	for _, h := range r.online {
		hosts = append(hosts, h)
	}
	r.mu.Unlock()
	if len(hosts) == 0 {
		return
	}
	phones, err := r.store.Phones()
	if err != nil {
		r.log.Error("cannot read the phones", "error", err)
		return
	}
	raw, err := link.Encode(phones)
	if err != nil {
		return
	}
	list := string(raw)
	for _, h := range hosts {
		if list != h.told && h.conn.Send(link.Message{Devices: phones}) == nil {
			h.told = list
		}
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
func (r *Relay) answered(id string, answer *link.Later) error {
	if answer.Status == 0 {
		return errMessage
	}
	device, err := r.store.Answer(id, answer)
	if errors.Is(err, store.ErrNoCall) {
		return nil
	}
	if err != nil {
		return err
	}
	r.log.Info("the host has answered a kept call", "device", device, "bytes", len(answer.Body))
	r.lookAtHost(id)
	r.lookAt(id, device)
	return nil
}

// lookAtHost wakes the connection of the host, if there is one.
func (r *Relay) lookAtHost(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h := r.online[id]; h != nil {
		h.look()
	}
}

// lookAt wakes the connections of a phone.
func (r *Relay) lookAt(id string, device int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.phones {
		if p.id == id && p.device.ID == device {
			p.look()
		}
	}
}
