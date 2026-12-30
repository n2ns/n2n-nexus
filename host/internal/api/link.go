package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"nexus/host/internal/modules"
)

// A link is one WebSocket that carries the tool calls and hook events of a
// program that keeps running, such as the Chrome extension: many requests at
// once, among them background waits, answered as they finish. A browser ends
// an extension that is quiet for 30 seconds, so the program sends a beat every
// 15 seconds and the host answers it.
const linkPath = "/api/link"

// linkSilence is how long a link may send nothing before the host ends it.
var linkSilence = 45 * time.Second

// linkBacklog is how many answers and notifications may wait for a slow
// program. One that falls further behind loses its link and watches again.
const linkBacklog = 1024

// linkRequest is one frame to the host. Exactly one of Hook, Call, Data, WatchPeers, WatchTasks, Tools and Beat is set.
type linkRequest struct {
	ID   int64           `json:"id"`
	Hook json.RawMessage `json:"hook"`
	Call json.RawMessage `json:"call"`
	// Data is an operation on the data of a module (internal/modules).
	Data       json.RawMessage `json:"data"`
	WatchPeers json.RawMessage `json:"watchPeers"`
	WatchTasks json.RawMessage `json:"watchTasks"`
	// Tools asks for the body of GET /api/tools.
	Tools bool `json:"tools"`
	Beat  bool `json:"beat"`
}

// linkAnswer is one frame to the program: the status and the body the HTTP endpoint would answer.
type linkAnswer struct {
	ID     int64 `json:"id"`
	Status int   `json:"status"`
	Body   any   `json:"body"`
}

// Watch queues a snapshot and then changes on one link. The callbacks
// must not block. End drops the link if its view can no longer be kept current.
type Watch struct {
	Snapshot func(body any)
	Delta    func(change any)
	End      func()
}

// PeerWatch watches the online sessions and the known profiles of IDs.
type PeerWatch struct {
	Watch
	IDs []string
}

// TaskWatch watches what list_tasks returns with Limit; 0 is its default.
type TaskWatch struct {
	Watch
	Limit int
}

// PeerWatchFunc starts a watch and returns the function that ends it.
type PeerWatchFunc func(*PeerWatch) (func(), error)

// TaskWatchFunc starts a watch and returns the function that ends it.
type TaskWatchFunc func(*TaskWatch) (func(), error)

func (s *Server) SetPeerWatch(fn PeerWatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchPeers = fn
}

func (s *Server) SetTaskWatch(fn TaskWatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchTasks = fn
}

// Frame says which frame of which link a request came in: links count up as
// they open, frames as they arrive. Zero: a request over HTTP.
type Frame struct{ Link, N int64 }

type frameKey struct{}

// WithFrame is the context of a request that came in f.
func WithFrame(ctx context.Context, f Frame) context.Context {
	return context.WithValue(ctx, frameKey{}, f)
}

// FrameOf is the frame that the request with this context came in.
func FrameOf(ctx context.Context) Frame { f, _ := ctx.Value(frameKey{}).(Frame); return f }

// Link is what the host does for one link, apart from the WebSocket that
// carries its frames (serveLink).
type Link struct {
	s       *Server
	id      int64
	ctx     context.Context
	cancel  context.CancelFunc
	address string
	write   func(ctx context.Context, frame any) error
	// queue: answers and notifications leave in their order.
	queue     chan any
	watcher   *modules.Watcher
	stopPeers func()
	stopTasks func()
	requests  sync.WaitGroup
	// mu: no request begins once Close waits for them.
	mu     sync.Mutex
	closed bool
	frames int64
}

// OpenLink begins a link. address is whose requests the rate limits count
// together. write sends one frame to the program, from several goroutines at
// once; it may block, and an error ends the link. Close must follow.
func (s *Server) OpenLink(address string, write func(ctx context.Context, frame any) error) *Link {
	s.links.Add(1)
	ctx, cancel := context.WithCancel(s.linksCtx)
	l := &Link{s: s, id: s.lastLink.Add(1), ctx: ctx, cancel: cancel, address: address, write: write, queue: make(chan any, linkBacklog)}
	l.watcher = &modules.Watcher{Notify: func(c modules.Change) { l.push(map[string]any{"changed": c}) }}
	go func() {
		for {
			select {
			case frame := <-l.queue:
				l.send(frame)
			case <-ctx.Done():
				return
			}
		}
	}()
	return l
}

