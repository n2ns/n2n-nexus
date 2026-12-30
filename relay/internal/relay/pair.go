package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"nexus/link"
	"nexus/relay/internal/failures"
)

// A query lives only while its HTTP request waits. Only the computers know the codes.
type query struct {
	waiting map[*hostEnd]bool
	result  chan string
}

func (r *Relay) pair(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	source, known := failures.Source(req)
	if !known {
		if addr, err := netip.ParseAddrPort(req.RemoteAddr); err == nil {
			source, known = addr.Addr().Unmap(), true
		}
	}
	if known && r.wrongCodes.Blocks(source, time.Now()) {
		refuse(w, http.StatusTooManyRequests, "Too many wrong codes")
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 1024))
	if err != nil || json.Unmarshal(raw, &input) != nil || len(input.Code) != 6 || strings.Trim(input.Code, "0123456789") != "" {
		refuse(w, http.StatusBadRequest, "Expected a six-digit code")
		return
	}

	answer := r.askHosts(req.Context(), input.Code)
	if req.Context().Err() != nil || r.ctx.Err() != nil {
		return
	}
	if answer == "" {
		if known {
			r.wrongCodes.Add(source, time.Now())
		}
		refuse(w, http.StatusNotFound, "Unknown or expired code")
		return
	}
	if known {
		r.wrongCodes.Forget(source)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"link": answer})
}

func (r *Relay) askHosts(ctx context.Context, code string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r.mu.Lock()
	r.lastQuery++
	id := strconv.FormatUint(r.lastQuery, 10)
	q := &query{waiting: map[*hostEnd]bool{}, result: make(chan string, 1)}
	message := link.Message{Pair: &link.Pair{ID: id, Code: code}}
	for _, h := range r.online {
		if h.conn.Send(message) == nil {
			q.waiting[h] = true
		}
	}
	if len(q.waiting) == 0 {
		r.mu.Unlock()
		return ""
	}
	r.queries[id] = q
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.queries, id)
		r.mu.Unlock()
	}()
	select {
	case answer := <-q.result:
		return answer
	case <-ctx.Done():
	case <-r.ctx.Done():
	}
	return ""
}

// pairAnswer runs with mu held. A disconnect counts as one negative answer.
func (r *Relay) pairAnswer(h *hostEnd, id, answer string) {
	q := r.queries[id]
	if q == nil || !q.waiting[h] {
		return
	}
	delete(q.waiting, h)
	if answer != "" || len(q.waiting) == 0 {
		delete(r.queries, id)
		q.result <- answer
	}
}
