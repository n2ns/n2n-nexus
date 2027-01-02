package api

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"nexus/host/internal/config"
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

// linkRequest is one frame to the host. Each frame carries one request.
type linkRequest struct {
	RecentProjects json.RawMessage `json:"recentProjects"`
	OpenProject    json.RawMessage `json:"openProject"`
	Launcher       json.RawMessage `json:"launcher"`
	LaunchFailed   json.RawMessage `json:"launchFailed"`
	ID             int64           `json:"id"`
	Hook           json.RawMessage `json:"hook"`
	Call           json.RawMessage `json:"call"`
	// Data is an operation on the data of a module (internal/modules).
	Data           json.RawMessage `json:"data"`
	WatchPeers     json.RawMessage `json:"watchPeers"`
	WatchTasks     json.RawMessage `json:"watchTasks"`
	WatchMeetings  json.RawMessage `json:"watchMeetings"`
	WatchEvents    json.RawMessage `json:"watchEvents"`
	PhoneState     json.RawMessage `json:"phoneState"`
	Limits         json.RawMessage `json:"limits"`
	EventState     json.RawMessage `json:"eventState"`
	Snooze         json.RawMessage `json:"snooze"`
	PrimaryPhone   json.RawMessage `json:"primaryPhone"`
	CallAction     json.RawMessage `json:"callAction"`
	Interrupt      json.RawMessage `json:"interrupt"`
	WatchChat      json.RawMessage `json:"watchChat"`
	ChatHistory    json.RawMessage `json:"chatHistory"`
	RequestState   json.RawMessage `json:"requestState"`
	Accept         json.RawMessage `json:"accept"`
	WatchTurns     json.RawMessage `json:"watchTurns"`
	WatchApprovals json.RawMessage `json:"watchApprovals"`
	Approve        json.RawMessage `json:"approve"`
	WatchStalls    json.RawMessage `json:"watchStalls"`
	AnswerStall    json.RawMessage `json:"answerStall"`
	Usage          json.RawMessage `json:"usage"`
	Relays         bool            `json:"relays"`
	Paired         json.RawMessage `json:"paired"`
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

// PeerWatch watches the online sessions and the known profiles of IDs and of all sessions of Clients.
type PeerWatch struct {
	Watch
	IDs     []string
	Clients []string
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

// WatchFunc starts a snapshot and delta subscription without filters.
type WatchFunc func(*Watch) (func(), error)

// AnswerStallFunc takes the user's choice about a stalled session and returns the status and body.
type AnswerStallFunc func(phone bool, stall, action, client string) (int, any)

func (s *Server) SetStallWatch(fn WatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchStalls = fn
}

func (s *Server) SetAnswerStall(fn AnswerStallFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answerStall = fn
}

// ApproveFunc answers a pending request and returns the status and body.
type ApproveFunc func(phone bool, approval string, allow bool, message string, answers map[string]string) (int, any)

func (s *Server) SetMeetingWatch(fn WatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchMeetings = fn
}

// ChatWatchFunc returns a stop function only for the page that goes live. recent above 0 starts with that many of the latest.
type ChatWatchFunc func(w *Watch, after, recent int64) (func(), error)

// ChatHistoryFunc returns the last limit events of a session before a number, 0 for its latest.
type ChatHistoryFunc func(session string, before int64, limit int) (map[string]any, error)

// RequestStateFunc answers with the state of earlier requests of a caller and then tells of changes.
type RequestStateFunc func(ctx context.Context, w *Watch, caller *Caller, requestIDs []string) error

func (s *Server) SetRecovery(history ChatHistoryFunc, requests RequestStateFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chatHistory, s.requestState = history, requests
}

func (s *Server) SetChatWatch(fn ChatWatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchChat = fn
}

func (s *Server) SetTurnWatch(fn WatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchTurns = fn
}

func (s *Server) SetApprovalWatch(fn WatchFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchApprovals = fn
}

func (s *Server) SetApprove(fn ApproveFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approve = fn
}

// Frame says which frame of which link a request came in: links count up as
// they open, frames as they arrive. Zero: a request over HTTP. Phone: the link
// watches the events, which only a phone does. A computer's own client does not.
type Frame struct {
	Link, N int64
	Phone   bool
	// Device is the installation of that phone.
	Device string
}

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
	queue         chan any
	watcher       *modules.Watcher
	launcher      *LauncherConnection
	stopPeers     func()
	stopMeetings  func()
	stopChat      func()
	events        *EventConnection
	device        string // that watches the events
	stopTurns     func()
	stopApprovals func()
	stopStalls    func()
	stopTasks     func()
	requests      sync.WaitGroup
	// mu: no request begins once Close waits for them.
	mu     sync.Mutex
	closed bool
	frames int64
	// deflate: the program reads compressed frames.
	deflate atomic.Bool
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

// Greet sends the first frame of the host: its contract version, and the name
// of its computer unless that is empty. It comes before the first Receive.
func (l *Link) Greet(computer string) {
	first := map[string]any{"contractVersion": l.s.opts.Contract.Version}
	if computer != "" {
		first["hostname"] = computer
	}
	l.send(first)
}

// Done closes when the link ends.
func (l *Link) Done() <-chan struct{} { return l.ctx.Done() }

// End ends the link without waiting for its requests.
func (l *Link) End() { l.cancel() }

func (l *Link) send(frame any) {
	if l.deflate.Load() {
		frame = deflated(frame)
	}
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

// run answers the request id with what fn returns, and then calls after.
func (l *Link) run(id int64, fn func() (map[string]any, *httpError), after ...func()) {
	l.requests.Add(1)
	go func() {
		defer l.requests.Done()
		body, e := fn()
		if l.ctx.Err() != nil {
			return
		}
		if e != nil {
			l.send(linkAnswer{id, e.status, errorBody(e.message)})
		} else {
			l.send(linkAnswer{id, http.StatusOK, body})
		}
		for _, f := range after {
			f()
		}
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
	ctx := WithFrame(l.ctx, Frame{l.id, l.frames, l.events != nil, l.device})
	var req linkRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	switch {
	case req.Beat:
		l.send(map[string]any{"beat": true})
	case req.Tools:
		l.run(req.ID, func() (map[string]any, *httpError) { return s.toolList(), nil })
	case req.Relays:
		l.run(req.ID, func() (map[string]any, *httpError) {
			addresses := []string{}
			if s.opts.Relays != nil {
				addresses = append(addresses, s.opts.Relays()...)
			}
			return map[string]any{"relays": addresses}, nil
		})
	case req.Paired != nil:
		l.paired(req.ID, req.Paired)
	case req.RecentProjects != nil || req.OpenProject != nil || req.Launcher != nil || req.LaunchFailed != nil:
		l.projectRequest(ctx, req)
	case req.WatchMeetings != nil:
		s.mu.RLock()
		fn := s.watchMeetings
		s.mu.RUnlock()
		l.subscribe(req.ID, req.WatchMeetings, "meetingDelta", fn, &l.stopMeetings)
	case req.WatchEvents != nil:
		l.startEvents(req.ID, req.WatchEvents)
	case req.PhoneState != nil || req.Limits != nil || req.EventState != nil || req.Snooze != nil || req.PrimaryPhone != nil || req.CallAction != nil:
		l.eventRequest(req)
	case req.Interrupt != nil:
		l.interrupt(req.ID, req.Interrupt)
	case req.WatchChat != nil:
		s.mu.RLock()
		fn := s.watchChat
		s.mu.RUnlock()
		var params struct {
			After  int64  `json:"after"`
			Recent *int64 `json:"recent"`
		}
		recent := int64(0)
		ok := strict(req.WatchChat, &params) && params.After >= 0
		if ok && params.Recent != nil {
			recent = *params.Recent
			ok = params.After == 0 && recent >= 1 && recent <= 1000
		}
		switch {
		case fn == nil:
			l.push(linkAnswer{req.ID, 501, errorBody("Chat unavailable")})
		case l.stopChat != nil:
			l.push(linkAnswer{req.ID, 400, errorBody("Already watching chat on this link")})
		case !ok:
			l.push(linkAnswer{req.ID, 400, errorBody("watchChat expects an object with an optional non-negative after cursor, or recent from 1 to 1000 without one")})
		default:
			w := l.watch(req.ID, "chatDelta")
			stop, err := fn(&w, params.After, recent)
			l.stopChat = l.watching(req.ID, stop, err)
		}
	case req.ChatHistory != nil:
		l.history(req.ID, req.ChatHistory)
	case req.RequestState != nil:
		l.requestState(ctx, req.ID, req.RequestState)
	case req.Accept != nil:
		l.accept(req.ID, req.Accept)
	case req.WatchTurns != nil:
		s.mu.RLock()
		fn := s.watchTurns
		s.mu.RUnlock()
		l.subscribe(req.ID, req.WatchTurns, "turnDelta", fn, &l.stopTurns)
	case req.WatchApprovals != nil:
		s.mu.RLock()
		fn := s.watchApprovals
		s.mu.RUnlock()
		l.subscribe(req.ID, req.WatchApprovals, "approvalDelta", fn, &l.stopApprovals)
	case req.Approve != nil:
		l.approve(req.ID, req.Approve)
	case req.WatchStalls != nil:
		s.mu.RLock()
		fn := s.watchStalls
		s.mu.RUnlock()
		l.subscribe(req.ID, req.WatchStalls, "stallDelta", fn, &l.stopStalls)
	case req.AnswerStall != nil:
		l.answerStall(req.ID, req.AnswerStall)
	case req.Usage != nil:
		l.usage(req.ID, req.Usage)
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
		f := &follower{push: l.push}
		ctx = context.WithValue(ctx, followKey{}, f)
		l.run(req.ID, func() (map[string]any, *httpError) {
			if wait := s.addresses.Take(l.address); wait > 0 {
				return nil, rateLimited(wait, "this client address")
			}
			return s.toolCall(ctx, req.Call)
		}, f.release)
	case req.WatchPeers != nil:
		l.watchPeers(req.ID, req.WatchPeers)
	case req.WatchTasks != nil:
		l.watchTasks(req.ID, req.WatchTasks)
	case req.Data != nil:
		l.data(req.ID, req.Data)
	default:
		l.send(linkAnswer{req.ID, http.StatusBadRequest, errorBody("Expected one of hook, call, data, recentProjects, openProject, launcher, launchFailed, watchPeers, watchTasks, watchMeetings, watchEvents, phoneState, limits, eventState, snooze, primaryPhone, callAction, interrupt, watchChat, chatHistory, requestState, accept, watchTurns, watchApprovals, approve, watchStalls, answerStall, usage, relays, paired, tools and beat")})
	}
	return nil
}

// UsageQuery asks what the work cost and how long it took: of all projects when
// it is empty, of one project by day, of tasks, or of one turn.
type UsageQuery struct {
	Project *string  `json:"project"`
	Tasks   []string `json:"tasks"`
	Turn    string   `json:"turn"`
}

// UsageFunc answers a UsageQuery.
type UsageFunc func(UsageQuery) (map[string]any, error)

func (s *Server) SetUsage(fn UsageFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = fn
}

func (l *Link) usage(id int64, raw json.RawMessage) {
	l.s.mu.RLock()
	fn := l.s.usage
	l.s.mu.RUnlock()
	var q UsageQuery
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	switch {
	case fn == nil:
		l.push(linkAnswer{id, 501, errorBody("Usage unavailable")})
	case !bytes.HasPrefix(raw, []byte("{")) || strict.Decode(&q) != nil || len(q.Tasks) > 100:
		l.push(linkAnswer{id, 400, errorBody("usage expects an object with project, tasks (at most 100) or turn, or an empty one")})
	default:
		l.run(id, func() (map[string]any, *httpError) {
			body, err := fn(q)
			if err != nil {
				return nil, &httpError{status: http.StatusInternalServerError, message: "Could not read the usage"}
			}
			return body, nil
		})
	}
}

func (l *Link) paired(id int64, raw json.RawMessage) {
	var hash string
	if json.Unmarshal(raw, &hash) != nil || len(hash) != 64 {
		l.push(linkAnswer{id, 400, errorBody("Expected a SHA-256 digest")})
		return
	}
	if _, err := hex.DecodeString(hash); err != nil {
		l.push(linkAnswer{id, 400, errorBody("Expected a SHA-256 digest")})
		return
	}
	if l.s.opts.Paired == nil {
		l.push(linkAnswer{id, 501, errorBody("Pairing unavailable")})
		return
	}
	l.s.opts.Paired(hash)
	l.push(linkAnswer{id, 200, map[string]bool{"ok": true}})
}

func (l *Link) subscribe(id int64, raw json.RawMessage, delta string, fn WatchFunc, stop *func()) {
	var params map[string]json.RawMessage
	switch {
	case fn == nil:
		l.push(linkAnswer{id, 501, errorBody("Subscription unavailable")})
	case *stop != nil:
		l.push(linkAnswer{id, 400, errorBody("Already watching on this link")})
	case json.Unmarshal(raw, &params) != nil || params == nil || len(params) != 0:
		l.push(linkAnswer{id, 400, errorBody("Expected an empty object")})
	default:
		w := l.watch(id, delta)
		end, err := fn(&w)
		*stop = l.watching(id, end, err)
	}
}

func (l *Link) approve(id int64, raw json.RawMessage) {
	var req struct {
		Approval string            `json:"approval"`
		Allow    *bool             `json:"allow"`
		Message  string            `json:"message"`
		Answers  map[string]string `json:"answers"`
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if strict.Decode(&req) != nil || req.Approval == "" || req.Allow == nil {
		l.push(linkAnswer{id, 400, errorBody("Invalid approval answer")})
		return
	}
	l.s.mu.RLock()
	fn := l.s.approve
	l.s.mu.RUnlock()
	if fn == nil {
		l.push(linkAnswer{id, 501, errorBody("Approval unavailable")})
		return
	}
	status, body := fn(l.events != nil, req.Approval, *req.Allow, req.Message, req.Answers)
	l.push(linkAnswer{id, status, body})
}

func (l *Link) answerStall(id int64, raw json.RawMessage) {
	var req struct {
		Stall  string `json:"stall"`
		Action string `json:"action"`
		Client string `json:"client"`
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if strict.Decode(&req) != nil || req.Stall == "" || req.Action == "" {
		l.push(linkAnswer{id, 400, errorBody("Invalid stall answer")})
		return
	}
	l.s.mu.RLock()
	fn := l.s.answerStall
	l.s.mu.RUnlock()
	if fn == nil {
		l.push(linkAnswer{id, 501, errorBody("Stalls unavailable")})
		return
	}
	status, body := fn(l.events != nil, req.Stall, req.Action, req.Client)
	l.push(linkAnswer{id, status, body})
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
		IDs     []string `json:"ids"`
		Clients []string `json:"clients"`
	}
	switch {
	case watch == nil:
		l.push(linkAnswer{id, http.StatusNotImplemented, errorBody("Peer discovery unavailable")})
	case l.stopPeers != nil:
		l.push(linkAnswer{id, http.StatusBadRequest, errorBody("Already watching peers on this link")})
	case s.opts.Contract.Tool("peers").ValidateArgs(raw) != nil || json.Unmarshal(raw, &params) != nil:
		l.push(linkAnswer{id, http.StatusBadRequest, errorBody("watchPeers expects an object with optional peers ids and clients")})
	default:
		stop, err := watch(&PeerWatch{Watch: l.watch(id, "peerDelta"), IDs: params.IDs, Clients: params.Clients})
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
	if l.launcher != nil {
		l.launcher.Close()
	}
	if l.stopPeers != nil {
		l.stopPeers()
	}
	if l.stopTasks != nil {
		l.stopTasks()
	}
	if l.stopMeetings != nil {
		l.stopMeetings()
	}
	if l.events != nil {
		l.events.Close()
	}
	if l.stopChat != nil {
		l.stopChat()
	}
	if l.stopTurns != nil {
		l.stopTurns()
	}
	if l.stopApprovals != nil {
		l.stopApprovals()
	}
	if l.stopStalls != nil {
		l.stopStalls()
	}
	l.requests.Wait()
	l.s.opts.Modules.Leave(l.watcher)
	l.s.opts.LinkClosed(l.id)
}

// CallLater runs a tool call that a device left at the relay and returns the
// status and body of its answer. Its answer is final, so it waits where the
// rate limits would refuse it. When ctx ends first, the status is 0.
func (s *Server) CallLater(ctx context.Context, address string, call json.RawMessage) (int, any) {
	for {
		var body map[string]any
		var e *httpError
		if wait := s.addresses.Take(address); wait > 0 {
			e = rateLimited(wait, "this client address")
		} else {
			body, e = s.toolCall(ctx, call)
		}
		if e == nil {
			s.leftBehind(call)
			return http.StatusOK, body
		}
		if e.status != http.StatusTooManyRequests {
			s.leftBehind(call)
			return e.status, errorBody(e.message)
		}
		wait, _ := strconv.Atoi(e.headers["Retry-After"])
		select {
		case <-time.After(time.Duration(wait) * time.Second):
		case <-ctx.Done():
			return 0, nil
		}
	}
}

// leftBehind: a tool call brings its session back online. The device that left
// this one may be gone, so without a link the session has the time that the end
// of a link leaves it.
func (s *Server) leftBehind(call json.RawMessage) {
	var req struct {
		Caller json.RawMessage `json:"caller"`
	}
	if s.opts.LeftBehind == nil || s.opts.SessionOf == nil || json.Unmarshal(call, &req) != nil {
		return
	}
	caller := s.parseCaller(req.Caller)
	if caller == nil || slices.Contains(s.opts.Contract.Hook.Clients, caller.Client) {
		return
	}
	session := s.opts.SessionOf(caller)
	if session != "" {
		s.opts.LeftBehind(session)
	}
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
	computer := ""
	// A browser does not know the name of its computer: this host's, when the browser is on it.
	if ip := net.ParseIP(remoteIP(r)); ip != nil && ip.IsLoopback() {
		computer = config.ComputerName()
	}
	link.Greet(computer)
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
