package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"nexus/host/internal/api"
	"nexus/link"
)

// Connection states (State.State).
const (
	Connected = "connected"
	// Rejected: the relay does not accept the token.
	Rejected = "rejected"
	// Disconnected: the relay cannot be reached or the connection was lost.
	Disconnected = "disconnected"
)

// timing: how often the file with the pairings is looked at, the first and the longest
// time before the next try, that time after the relay refused the host, and how
// long a connection lasts before the tries begin anew.
var timing = struct{ look, retry, maxRetry, refused, settled time.Duration }{
	time.Second, time.Second, time.Minute, 5 * time.Minute, time.Minute,
}

const dialTime = 15 * time.Second

// errRefused: the relay answered, and asking again soon does not help.
var errRefused = errors.New("refused")

// Options configure the relay connections.
type Options struct {
	DataDir string
	// HostID tells the paired devices which host this is.
	HostID string
	Name   string
	Addr   *net.TCPAddr
	Server *api.Server
	Logger *log.Logger
}

// relays keeps the host connected to all relays it is paired with.
type relays struct {
	// redeem exchanges a short code for the link of the pairing.
	redeem  func(code string) (int, any)
	o       Options
	mu      sync.Mutex
	states  map[string]State // by the address of the relay
	devices devices
}

// client keeps the connection to one relay.
type client struct {
	*relays
	p    Pairing
	last State
}

// New binds the relay operations before the HTTP server is built.
// Start supplies the actual listener address after the port is assigned.
func New(o Options, opts *api.Options) *relays {
	r := &relays{o: o, states: map[string]State{}, devices: newDevices()}
	lan, clk := opts.LAN, opts.Clock
	var codes shortCodes
	opts.Pairing = func(ctx context.Context) (int, any) {
		p := DevicePairing{OK: true, ID: r.o.HostID, Name: r.o.Name, Addresses: []string{}}
		if addr := r.o.Addr; !lan {
			p.Problem = LANDisabled
		} else if addr.IP.IsUnspecified() {
			p.Addresses = LANAddresses(addr.Port)
		} else {
			p.Addresses = []string{addr.String()}
		}
		if lan && len(p.Addresses) == 0 {
			p.Problem = NoLANAddress
		}
		if relays := Addresses(r.o.DataDir); len(relays) > 0 {
			p.Problem = ""
			if p.URL, p.Token = r.devices.register(ctx, relays, clk.Now()); p.URL == "" {
				p.Problem = NoRelay
			}
		}
		if p.Code() == "" {
			return http.StatusOK, p
		}
		if err := codes.issue(&p, clk.Now()); err != nil {
			return http.StatusInternalServerError, map[string]any{"ok": false, "error": "Cannot generate a short code"}
		}
		return http.StatusOK, p
	}
	opts.Redeem = func(code string) (int, any) { return codes.redeem(code, clk.Now()) }
	r.redeem = opts.Redeem
	opts.Paired = func(tokenHash string) {
		if r.devices.paired(tokenHash) {
			codes.drop() // it leads to the same token
		}
	}
	opts.Relays = func() []string { return Addresses(r.o.DataDir) }
	return r
}

