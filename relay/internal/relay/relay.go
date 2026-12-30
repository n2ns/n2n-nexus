// Package relay connects phones with their hosts (Sixer's docs/design.md, section 10). It
// passes on what they send without looking at it, and keeps the calls that a phone
// asks it to keep until the host has answered them.
package relay

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"nexus/link"
	"nexus/relay/internal/failures"
	"nexus/relay/internal/store"
)

// lookEvery is how often the relay looks for devices that a command has added or revoked.
const lookEvery = time.Second

var (
	errRevoked  = errors.New("the device is revoked")
	errReplaced = errors.New("the host has connected again")
	errBack     = errors.New("the host is back, so the phone has to register its sessions again")
	errStopped  = errors.New("the relay stops")
	errClosed   = errors.New("the host has closed the channel")
	errMessage  = errors.New("not a message of the protocol")
)

// Relay holds the connections. Close ends them.
type Relay struct {
	store      *store.Store
	log        *slog.Logger
	failures   failures.Failures
	wrongCodes failures.Failures
	ctx        context.Context
	stop       context.CancelCauseFunc
	running    sync.WaitGroup
	telling    sync.Mutex // one tellPhones at a time

	mu        sync.Mutex
	closed    bool
	last      int64             // the last number of a channel
	hosts     map[*hostEnd]bool // includes connections before identification and during replacement
	online    map[string]*hostEnd
	list      []hostState
	queries   map[string]*query
	lastQuery uint64
	phones    map[int64]*phoneEnd
}

// end is one connection of a device.
type end struct {
	device store.Device
	conn   *link.Conn
	// wake says that there may be something kept to send.
	wake chan struct{}

	messages, bytes int
}

func (e *end) look() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// New makes a relay that keeps what it has to keep in s.
func New(s *store.Store, log *slog.Logger) *Relay {
	ctx, stop := context.WithCancelCause(context.Background())
	r := &Relay{store: s, log: log, ctx: ctx, stop: stop,
		hosts: map[*hostEnd]bool{}, online: map[string]*hostEnd{},
		queries: map[string]*query{}, phones: map[int64]*phoneEnd{},
	}
	r.running.Go(func() {
		tick := time.NewTicker(lookEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				r.EndRevoked()
				r.tellPhones()
			}
		}
	})
	return r
}

// Register adds the addresses for the devices to mux.
func (r *Relay) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/pair", r.pair)
	mux.HandleFunc("GET /api/link", func(w http.ResponseWriter, req *http.Request) {
		id := req.URL.Query().Get("host")
		if strings.TrimSpace(id) == "" || len(id) > longestID {
			refuse(w, http.StatusBadRequest, "Expected a host ID")
			return
		}
		r.accept(w, req, store.Phone, func(e end) { r.servePhone(e, id) })
	})
	mux.HandleFunc("GET /api/host", func(w http.ResponseWriter, req *http.Request) { r.accept(w, req, store.Host, r.serveHost) })
}

// Close ends all connections and waits until nothing uses the store any more.
func (r *Relay) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.stop(errStopped)
	r.running.Wait()
}

// Online are the devices with a connection.
func (r *Relay) Online() map[int64]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	online := map[int64]bool{}
	for _, h := range r.online {
		online[h.device.ID] = true
	}
	for _, p := range r.phones {
		online[p.device.ID] = true
	}
	return online
}

// EndRevoked ends the connections of the devices that are revoked.
func (r *Relay) EndRevoked() {
	var ends []*end
	r.mu.Lock()
	if len(r.phones) > 0 {
		// A command can revoke an offline computer, too.
		r.refreshHosts()
	}
	for h := range r.hosts {
		ends = append(ends, &h.end)
	}
	for _, p := range r.phones {
		ends = append(ends, &p.end)
	}
	r.mu.Unlock()
	if len(ends) == 0 {
		return
	}
	active, err := r.store.Active()
	if err != nil {
		r.log.Error("cannot look for revoked devices", "error", err)
		return
	}
	for _, e := range ends {
		if !active[e.device.ID] {
			e.conn.End(errRevoked)
		}
	}
}

func refuse(w http.ResponseWriter, status int, why string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem(why))
}

func problem(why string) map[string]any { return map[string]any{"ok": false, "error": why} }

// accept lets a device of this kind in.
func (r *Relay) accept(w http.ResponseWriter, req *http.Request, kind string, serve func(end)) {
	source, known := failures.Source(req)
	if known && r.failures.Blocks(source, time.Now()) {
		r.log.Warn("refused a connection after too many wrong tokens from its address")
		refuse(w, http.StatusTooManyRequests, "Too many wrong tokens; try again in two minutes")
		return
	}
	device, ok := r.device(w, req, source, known)
	if !ok {
		return
	}
	if device.Kind != kind {
		r.log.Warn("refused a device at the address of the other kind", "device", device.ID)
		refuse(w, http.StatusForbidden, "This device is registered as a "+device.Kind)
		return
	}
	ws, err := websocket.Accept(w, req, nil)
	if err != nil {
		return // Accept has answered
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		ws.CloseNow()
		return
	}
	r.running.Add(1)
	r.mu.Unlock()
	defer r.running.Done()
	r.seen(device.ID)
	serve(end{device: device, conn: link.New(r.ctx, ws), wake: make(chan struct{}, 1)})
	r.seen(device.ID)
}

// device is the one with the token of the request. It answers the request if there is none.
func (r *Relay) device(w http.ResponseWriter, req *http.Request, source netip.Addr, known bool) (store.Device, bool) {
	scheme, token, _ := strings.Cut(req.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		token = ""
	}
	device, err := r.store.DeviceOf(token)
	switch {
	case errors.Is(err, store.ErrNoDevice):
		r.log.Warn("refused a wrong token")
		if known {
			r.failures.Add(source, time.Now())
		}
		refuse(w, http.StatusUnauthorized, "Wrong token")
	case err != nil:
		r.log.Error("cannot look up a token", "error", err)
		refuse(w, http.StatusServiceUnavailable, "The database of the relay does not work")
	case device.RevokedAt != nil:
		r.log.Warn("refused a revoked device", "device", device.ID)
		refuse(w, http.StatusUnauthorized, "This device is revoked")
	default:
		if known {
			r.failures.Forget(source)
		}
		return device, true
	}
	return device, false
}

func (r *Relay) seen(device int64) {
	if err := r.store.Seen(device); err != nil {
		r.log.Error("cannot note that a device is there", "device", device, "error", err)
	}
}

// run serves the connection of e until it ends: receive gets what comes, and what next
// finds in the store after a number goes out, until it finds nothing and e is woken.
func (r *Relay) run(e *end, receive func(raw []byte) error, next func(after int64) (*link.Later, int64, error)) {
	ctx, stop := context.WithCancel(r.ctx)
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		after := int64(0)
		for {
			later, seq, err := next(after)
			if err == nil && later != nil {
				after = seq
				err = e.conn.Send(link.Message{Later: later})
			}
			if err != nil {
				e.conn.End(err)
				return
			}
			if later != nil {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-e.wake:
			}
		}
	}()
	r.log.Info("connected", "device", e.device.ID, "kind", e.device.Kind)
	why := e.conn.Run(false, func(raw []byte) error {
		e.messages++
		e.bytes += len(raw)
		return receive(raw)
	})
	stop()
	<-sent
	r.log.Info("disconnected", "device", e.device.ID, "messages", e.messages, "bytes", e.bytes, "why", why)
}
