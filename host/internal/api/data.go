package api

import (
	"errors"
	"net/http"
	"strings"

	"nexus/host/internal/attachments"
	"nexus/host/internal/modules"
)

// Attachment metadata uses ordinary snapshots and notifications. Read the
// bytes separately so a download never holds the modules' watch lock.
func (l *Link) data(id int64, raw []byte) {
	answer := func(body map[string]any, err error) {
		status := http.StatusOK
		if err != nil {
			status = http.StatusInternalServerError
			var bad modules.BadRequest
			var invalid attachments.Invalid
			if errors.As(err, &bad) || errors.As(err, &invalid) {
				status = http.StatusBadRequest
			}
			body = errorBody(err.Error())
		}
		l.push(linkAnswer{id, status, body})
	}
	r, err := modules.Parse(raw)
	if err != nil {
		answer(nil, err)
		return
	}
	if r.Module == attachments.Module {
		switch r.Op {
		case "get":
			if strings.HasPrefix(r.Key, "file/") {
				chunk, err := l.s.opts.Attachments.Chunk(r.Key)
				body := map[string]any{"found": chunk != nil}
				if chunk != nil {
					body["value"] = chunk
				}
				if err != nil {
					answer(nil, err)
				} else {
					l.push(fileAnswer{id, http.StatusOK, body})
				}
				return
			}
		case "list", "watch":
		default:
			answer(nil, modules.BadRequest("data: attachments are read-only"))
			return
		}
	}
	l.s.opts.Modules.Do(l.watcher, r, answer)
}
