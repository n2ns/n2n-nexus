// Package link is what the host and the relay share: the messages between them
// and how one WebSocket carries them (see messages/).
package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/coder/websocket"
)

const (
	// Beat is how often each side of a connection says that it is there.
	Beat = 15 * time.Second
	// Silence is how long a connection may bring nothing before it counts as lost.
	Silence = 45 * time.Second
	// MaxFrame is the size of the largest message: maxBodyBytes of contract/errors.json
	// and room for the envelope around it.
	MaxFrame = 16<<20 + 4096

	// A message may take writeTime and what its size needs at slowest bytes a second,
	// which is less than Silence for the largest one: the other side reads it as long.
	writeTime = 10 * time.Second
	slowest   = 512 << 10
	backlog   = 1024
)

// ErrBehind ends a connection whose other side reads too slowly.
var ErrBehind = errors.New("the other side of the link reads too slowly")

// Message is one message between the host and the relay. One of its groups is set.
type Message = Envelope[json.RawMessage]

// Envelope lets the sender encode a typed frame together with its channel.
// The receiver keeps Frame as raw JSON to forward it without re-encoding.
type Envelope[F any] struct {
	Beat bool `json:"beat,omitempty"`

	// Open begins the channel of a device, On carries a Frame of it, Close ends it.
	// The numbers of the channels begin at 1.
	Open   int64  `json:"open,omitempty"`
	Device string `json:"device,omitempty"`
	On     int64  `json:"on,omitempty"`
	Frame  F      `json:"frame,omitempty"`
	Close  int64  `json:"close,omitempty"`

	// Host identifies the computer on connection and after a rename.
	Host *Host `json:"host,omitempty"`
	Pair *Pair `json:"pair,omitempty"`

	Later *Later `json:"later,omitempty"`

	// Devices, from the relay, are all devices that it knows, also none. From the host they
	// are what another relay of the user knows and this one does not.
	Devices []Device `json:"devices,omitzero"`
}

// Host identifies a computer independently of its display name.
type Host struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Pair carries a short-code query or its answer. A non-nil, empty Link
// means that this host did not recognize the code.
type Pair struct {
	ID   string  `json:"id"`
	Code string  `json:"code,omitempty"`
	Link *string `json:"link,omitempty"`
}

// Device is the registration of a device. Token is the SHA-256 of its token in hex. The
// times are Unix seconds; a device with RevokedAt is revoked for good.
type Device struct {
	Token     string `json:"token"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"createdAt"`
	RevokedAt *int64 `json:"revokedAt,omitempty"`
}

// Later is a tool call that the relay keeps until the host has answered it, or that
// answer. A call has Device and Call, an answer Device, Status and Body.
type Later struct {
	Device    string          `json:"device,omitempty"`
	RequestID string          `json:"requestId"`
	Call      json.RawMessage `json:"call,omitempty"`
	Status    int             `json:"status,omitempty"`
	Body      json.RawMessage `json:"body,omitempty"`
}

// Conn sends messages in their order, without waiting for the other side.
type Conn struct {
	ws    *websocket.Conn
	queue chan []byte
	ctx   context.Context
	end   context.CancelCauseFunc
}

// New takes over ws. Run must follow; it ends with ctx.
func New(ctx context.Context, ws *websocket.Conn) *Conn {
	ws.SetReadLimit(MaxFrame)
	ctx, end := context.WithCancelCause(ctx)
	return &Conn{ws: ws, queue: make(chan []byte, backlog), ctx: ctx, end: end}
}

// Encode leaves <, > and & as they are. json.Marshal makes six bytes of each, so that
// a frame which the sender may send would not fit in here.
func Encode(message any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(message)
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), err
}

// Send queues a message. The connection ends when too many wait.
func (c *Conn) Send(message any) error {
	raw, err := Encode(message)
	if err != nil {
		return err
	}
	return c.SendEncoded(raw)
}

// SendEncoded takes ownership of one already encoded JSON message.
func (c *Conn) SendEncoded(raw json.RawMessage) error {
	select {
	case <-c.ctx.Done():
		return context.Cause(c.ctx)
	default:
	}
	select {
	case c.queue <- raw:
		return nil
	default:
		c.end(ErrBehind)
		return ErrBehind
	}
}

// End ends the connection; Run returns why.
func (c *Conn) End(why error) { c.end(why) }

// Run hands every message to receive, one after the other, until the connection
// ends or receive returns an error, and says why. With beats it also sends one
// every Beat: the side that opened the connection does.
func (c *Conn) Run(beats bool, receive func(raw []byte) error) error {
	defer c.ws.CloseNow()
	written := make(chan struct{})
	go func() {
		defer close(written)
		c.write(beats)
	}()
	for {
		ctx, done := context.WithTimeout(c.ctx, Silence)
		_, raw, err := c.ws.Read(ctx)
		done()
		if err == nil {
			err = receive(raw)
		}
		if err != nil {
			c.end(err)
			break
		}
	}
	<-written
	return context.Cause(c.ctx)
}

func (c *Conn) write(beats bool) {
	var tick <-chan time.Time
	if beats {
		ticker := time.NewTicker(Beat)
		defer ticker.Stop()
		tick = ticker.C
	}
	for {
		raw := []byte(`{"beat":true}`)
		select {
		case <-c.ctx.Done():
			return
		case raw = <-c.queue:
		case <-tick:
		}
		ctx, done := context.WithTimeout(c.ctx, writeTime+time.Duration(len(raw))*time.Second/slowest)
		err := c.ws.Write(ctx, websocket.MessageText, raw)
		done()
		if err != nil {
			c.end(err)
			return
		}
	}
}
