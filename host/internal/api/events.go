package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

// PhoneState is what a device says of itself.
type PhoneState struct {
	DND  *bool `json:"dnd"`
	Busy *bool `json:"busy"`
}

// Limits are the times, in minutes, after which a device wants to hear of an event again; 0 is off.
type Limits struct {
	Command  int `json:"command,omitempty"`
	Approval int `json:"approval,omitempty"`
	Question int `json:"question,omitempty"`
	Draft    int `json:"draft,omitempty"`
	Missed   int `json:"missed,omitempty"`
}

type EventState struct {
	EventID string `json:"eventId"`
	State   string `json:"state"`
	// Auto: an open page reported it by itself; the user has not touched the phone.
	Auto bool `json:"auto"`
}

type Snooze struct {
	EventID string `json:"eventId"`
	Minutes int    `json:"minutes"`
}

type CallAction struct {
	Action   string   `json:"action"`
	CallID   string   `json:"callId"`
	EventIDs []string `json:"eventIds"`
}

// PrimaryPhone is whether the device is the primary phone of the host, and the revision of the choice: the one
// that the host has, or with a request the one that the user saw when choosing.
type PrimaryPhone struct {
	Primary  *bool  `json:"primary"`
	Revision *int64 `json:"revision"`
}

// EventRequest is one request of a device that watches the events. It is bound to its link, never to a
// device ID in the request. One of its fields is set.
type EventRequest struct {
	Phone  *PhoneState
	Limits *Limits
	State  *EventState
	Snooze *Snooze
	Call   *CallAction
	// Primary: this device becomes the primary phone of the host, or is it no longer.
	Primary *PrimaryPhone
}

type EventWatch struct {
	Watch
	DeviceID string
	// Number is the phone number of the installation, "" for a program without one.
	Number string
	Phone  PhoneState
	Limits Limits
}

// EventConnection is a device that watches. Do answers through reply before the changes of others follow.
type EventConnection struct {
	Close func()
	Do    func(r EventRequest, reply func(status int, body any))
}

// ErrNumberTaken: the phone number belongs to another installation.
var ErrNumberTaken = errors.New("This phone number belongs to another installation")

var phoneNumber = regexp.MustCompile("^[1-9][0-9]{7}$")

type EventWatchFunc func(*EventWatch) (*EventConnection, error)

func (s *Server) SetEventWatch(fn EventWatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchEvents = fn
}

// SetInterrupt: fn stops the running turn of a session.
func (s *Server) SetInterrupt(fn func(phone bool, session string) (int, any)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interrupt = fn
}

func strict(raw json.RawMessage, v any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return bytes.HasPrefix(raw, []byte("{")) && d.Decode(v) == nil
}

func (p PhoneState) valid() bool { return p.DND != nil && p.Busy != nil }

// limits reads Limits. A zero is refused like any other number out of range.
func limits(raw json.RawMessage, l *Limits) bool {
	var given map[string]int
	if !strict(raw, l) || json.Unmarshal(raw, &given) != nil {
		return false
	}
	for _, minutes := range given {
		if minutes < 1 || minutes > 1440 {
			return false
		}
	}
	return true
}

func (l *Link) startEvents(id int64, raw json.RawMessage) {
	l.s.mu.RLock()
	fn := l.s.watchEvents
	l.s.mu.RUnlock()
	var params struct {
		DeviceID string          `json:"deviceId"`
		Number   *string         `json:"number"`
		Phone    PhoneState      `json:"phone"`
		Limits   json.RawMessage `json:"limits"`
	}
	var w EventWatch
	switch {
	case fn == nil:
		l.push(linkAnswer{id, 501, errorBody("Events unavailable")})
	case l.events != nil:
		l.push(linkAnswer{id, 400, errorBody("Already watching events on this link")})
	case !strict(raw, &params) || strings.TrimSpace(params.DeviceID) == "" || len(params.DeviceID) > 128 || !params.Phone.valid() || !limits(params.Limits, &w.Limits):
		l.push(linkAnswer{id, 400, errorBody("watchEvents requires deviceId, phone with dnd and busy, and limits in whole minutes from 1 to 1440")})
	case params.Number != nil && !phoneNumber.MatchString(*params.Number):
		l.push(linkAnswer{id, 400, errorBody("number is a string of eight digits, the first from 1 to 9")})
	default:
		w.Watch, w.DeviceID, w.Phone = l.watch(id, "eventDelta"), params.DeviceID, params.Phone
		if params.Number != nil {
			w.Number = *params.Number
		}
		c, err := fn(&w)
		if errors.Is(err, ErrNumberTaken) {
			body := errorBody(err.Error())
			body["reason"] = "number_taken"
			l.push(linkAnswer{id, http.StatusConflict, body})
			return
		}
		if err != nil {
			l.push(linkAnswer{id, 500, errorBody(err.Error())})
			return
		}
		l.events, l.device = c, w.DeviceID
	}
}

// eventRequest takes the requests that need watchEvents on the same link.
func (l *Link) eventRequest(req linkRequest) {
	var r EventRequest
	ok := l.events != nil
	switch {
	case !ok:
	case req.PhoneState != nil:
		r.Phone = &PhoneState{}
		ok = strict(req.PhoneState, r.Phone) && r.Phone.valid()
	case req.Limits != nil:
		r.Limits = &Limits{}
		ok = limits(req.Limits, r.Limits)
	case req.EventState != nil:
		r.State = &EventState{}
		ok = strict(req.EventState, r.State) && r.State.EventID != ""
	case req.Snooze != nil:
		r.Snooze = &Snooze{}
		ok = strict(req.Snooze, r.Snooze) && r.Snooze.EventID != ""
	case req.PrimaryPhone != nil:
		r.Primary = &PrimaryPhone{}
		ok = strict(req.PrimaryPhone, r.Primary) && r.Primary.Primary != nil && r.Primary.Revision != nil
	case req.CallAction != nil:
		r.Call = &CallAction{}
		ok = strict(req.CallAction, r.Call)
	}
	if !ok {
		l.push(linkAnswer{req.ID, 400, errorBody("Watch the events first, and send the fields of the contract")})
		return
	}
	l.events.Do(r, func(status int, body any) { l.push(linkAnswer{req.ID, status, body}) })
}

func (l *Link) interrupt(id int64, raw json.RawMessage) {
	var params struct {
		Session string `json:"session"`
	}
	l.s.mu.RLock()
	fn := l.s.interrupt
	l.s.mu.RUnlock()
	switch {
	case !strict(raw, &params) || params.Session == "":
		l.push(linkAnswer{id, 400, errorBody("interrupt requires session")})
	case fn == nil:
		l.push(linkAnswer{id, 501, errorBody("Interrupting unavailable")})
	default:
		status, body := fn(l.events != nil, params.Session)
		l.push(linkAnswer{id, status, body})
	}
}

// Later frames of a request follow its answer, however early they are made.
type follower struct {
	mu       sync.Mutex
	answered bool
	frames   []any
	push     func(any)
}

func (f *follower) send(frame any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.answered {
		f.push(frame)
	} else {
		f.frames = append(f.frames, frame)
	}
}

func (f *follower) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = true
	for _, frame := range f.frames {
		f.push(frame)
	}
	f.frames = nil
}

type followKey struct{}

// Follow returns what sends a frame on the link of this request, after the answer; nil over HTTP.
func Follow(ctx context.Context) func(frame any) {
	if f, _ := ctx.Value(followKey{}).(*follower); f != nil {
		return f.send
	}
	return nil
}
