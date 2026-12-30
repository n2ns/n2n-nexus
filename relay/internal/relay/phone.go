package relay

import (
	"encoding/json"
	"errors"
	"net/http"

	"nexus/link"
	"nexus/relay/internal/store"
)

// maxBody is maxBodyBytes of contract/errors.json: what the host takes from a phone
// that connects to it directly. link.MaxFrame has room for what the relay puts around it.
const maxBody = 16 << 20

// phoneEnd is a connection of a phone, and its channel to the host that was there when
// it connected. When this host comes back, the phone has to connect again.
type phoneEnd struct {
	end
	id      string // selected host, including while it is offline
	channel int64
	host    *hostEnd // nil if there was none
}

// fromPhone is what the relay looks at in a message of a phone. All others are for the host.
type fromPhone struct {
	ID    int64       `json:"id"`
	Beat  bool        `json:"beat"`
	Later *link.Later `json:"later"`
	Seen  string      `json:"seen"`
	Drop  string      `json:"drop"`
}

// toPhone is a message of the relay itself, with one of its groups.
type toPhone struct {
	Beat  bool        `json:"beat,omitempty"`
	Hosts []hostState `json:"hosts,omitzero"`

	ID     int64 `json:"id,omitempty"`
	Status int   `json:"status,omitempty"`
	Body   any   `json:"body,omitempty"`
}

func (r *Relay) servePhone(e end, id string) {
	p := &phoneEnd{end: e, id: id}
	r.mu.Lock()
	r.last++
	p.channel, p.host = r.last, r.online[id]
	r.refreshHosts()
	_ = p.conn.Send(toPhone{Hosts: r.list})
	r.phones[p.channel] = p
	if p.host != nil {
		_ = p.host.conn.Send(link.Message{Open: p.channel, Device: p.device.Name})
	}
	r.mu.Unlock()

	r.run(&p.end, func(raw []byte) error { return r.fromPhone(p, raw) }, func(after int64) (*link.Later, int64, error) {
		return r.store.NextAnswer(p.id, p.device.ID, after)
	})

	r.mu.Lock()
	delete(r.phones, p.channel)
	r.mu.Unlock()
	if p.host != nil {
		_ = p.host.conn.Send(link.Message{Close: p.channel})
	}
}

func (r *Relay) fromPhone(p *phoneEnd, raw []byte) error {
	var m fromPhone
	if json.Unmarshal(raw, &m) != nil {
		return errMessage
	}
	answer := func(status int, body any) error { return p.conn.Send(toPhone{ID: m.ID, Status: status, Body: body}) }
	switch {
	case m.Beat:
		return p.conn.Send(toPhone{Beat: true})
	case m.Later != nil:
		return r.keep(p, m.Later, answer)
	case m.Seen != "":
		if err := r.store.Confirm(p.id, p.device.ID, m.Seen); err != nil {
			return err
		}
		r.lookAt(p.id, p.device.ID)
		return nil
	case m.Drop != "":
		err := r.store.Drop(p.id, p.device.ID, m.Drop)
		switch {
		case err == nil:
			return answer(http.StatusOK, map[string]any{"ok": true})
		case errors.Is(err, store.ErrGiven):
			return answer(http.StatusConflict, problem("The computer has got this call already"))
		case errors.Is(err, store.ErrNoCall):
			return answer(http.StatusNotFound, problem("The relay does not keep this call"))
		}
		return r.failed(err, answer)
	}
	if len(raw) > maxBody {
		return answer(http.StatusRequestEntityTooLarge, problem("Too large for one message"))
	}
	if p.host == nil || p.host.conn.Send(link.Message{On: p.channel, Frame: raw}) != nil {
		return answer(http.StatusServiceUnavailable, problem("The computer is not connected to the relay"))
	}
	return nil
}

// keep stores a call before it answers 202, and lets the host have it.
func (r *Relay) keep(p *phoneEnd, call *link.Later, answer func(status int, body any) error) error {
	if call.RequestID == "" || len(call.RequestID) > longestID || call.Call == nil {
		return answer(http.StatusBadRequest, problem("Expected later with a requestId and a call"))
	}
	if len(call.Call) > maxBody {
		return answer(http.StatusRequestEntityTooLarge, problem("Too large for one message"))
	}
	err := r.store.Keep(p.id, p.device.ID, call.RequestID, call.Call)
	if errors.Is(err, store.ErrNoHost) {
		return answer(http.StatusNotFound, problem("Unknown host"))
	}
	if errors.Is(err, store.ErrNoDevice) {
		return errRevoked
	}
	if err != nil {
		return r.failed(err, answer)
	}
	r.log.Info("keeps a call", "device", p.device.ID, "bytes", len(call.Call))
	sent := answer(http.StatusAccepted, map[string]any{"ok": true})
	r.lookAtHost(p.id)
	return sent
}

func (r *Relay) failed(err error, answer func(status int, body any) error) error {
	r.log.Error("the database does not work", "error", err)
	return answer(http.StatusInternalServerError, problem("The database of the relay does not work"))
}