// Start follows the pairing file until stop is called, which waits until
// nothing of a device runs any more.
func (r *relays) Start(server *api.Server, addr *net.TCPAddr) (stop func()) {
	r.o.Server, r.o.Addr = server, addr
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	if err := forgetStates(r.o.DataDir); err != nil {
		r.o.Logger.Printf("relay: %v", err)
	}
	go func() {
		defer close(done)
		r.follow(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// follow connects with the present pairings and ends the connection of one that
// changes or goes. Pairings that cannot be read count as gone.
func (r *relays) follow(ctx context.Context) {
	stops := map[Pairing]func(){}
	defer func() {
		for _, stop := range stops {
			stop()
		}
	}()
	tick := time.NewTicker(timing.look)
	defer tick.Stop()
	unusable := ""
	for {
		present, err := Load(r.o.DataDir)
		if err == nil {
			unusable = ""
		} else if unusable != err.Error() {
			unusable = err.Error()
			r.o.Logger.Printf("relay: the pairings cannot be used: %s", unusable)
		}
		for p, stop := range stops {
			if !slices.Contains(present, p) {
				stop()
				delete(stops, p)
				r.o.Logger.Printf("relay %s: the pairing was changed or removed, disconnected", p.URL)
				r.write(p.URL, nil)
			}
		}
		for _, p := range present {
			if stops[p] == nil {
				stops[p] = r.start(ctx, p)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *relays) start(ctx context.Context, p Pairing) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&client{relays: r, p: p}).keep(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// write notes the state of a relay, nil for none, for `relay status`.
func (r *relays) write(address string, s *State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s == nil {
		delete(r.states, address)
	} else {
		r.states[address] = *s
	}
	err := error(nil)
	if len(r.states) == 0 {
		err = forgetStates(r.o.DataDir)
	} else {
		err = writePrivate(filepath.Join(r.o.DataDir, stateFile), r.states)
	}
	if err != nil {
		r.o.Logger.Printf("relay: %v", err)
	}
}

// keep connects again whenever the connection ends.
func (c *client) keep(ctx context.Context) {
	retry := timing.retry
	for {
		began := time.Now()
		err := c.serve(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := timing.refused
		if !errors.Is(err, errRefused) {
			if time.Since(began) >= timing.settled {
				retry = timing.retry
			}
			wait = retry
			retry = min(2*retry, timing.maxRetry)
			c.report(Disconnected, err.Error())
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
}

// report logs a change of the state and writes it down for `relay status`.
func (c *client) report(state, detail string) {
	if c.last.State == state && c.last.Detail == detail {
		return
	}
	c.last = State{State: state, Detail: detail, Since: time.Now().Format(time.RFC3339), Pairing: c.p.At}
	if detail == "" {
		c.o.Logger.Printf("relay %s: %s", c.p.URL, state)
	} else {
		c.o.Logger.Printf("relay %s: %s: %s", c.p.URL, state, detail)
	}
	c.write(c.p.URL, &c.last)
}

// A redirect could lead the token to an address that is not wss. A connection is not used again after a
// refusal: it would stay with the old server when the name of the relay leads to another one.
var dialer = &http.Client{
	Transport:     freshConnections(),
	Timeout:       dialTime,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func freshConnections() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true
	return transport
}

// serve is one connection, from the first message to its end.
func (c *client) serve(ctx context.Context) error {
	address, err := c.p.hostURL()
	if err != nil {
		return err
	}
	ws, res, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPClient: dialer, HTTPHeader: http.Header{"Authorization": {"Bearer " + c.p.Token}}})
	if ctx.Err() != nil {
		if err == nil {
			ws.CloseNow()
		}
		return ctx.Err()
	}
	if err != nil {
		if res != nil {
			switch res.StatusCode {
			case http.StatusUnauthorized, http.StatusForbidden:
				c.report(Rejected, fmt.Sprintf("the relay does not accept this computer's token (HTTP %d); pair again with a new pairing code", res.StatusCode))
				return errRefused
			case http.StatusTooManyRequests:
				c.report(Disconnected, "the relay asks to wait after too many failed tries (HTTP 429)")
				return errRefused
			}
		}
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	conn := link.New(ctx, ws)
	_ = conn.Send(link.Message{Host: &link.Host{ID: c.o.HostID, Name: c.o.Name}})
	c.report(Connected, "")
	s := &session{client: c, ctx: ctx, conn: conn, channels: map[int64]*api.Link{}}
	err = conn.Run(true, s.receive)
	cancel()
	c.devices.leave(conn)
	s.endAll()
	return err
}

// session is what one connection carries: a link for each device that is
// connected to the relay, and the calls that devices left there.
type session struct {
	*client
	ctx  context.Context
	conn *link.Conn
	// running: the channels and the calls that have not ended.
	running sync.WaitGroup
	mu      sync.Mutex
	// channels are the open ones by their number.
	channels map[int64]*api.Link
	// before is closed when the last call that was left has been answered (receive alone uses it).
	before chan struct{}
}

func (s *session) receive(raw []byte) error {
	var m link.Message
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	switch {
	case m.Open != 0:
		s.take(m.Open)
		s.open(m.Open, m.Device)
	case m.On != 0:
		s.mu.Lock()
		channel := s.channels[m.On]
		s.mu.Unlock()
		// Frames can still arrive after this side ended the channel.
		if channel != nil && channel.Receive(m.Frame) != nil {
			channel.End()
		}
	case m.Close != 0:
		s.take(m.Close)
	case m.Later != nil:
		s.later(*m.Later)
	case m.Devices != nil:
		s.devices.heard(s.p.URL, s.conn, m.Devices)
	case m.Pair != nil:
		// A short code that a phone gave to the relay.
		found := ""
		if _, answer := s.redeem(m.Pair.Code); answer != nil {
			if it, ok := answer.(map[string]string); ok {
				found = it["link"]
			}
		}
		return s.conn.Send(link.Message{Pair: &link.Pair{ID: m.Pair.ID, Link: &found}})
	}
	return nil
}

func (s *session) open(number int64, device string) {
	channel := s.o.Server.OpenLink(address(device), func(_ context.Context, frame any) error {
		raw, err := link.Encode(frame)
		if err != nil {
			return err
		}
		return s.send(link.Message{On: number, Frame: raw})
	})
	s.mu.Lock()
	s.channels[number] = channel
	s.mu.Unlock()
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		<-channel.Done()
		s.mu.Lock()
		mine := s.channels[number] == channel
		if mine {
			delete(s.channels, number)
		}
		s.mu.Unlock()
		if mine { // the host ended it
			_ = s.conn.Send(link.Message{Close: number})
		}
		channel.Close()
	}()
	channel.Greet("")
}

// take ends a channel that the relay closed, if it is still open.
func (s *session) take(number int64) {
	s.mu.Lock()
	channel := s.channels[number]
	delete(s.channels, number)
	s.mu.Unlock()
	if channel != nil {
		channel.End()
	}
}

func (s *session) endAll() {
	s.mu.Lock()
	for _, channel := range s.channels {
		channel.End()
	}
	s.mu.Unlock()
	s.running.Wait()
}

// later runs the calls that were left one after the other, in the order in
// which the relay hands them over, and beside everything else.
func (s *session) later(l link.Later) {
	before, done := s.before, make(chan struct{})
	s.before = done
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		defer close(done)
		if before != nil {
			<-before
		}
		if s.ctx.Err() != nil {
			return // the relay hands it over again
		}
		status, body := s.o.Server.CallLater(s.ctx, address(l.Device), l.Call)
		if status == 0 {
			return
		}
		answer := link.Later{Device: l.Device, RequestID: l.RequestID, Status: status}
		answer.Body, _ = link.Encode(body)
		if s.send(link.Message{Later: &answer}) == errTooLong {
			answer.Status, answer.Body = http.StatusRequestEntityTooLarge, json.RawMessage(`{"ok":false,"error":"The result is too long for the relay"}`)
			_ = s.send(link.Message{Later: &answer})
		}
	}()
}

// address is whose requests the rate limits count together: a device's, on
// every connection of it.
func address(device string) string { return "device:" + device }

var errTooLong = errors.New("the message is too long for the relay")

// send leaves out a message that would make the relay end the connection of every device.
func (s *session) send(m link.Message) error {
	raw, err := link.Encode(m)
	if err != nil {
		return err
	}
	if len(raw) > link.MaxFrame {
		return errTooLong
	}
	return s.conn.Send(json.RawMessage(raw))
}