// End ends the link without waiting for its requests.
func (l *Link) End() { l.cancel() }

func (l *Link) send(frame any) {
	if l.write(l.ctx, frame) != nil {
		l.cancel()
	}
}

func (l *Link) push(frame any) {
	select {
	case l.queue <- frame:
	default:
		l.cancel()
	}
}

// run answers the request id with what fn returns.
func (l *Link) run(id int64, fn func() (map[string]any, *httpError)) {
	l.requests.Add(1)
	go func() {
		defer l.requests.Done()
		body, e := fn()
		if l.ctx.Err() != nil {
			return
		}
		if e != nil {
			l.send(linkAnswer{id, e.status, errorBody(e.message)})
			return
		}
		l.send(linkAnswer{id, http.StatusOK, body})
	}()
}

func errorBody(message string) map[string]any { return map[string]any{"ok": false, "error": message} }

// Receive takes one frame of the program and does not wait for its answer. An
// error means that the frame is not a JSON object or that the link has ended.
func (l *Link) Receive(raw []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return context.Canceled
	}
	s := l.s
	l.frames++
	ctx := WithFrame(l.ctx, Frame{l.id, l.frames})
	var req linkRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	switch {
	case req.Beat:
		l.send(map[string]any{"beat": true})
	case req.Tools:
		l.run(req.ID, func() (map[string]any, *httpError) { return s.toolList(), nil })
	case req.Hook != nil:
		var hook struct {
			Client string `json:"client"`
		}
		_ = json.Unmarshal(req.Hook, &hook)
		if l.refuse(req.ID, hook.Client) {
			return nil
		}
		l.run(req.ID, func() (map[string]any, *httpError) {
			if wait := s.hookAddresses.Take(l.address); wait > 0 {
				return nil, rateLimited(wait, "this client address's hooks")
			}
			return s.hookCall(ctx, req.Hook)
		})
	case req.Call != nil:
		var call struct {
			Caller struct {
				Client string `json:"client"`
			} `json:"caller"`
		}
		_ = json.Unmarshal(req.Call, &call)
		if l.refuse(req.ID, call.Caller.Client) {
			return nil
		}
		l.run(req.ID, func() (map[string]any, *httpError) {
			if wait := s.addresses.Take(l.address); wait > 0 {
				return nil, rateLimited(wait, "this client address")
			}
			return s.toolCall(ctx, req.Call)
		})
	case req.WatchPeers != nil:
		l.watchPeers(req.ID, req.WatchPeers)
	case req.WatchTasks != nil:
		l.watchTasks(req.ID, req.WatchTasks)
	case req.Data != nil:
		s.opts.Modules.Do(l.watcher, req.Data, func(status int, body map[string]any) { l.push(linkAnswer{req.ID, status, body}) })
	default:
		l.send(linkAnswer{req.ID, http.StatusBadRequest, errorBody("Expected one of hook, call, data, watchPeers, watchTasks, tools and beat")})
	}
	return nil
}

// refuse answers a frame that speaks for a session of a hook client: those
// come from its hooks and the npm adapter, which use the HTTP endpoints. A
// program with a link is a direct client and has a name of its own.
func (l *Link) refuse(id int64, client string) bool {
	if !slices.Contains(l.s.opts.Contract.Hook.Clients, client) {
		return false
	}
	l.push(linkAnswer{id, http.StatusBadRequest, errorBody(fmt.Sprintf("%q is connected by its hooks; a program on a link uses a client name of its own", client))})
	return true
}

