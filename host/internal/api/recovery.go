package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"unicode/utf8"
)

// What a phone asks for to recover what it missed (chatHistory and requestState in contract/errors.json).

func (l *Link) history(id int64, raw json.RawMessage) {
	params := struct {
		Session string `json:"session"`
		Before  *int64 `json:"before"`
		Limit   int    `json:"limit"`
	}{Limit: 16}
	l.s.mu.RLock()
	fn := l.s.chatHistory
	l.s.mu.RUnlock()
	if !strict(raw, &params) || params.Session == "" || params.Before != nil && *params.Before < 1 || params.Limit < 1 || params.Limit > 64 {
		l.push(linkAnswer{id, 400, errorBody("chatHistory requires session, with an optional before from 1 and limit from 1 to 64")})
		return
	}
	if fn == nil {
		l.push(linkAnswer{id, 501, errorBody("Chat unavailable")})
		return
	}
	before := int64(0)
	if params.Before != nil {
		before = *params.Before
	}
	body, err := fn(params.Session, before, params.Limit)
	if err != nil {
		l.push(linkAnswer{id, http.StatusInternalServerError, errorBody(err.Error())})
		return
	}
	l.push(linkAnswer{id, http.StatusOK, body})
}

func (l *Link) requestState(ctx context.Context, id int64, raw json.RawMessage) {
	var params struct {
		Caller     json.RawMessage `json:"caller"`
		RequestIDs []string        `json:"requestIds"`
	}
	l.s.mu.RLock()
	fn := l.s.requestState
	l.s.mu.RUnlock()
	ok := strict(raw, &params) && len(params.RequestIDs) >= 1 && len(params.RequestIDs) <= 100 &&
		!slices.ContainsFunc(params.RequestIDs, func(s string) bool { return s == "" || utf8.RuneCountInString(s) > 128 })
	caller := l.s.parseCaller(params.Caller)
	if !ok || caller == nil {
		l.push(linkAnswer{id, 400, errorBody("requestState requires caller and 1 to 100 requestIds")})
		return
	}
	if fn == nil {
		l.push(linkAnswer{id, 501, errorBody("Request states unavailable")})
		return
	}
	if l.refuse(id, caller.Client) {
		return
	}
	w := l.watch(id, "receipt")
	if err := fn(ctx, &w, caller, params.RequestIDs); err != nil {
		l.push(linkAnswer{id, http.StatusInternalServerError, errorBody(err.Error())})
	}
}
