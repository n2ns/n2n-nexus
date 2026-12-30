package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"nexus/host/internal/modules"
)

const uploadPath = "/api/attachments"

func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > modules.MaxAttachmentBytes {
		writeCloseError(w, &httpError{status: 413, message: "File exceeds 128 MiB"})
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))
	defer rc.SetReadDeadline(time.Time{})
	file, err := s.opts.Modules.Upload(http.MaxBytesReader(w, r.Body, modules.MaxAttachmentBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		var invalid modules.AttachmentError
		switch {
		case errors.As(err, &tooLarge):
			writeCloseError(w, &httpError{status: 413, message: "File exceeds 128 MiB"})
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

// PublishAttachment uses the same store as the link's snapshot and downloads.
func (s *Server) PublishAttachment(ctx context.Context, id Identity, upload, filename, text string) (any, error) {
	result, err := s.opts.Modules.PublishAttachment(ctx, upload, id.ID, id.Name, filename, text)
	var invalid modules.AttachmentError
	if errors.As(err, &invalid) {
		return nil, Errorf("%s", invalid)
	}
	return result, err
}