func (l *Link) watchPeers(id int64, raw json.RawMessage) {
	s := l.s
	s.mu.RLock()
	watch := s.watchPeers
	s.mu.RUnlock()
	var params struct {
		IDs []string `json:"ids"`
	}
	switch {
	case watch == nil:
		l.push(linkAnswer{id, http.StatusNotImplemented, errorBody("Peer discovery unavailable")})
	case l.stopPeers != nil:
		l.push(linkAnswer{id, http.StatusBadRequest, errorBody("Already watching peers on this link")})
	case s.opts.Contract.Tool("peers").ValidateArgs(raw) != nil || json.Unmarshal(raw, &params) != nil:
		l.push(linkAnswer{id, http.StatusBadRequest, errorBody("watchPeers expects an object with optional peers ids")})
	default:
		stop, err := watch(&PeerWatch{Watch: l.watch(id, "peerDelta"), IDs: params.IDs})
		l.stopPeers = l.watching(id, stop, err)
	}
}

func (l *Link) watchTasks(id int64, raw json.RawMessage) {
	s := l.s
	s.mu.RLock()
	watch := s.watchTasks
	s.mu.RUnlock()
	// The limit is the one of list_tasks; its filters are not for a watch.
	var params struct {
		Limit int `json:"limit"`
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	switch {
	case watch == nil:
		l.push(linkAnswer{id, http.StatusNotImplemented, errorBody("Task watching unavailable")})
	case l.stopTasks != nil:
		l.push(linkAnswer{id, http.StatusBadRequest, errorBody("Already watching tasks on this link")})
	case s.opts.Contract.Tool("list_tasks").ValidateArgs(raw) != nil || strict.Decode(&params) != nil:
		l.push(linkAnswer{id, http.StatusBadRequest, errorBody("watchTasks expects an object with an optional list_tasks limit")})
	default:
		stop, err := watch(&TaskWatch{Watch: l.watch(id, "taskDelta"), Limit: params.Limit})
		l.stopTasks = l.watching(id, stop, err)
	}
}

// watch answers the request id with the snapshot and sends each change in a frame named delta.
func (l *Link) watch(id int64, delta string) Watch {
	return Watch{
		Snapshot: func(body any) { l.push(linkAnswer{id, http.StatusOK, body}) },
		Delta:    func(change any) { l.push(map[string]any{delta: change}) },
		End:      l.End,
	}
}

// watching returns the function that ends the watch, nil when it did not start.
func (l *Link) watching(id int64, stop func(), err error) func() {
	if err != nil {
		l.push(linkAnswer{id, http.StatusInternalServerError, errorBody(err.Error())})
		return nil
	}
	return stop
}

// Close ends the link with its requests and waits, and tells that it has ended.
func (l *Link) Close() {
	defer l.s.links.Done()
	l.cancel()
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	if l.stopPeers != nil {
		l.stopPeers()
	}
	if l.stopTasks != nil {
		l.stopTasks()
	}
	l.requests.Wait()
	l.s.opts.Modules.Leave(l.watcher)
	l.s.opts.LinkClosed(l.id)
}

// CloseLinks ends every link and waits until their requests are done.
func (s *Server) CloseLinks() {
	s.closeLinks()
	s.links.Wait()
}

func (s *Server) serveLink(w http.ResponseWriter, r *http.Request) {
	// The guard accepted the origin already.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return // Accept has answered
	}
	defer conn.CloseNow()
	conn.SetReadLimit(MaxBodyBytes)
	link := s.OpenLink("address:"+remoteIP(r), func(ctx context.Context, frame any) error {
		raw, _ := json.Marshal(frame)
		ctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		return conn.Write(ctx, websocket.MessageText, raw)
	})
	defer link.Close()
	first := map[string]any{"contractVersion": s.opts.Contract.Version}
	// A browser does not know the name of its computer: this host's, when the browser is on it.
	if ip := net.ParseIP(remoteIP(r)); ip != nil && ip.IsLoopback() {
		if name, err := os.Hostname(); err == nil {
			first["hostname"] = name
		}
	}
	link.send(first)
	for {
		ctx, done := context.WithTimeout(link.ctx, linkSilence)
		_, raw, err := conn.Read(ctx)
		done()
		if err != nil {
			return
		}
		if link.Receive(raw) != nil {
			_ = conn.Close(websocket.StatusUnsupportedData, "expected a JSON object")
			return
		}
	}
}
