package api

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"unicode/utf8"

	"nexus/link"
)

// What a phone asks for to recover what it missed (chatHistory, requestState and accept in contract/errors.json).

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

func (l *Link) requestState(id int64, raw json.RawMessage) {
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
	if err := fn(&w, caller, params.RequestIDs); err != nil {
		l.push(linkAnswer{id, http.StatusInternalServerError, errorBody(err.Error())})
	}
}

func (l *Link) accept(id int64, raw json.RawMessage) {
	var ways []string
	if json.Unmarshal(raw, &ways) != nil || !slices.Contains(ways, "deflate") {
		l.push(linkAnswer{id, 400, errorBody("accept expects [\"deflate\"]")})
		return
	}
	l.push(linkAnswer{id, http.StatusOK, map[string]any{"accept": []string{"deflate"}}})
	l.deflate.Store(true)
}

// deflateFrom is the size from which compressing the frames of real conversations saves anything after Base64.
const deflateFrom = 2048

// fileAnswer is a linkAnswer with a chunk of a file, which is compressed already more often than not.
type fileAnswer linkAnswer

// deflated is frame, compressed when that makes it smaller.
func deflated(frame any) any {
	if _, file := frame.(fileAnswer); file {
		return frame
	}
	raw, err := link.Encode(frame)
	if err != nil || len(raw) < deflateFrom {
		return frame
	}
	var out bytes.Buffer
	w, _ := flate.NewWriter(&out, flate.DefaultCompression) // only a wrong level fails
	_, _ = w.Write(raw)
	_ = w.Close()
	z, err := link.Encode(map[string]string{"z": base64.StdEncoding.EncodeToString(out.Bytes())})
	if err != nil || len(z) >= len(raw) {
		return json.RawMessage(raw)
	}
	return json.RawMessage(z)
}
