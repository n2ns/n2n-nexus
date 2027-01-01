package api

import (
	"bytes"
	"encoding/json"
	"strings"
)

// A call action is bound to its watching link, never to a device ID in a command.
type CallAction struct {
	Minutes      int      `json:"minutes"`
	Action       string   `json:"action"`
	Busy         *bool    `json:"busy"`
	CallID       string   `json:"callId"`
	ItemIDs      []string `json:"itemIds"`
	TurnID       string   `json:"turnId"`
	OriginTurnID string   `json:"originTurnId"`
	Reason       string   `json:"reason"`
	Immediate    bool     `json:"immediate"`
	Merge        bool     `json:"merge"`
	// Auto: an open page reported it by itself; the user has not touched the phone.
	Auto bool `json:"auto"`
}

type CallConnection struct {
	Close func()
	Act   func(CallAction, func(int, any))
}
type CallWatchFunc func(*Watch, string, bool) (*CallConnection, error)

func (s *Server) SetCallWatch(fn CallWatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchCalls = fn
}

func (l *Link) startCalls(id int64, raw json.RawMessage) {
	l.s.mu.RLock()
	fn := l.s.watchCalls
	l.s.mu.RUnlock()
	var params struct {
		DeviceID string `json:"deviceId"`
		Busy     *bool  `json:"busy"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	switch {
	case fn == nil:
		l.push(linkAnswer{id, 501, errorBody("Calls unavailable")})
	case l.calls != nil:
		l.push(linkAnswer{id, 400, errorBody("Already watching calls on this link")})
	case d.Decode(&params) != nil || strings.TrimSpace(params.DeviceID) == "" || len(params.DeviceID) > 128 || params.Busy == nil:
		l.push(linkAnswer{id, 400, errorBody("watchCalls requires deviceId and busy")})
	default:
		w := l.watch(id, "callDelta")
		c, err := fn(&w, params.DeviceID, *params.Busy)
		if err != nil {
			l.push(linkAnswer{id, 500, errorBody(err.Error())})
			return
		}
		l.calls = c
	}
}

func (l *Link) actOnCall(id int64, raw json.RawMessage) {
	var action CallAction
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if l.calls == nil || d.Decode(&action) != nil || action.Action == "" {
		l.push(linkAnswer{id, 400, errorBody("Watch calls first and supply a callAction")})
		return
	}
	l.calls.Act(action, func(status int, body any) {
		if status != 200 {
			body = errorBody(body.(string))
		}
		l.push(linkAnswer{id, status, body})
	})
}
