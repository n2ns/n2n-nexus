package api

import (
	"errors"
	"net/http"
	"time"

	"nexus/host/internal/attachments"
)

const uploadPath = "/api/attachments"

func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > attachments.MaxBytes {
		writeCloseError(w, &httpError{status: 413, message: attachments.TooLarge.Error()})
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))
	defer rc.SetReadDeadline(time.Time{})
	file, err := s.opts.Attachments.Upload(r.Body)
	if err != nil {
		var invalid attachments.Invalid
		switch {
		case errors.Is(err, attachments.TooLarge):
			writeCloseError(w, &httpError{status: 413, message: attachments.TooLarge.Error()})
		case errors.As(err, &invalid):
			writeCloseError(w, &httpError{status: 400, message: err.Error()})
		default:
			s.opts.Logger.Printf("upload: %v", err)
			writeCloseError(w, &httpError{status: 500, message: "Could not store attachment"})
		}
		return
	}
	writeJSON(w, 200, file, nil)
}
