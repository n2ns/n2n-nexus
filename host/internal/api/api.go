// Package api is the host's HTTP server: GET /health, GET /api/tools,
// POST /api/pairing, POST /api/pair, POST /api/tools/call, POST /api/hook and the WebSocket
// GET /api/link that carries the same requests (link.go), behind the
// Host / browser-origin guard, the body limit and the rate limits. Tools and
// the hook handler are registered by the core and agents packages.
package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nexus/contract"
	"nexus/host/internal/attachments"
	"nexus/host/internal/clock"
	"nexus/host/internal/modules"
	"nexus/host/internal/protocol"
	"nexus/host/internal/testhooks"
)

// An adapter can miss a host restart between calls. Tie its list to the
// embedded contract, even across builds with the same version string.
var toolsRevision = fmt.Sprintf("%x", sha256.Sum256(contract.ToolsJSON))

// MaxBodyBytes is the request body limit (contract/errors.json).
const MaxBodyBytes = 16 << 20

// AddressLimitFactor: instance ids are self-declared, so every request is also
// counted per client address at this multiple of the per-instance limit.
const AddressLimitFactor = 5

// UnknownInstance is the actor recorded for tool calls that name no instance.
const UnknownInstance = "unknown"

// Caller is who calls a tool, as the MCP adapter read it from the request _meta;
// a direct client, which calls the host itself, names its own session.
type Caller struct {
	Client    string `json:"client"`
	ToolUseID string `json:"toolUseId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	// ThreadID is the Codex thread making the call: the session's own, or a sub-agent's.
	ThreadID string `json:"threadId,omitempty"`
	// RootSessionID is the root Antigravity conversation of the calling
	// sub-conversation (a sub-agent); "" for a conversation of its own.
	RootSessionID string `json:"rootSessionId,omitempty"`
	// ClientPIDs are the processes above the pi adapter, nearest first: pi
	// starts it through npx and a shell, so one of them is the pi process
	// (Client "pi"). Machine is where they run: process IDs are per machine.
	ClientPIDs []int          `json:"clientPids,omitempty"`
	Machine    *CallerMachine `json:"machine,omitempty"`
}

// CallerMachine is the machine of a pi caller, as its hooks report it in input.machine.
type CallerMachine struct {
	Hostname    string `json:"hostname"`
	Platform    string `json:"platform"`
	Environment string `json:"environment"`
}

// maxCallerPIDs is the most ancestor processes a pi caller may name (contract/hook.json).
const maxCallerPIDs = 16

// Call is one tool call.
type Call struct {
	Ctx context.Context
	// InstanceID is the calling adapter's instance, or "" when the request named none.
	InstanceID string
	// Caller is set only when the request carried a well-formed caller.
	Caller *Caller
	// Session is the conversation Options.SessionOf found for Caller, "" when
	// none was found (or SessionOf is not set).
	Session string
	// Confirm: the calling program confirms that it has the answer (contract/hook.json, schemas.toolCall).
	Confirm bool
	// Args passed the tool's input schema; handlers decode them into their own struct.
	Args json.RawMessage
}

// Tool decodes the (already schema-validated) arguments over defaults, which
// carries the defaults the JSON Schema declares but does not apply.
func Tool[A any](defaults A, fn func(c Call, args A) (any, error)) ToolFunc {
	return func(c Call) (any, error) {
		args := defaults
		if err := json.Unmarshal(c.Args, &args); err != nil {
			return nil, Errorf("Invalid arguments: %v", err)
		}
		return fn(c, args)
	}
}

// Actor is the instance to record in events: InstanceID, or "unknown".
func (c Call) Actor() string {
	if c.InstanceID == "" {
		return UnknownInstance
	}
	return c.InstanceID
}

// Platforms maps each platform a session's hooks may report to how it is shown.
var Platforms = map[string]string{"darwin": "macOS", "linux": "Linux", "wsl": "WSL", "win32": "Windows"}

// Identity is who a chat or meeting tool call acts as: the conversation when
// its hooks made it known, else the adapter instance.
type Identity struct {
	// Kind is IdentitySession or IdentityInstance.
	Kind string
	// ID is the session key (claude:<id> / codex:<id> / pi:<id>) or the instance id.
	ID string
	// Name is the session's name; "" for an instance.
	Name string
	// Instance is the calling adapter's instance (Call.Actor()), kept for events.
	Instance string
	// Subagent: the call comes from a sub-agent of the session, not the conversation itself.
	Subagent bool
	// UserClient is a direct application through which the user answers sessions.
	UserClient bool
}

// Identity kinds.
const (
	IdentitySession  = "session"
	IdentityInstance = "instance"
)

// IdentityResolver resolves the identity of a call. It uses the database and
// must be called outside any store transaction (the store has one connection).
// It returns a ToolError when the call names a conversation that cannot be
// resolved although its instance has resolved one before: falling back to the
// instance would share the instance's cursors with its other conversations.
type IdentityResolver interface {
	Identity(c Call) (Identity, error)
}

// MarkRead runs mark, which moves the read cursor of the caller in a context
// ("meeting" or "global") past what the answer to its call brings.
type MarkRead func(tx *sql.Tx, contextType, contextID string, mark func() error) error

// Confirmer lets a program confirm the answer to a chat or meeting tool (Call.Confirm).
type Confirmer interface {
	// Confirming runs tx, which makes one store transaction and marks at most once, and returns
	// the dispatchId that the answer then has, "" for none. Until it is confirmed the marks can be undone.
	Confirming(c Call, id Identity, tx func(MarkRead) error) (string, error)
}

// MeetingNotifier tells the conversations about meeting changes. Call it after
// the change is committed, outside any store transaction.
type MeetingNotifier interface {
	// MeetingUpdated: the meeting has new messages; its active members are woken.
	MeetingUpdated(meetingID string)
	// MeetingClosed: the meeting ended; each member but byID (who ended it) gets one notice that needs no reply.
	MeetingClosed(meetingID, byID string)
	// MeetingNotice gives each of the sessions to one notice from the meeting;
	// active members are woken with it, others see it at their next hook.
	// data says what text is about; its MeetingID is filled in.
	MeetingNotice(meetingID string, to []string, text string, data NoticeData)
}

// SessionNotifier tells a conversation something from the host that needs no
// reply and wakes it. Call it after the change is committed, outside any store
// transaction. A conversation that is not known any more is left out.
type SessionNotifier interface {
	SessionNotice(sessionID, text string, data NoticeData)
}

// NoticeData is what a notice is about, as data beside its text for a model
// (contract/hook.json, schemas.wakeOutput). What does not apply is empty.
type NoticeData struct {
	// Type is one of the Notice constants, "" for a notice from before the data was kept.
	Type       string `json:"type"`
	TaskID     string `json:"taskId,omitempty"`
	DispatchID string `json:"dispatchId,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	MeetingID  string `json:"meetingId,omitempty"`
	// Draft is the number of the draft in the meeting, which the tool stance takes as messageId.
	Draft  int64  `json:"draft,omitempty"`
	Stance string `json:"stance,omitempty"`
	// Session is the session the notice is about, Name its name then; Offline: it was offline then.
	Session string `json:"session,omitempty"`
	Name    string `json:"name,omitempty"`
	Offline bool   `json:"offline"`
	// EventID is the event of the user that the notice is about, State what has become of it.
	EventID string `json:"eventId,omitempty"`
	State   string `json:"state,omitempty"`
	// Quiet: the notice never wakes the recipient.
	Quiet bool `json:"quiet,omitempty"`
}

const (
	// NoticeSessionDone: a session finished its turn, or went offline (Offline), as asked for with notifyWhenIdle.
	NoticeSessionDone = "sessionDone"
	// NoticeTaskNotAccepted: a session has not accepted a task in time.
	NoticeTaskNotAccepted = "taskNotAccepted"
	// NoticeMessageExpired: a message expired before its recipient, the session, read it.
	NoticeMessageExpired = "messageExpired"
	// NoticeTaskCancelled: the session cancelled the task as its owner or on behalf of the user.
	NoticeTaskCancelled = "taskCancelled"
	// NoticeTaskReassigned: the session, which assigned the task to the recipient, gave it to another one.
	NoticeTaskReassigned = "taskReassigned"
	// NoticeTaskExpired: a task that the session assigned to the recipient passed its deadline (ttl).
	NoticeTaskExpired = "taskExpired"
	// NoticeStall: the host asks a silent session for a sign of life, says that a command of it was stopped,
	// or asks whether what it left running belongs to the work the user wants a call for.
	NoticeStall = "stall"
	// NoticeQuestion: the host asks whether what the user said settles the session's question.
	NoticeQuestion = "question"
	// NoticeCallResult: what has become of a question or of the end of the work that the user is called for.
	NoticeCallResult   = "callResult"
	NoticeMeetingEnded = "meetingEnded"
	// NoticeStanceNeeded: a draft waits for the stance of the recipient.
	NoticeStanceNeeded = "stanceNeeded"
	// NoticeStanceMissing: a draft of the recipient still waits for the stances of others.
	NoticeStanceMissing = "stanceMissing"
	// NoticeStanceTaken: the session took a stance on a draft of the recipient.
	NoticeStanceTaken = "stanceTaken"
)

// Cleaner removes the old rows of the conversations (internal/agents) for
// the host's cleanup; with dryRun it only reports what it would remove.
type Cleaner interface {
	Cleanup(ctx context.Context, dryRun bool) (Cleanup, error)
}

// Cleanup is what a cleanup of the conversations removed or would remove.
type Cleanup struct {
	// MessagesExpired: unread direct messages past their expiry, marked expired.
	MessagesExpired, Messages, Notices, ToolUseBindings, Instances int64
	Sessions                                                       []CleanedSession
}

// CleanedSession is a session a cleanup removed or would remove.
type CleanedSession struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OnlineSession is one session returned by GET /api/sessions.
type OnlineSession struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Client string `json:"client"`
}

// ToolFunc handles a tool; the result must satisfy the tool's output schema.
type ToolFunc func(c Call) (any, error)

// HookFunc handles one client hook event; it returns the hook's output or nil.
// ctx ends when the client goes away or the host shuts down.
type HookFunc func(ctx context.Context, client string, input map[string]any) (map[string]any, error)

// ToolError is a failure the caller caused (its message with Status, 400 when that is 0).
type ToolError struct {
	Message string
	Status  int
}

// Gone returns the ToolError of a call for a conversation that is not known (410).
func Gone(message string) error { return &ToolError{Message: message, Status: http.StatusGone} }

func (e *ToolError) Error() string { return e.Message }

// Errorf returns a ToolError.
func Errorf(format string, args ...any) error {
	return &ToolError{Message: fmt.Sprintf(format, args...)}
}

// Options configure a Server. Pairing handlers are optional.
type Options struct {
	Version      string
	HostID       string
	Contract     *protocol.Contract
	Clock        clock.Clock
	AllowedHosts []string
	RateLimit    float64
	RateBurst    float64
	Logger       *log.Logger
	// Health adds the computer identity and session count to GET /health.
	Health func() map[string]any
	// Sessions lists the online sessions for GET /api/sessions (read-only).
	Sessions func() ([]OnlineSession, error)
	// SessionOf names the conversation a caller belongs to, "" when it cannot be
	// identified; tool calls are then limited per conversation instead of per instance.
	SessionOf func(c *Caller) string
	// LinkClosed is told that a link has ended (Frame.Link), with all its requests.
	LinkClosed func(link int64)
	// Modules keeps the data of modules, reached on a link.
	Modules     *modules.Data
	Attachments *attachments.Store

	// Relays lists the paired addresses in pairing order. Paired acknowledges
	// that a device saved the pairing, by the SHA-256 of its token.
	Relays func() []string
	Paired func(tokenHash string)
	// Pairing issues a device pairing on the local computer. Redeem exchanges
	// a short code. Both return the HTTP status and response body.
	Pairing func(context.Context) (int, any)
	Redeem  func(code string) (int, any)
	LAN     bool
	// LeftBehind follows a delayed call by a device that may have disconnected.
	LeftBehind func(sessionID string)
}

// Server routes requests to the registered tools and hook handler.
type Server struct {
	projects       ProjectService
	opts           Options
	mu             sync.RWMutex
	tools          map[string]ToolFunc
	hook           HookFunc
	watchPeers     PeerWatchFunc
	watchTasks     TaskWatchFunc
	watchMeetings  WatchFunc
	watchChat      ChatWatchFunc
	chatHistory    ChatHistoryFunc
	requestState   RequestStateFunc
	watchEvents    EventWatchFunc
	interrupt      func(bool, string) (int, any)
	watchTurns     WatchFunc
	watchApprovals WatchFunc
	watchStalls    WatchFunc
	answerStall    AnswerStallFunc
	usage          UsageFunc
	approve        ApproveFunc
	instances      *RateLimiter
	addresses      *RateLimiter
	hooks          *RateLimiter
	// hookAddresses bounds hooks per client address apart from tool calls (many sessions from one address).
	hookAddresses *RateLimiter
	allowed       map[string]bool
	// links are the open links; closeLinks ends them.
	links      sync.WaitGroup
	linksCtx   context.Context
	closeLinks context.CancelFunc
	lastLink   atomic.Int64
}

// DefaultAllowedHosts may address the host besides IP literals.
var DefaultAllowedHosts = []string{"localhost", "host.docker.internal"}

// New returns a server with no tools registered.
func New(opts Options) *Server {
	allowed := map[string]bool{}
	for _, h := range append(append([]string{}, DefaultAllowedHosts...), opts.AllowedHosts...) {
		allowed[strings.ToLower(strings.TrimSpace(h))] = true
	}
	now := opts.Clock.Now
	linksCtx, closeLinks := context.WithCancel(context.Background())
	return &Server{
		linksCtx:      linksCtx,
		closeLinks:    closeLinks,
		opts:          opts,
		tools:         map[string]ToolFunc{},
		instances:     NewRateLimiter(opts.RateLimit, opts.RateBurst, now),
		addresses:     NewRateLimiter(opts.RateLimit*AddressLimitFactor, opts.RateBurst*AddressLimitFactor, now),
		hooks:         NewRateLimiter(opts.RateLimit, opts.RateBurst, now),
		hookAddresses: NewRateLimiter(opts.RateLimit*AddressLimitFactor, opts.RateBurst*AddressLimitFactor, now),
		allowed:       allowed,
	}
}

// Register adds a tool handler; the tool must exist in the contract.
func (s *Server) Register(name string, fn ToolFunc) {
	if s.opts.Contract.Tool(name) == nil {
		panic("api: tool not in contract: " + name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[name] = fn
}

// SetHook sets the hook handler.
func (s *Server) SetHook(fn HookFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = fn
}

// Missing lists contract tools without a handler; a complete host returns none.
func (s *Server) Missing() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var missing []string
	for _, t := range s.opts.Contract.Tools {
		if s.tools[t.Name] == nil {
			missing = append(missing, t.Name)
		}
	}
	return missing
}

type httpError struct {
	status  int
	message string
	headers map[string]string
}

func (e *httpError) Error() string { return e.message }

func writeJSON(w http.ResponseWriter, status int, body any, headers map[string]string) {
	raw, _ := json.Marshal(body)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	if status == http.StatusRequestEntityTooLarge || headers["Connection"] == "close" {
		w.Header().Set("Connection", "close")
	}
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeError(w http.ResponseWriter, e *httpError) {
	writeJSON(w, e.status, map[string]any{"ok": false, "error": e.message}, e.headers)
}

// writeCloseError answers with e and closes the connection so net/http does not
// drain an unread request body without a read deadline before writing the reply.
func writeCloseError(w http.ResponseWriter, e *httpError) {
	w.Header().Set("Connection", "close")
	writeError(w, e)
}

func rateLimited(wait int, scope string) *httpError {
	return &httpError{http.StatusTooManyRequests, fmt.Sprintf("Rate limit exceeded for %s; retry after %ds.", scope, wait),
		map[string]string{"Retry-After": strconv.Itoa(wait)}}
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if e := s.guard(r); e != nil {
		writeCloseError(w, e)
		return
	}
	// The client chose one host, and this one has got the address where it was.
	if id := r.Header.Get("X-Nexus-Host"); id != "" && id != s.opts.HostID {
		writeCloseError(w, &httpError{status: http.StatusMisdirectedRequest, message: "This is another n2n-nexus-host. Nothing was done."})
		return
	}
	path := r.URL.Path
	if testhooks.Enabled && path == "/test/clock" {
		testhooks.Handler(s.opts.Clock).ServeHTTP(w, r)
		return
	}
	if testhooks.Enabled && path == "/test/shutdown" {
		testhooks.ShutdownHandler().ServeHTTP(w, r)
		return
	}
	// Health and the tool list stay reachable so adapters can tell "busy" from "down";
	// hooks have their own per-session budget (serveHook).
	exempt := (r.Method == http.MethodGet && (path == "/health" || path == "/api/tools" || path == "/api/sessions")) ||
		(r.Method == http.MethodPost && path == "/api/hook")
	if !exempt && path != linkPath { // each call on a link is counted (serveLink)
		if wait := s.addresses.Take("address:" + remoteIP(r)); wait > 0 {
			writeCloseError(w, rateLimited(wait, "this client address"))
			return
		}
	}
	// A GET with a body: nobody reads it, so the connection cannot be used again.
	if r.Method == http.MethodGet && path != linkPath && (r.ContentLength != 0 || len(r.TransferEncoding) > 0) {
		w.Header().Set("Connection", "close")
	}
	switch {
	case r.Method == http.MethodGet && path == "/health":
		body := map[string]any{}
		maps.Copy(body, s.opts.Health())
		maps.Copy(body, map[string]any{"ok": true, "service": "n2n-nexus", "version": s.opts.Version, "contractVersion": s.opts.Contract.Version})
		writeJSON(w, 200, body, nil)
	case r.Method == http.MethodPost && (path == "/api/pairing" || path == "/api/pair"):
		s.servePair(w, r)
	case r.Method == http.MethodGet && path == "/api/tools":
		writeJSON(w, 200, s.toolList(), map[string]string{"X-Nexus-Tools": toolsRevision})
	case r.Method == http.MethodGet && path == "/api/sessions":
		list, err := s.opts.Sessions()
		if err != nil {
			writeCloseError(w, &httpError{status: http.StatusInternalServerError, message: err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"sessions": list}, nil)
	case r.Method == http.MethodPost && path == uploadPath:
		s.serveUpload(w, r)
	case r.Method == http.MethodPost && path == "/api/tools/call":
		if revision := r.Header.Get("X-Nexus-Tools"); revision != "" && revision != toolsRevision {
			writeCloseError(w, &httpError{status: http.StatusPreconditionFailed, message: "Tool definitions changed. Refresh the tool list and try again. The tool was not run."})
			return
		}
		s.serveToolCall(w, r)
	case r.Method == http.MethodPost && path == "/api/hook":
		s.serveHook(w, r)
	case r.Method == http.MethodGet && path == linkPath:
		s.serveLink(w, r)
	default:
		writeCloseError(w, &httpError{status: http.StatusNotFound, message: fmt.Sprintf("Not found: %s %s", r.Method, path)})
	}
}

// Pairing issues a device credential, so only a local program may ask for
// it. A phone on the LAN can only exchange a short code.
func (s *Server) servePair(w http.ResponseWriter, r *http.Request) {
	issue := r.URL.Path == "/api/pairing"
	if !net.ParseIP(remoteIP(r)).IsLoopback() && (issue || !s.opts.LAN) {
		writeCloseError(w, &httpError{status: http.StatusForbidden, message: "Local requests only"})
		return
	}
	body, e := readBody(w, r)
	if e != nil {
		writeError(w, e)
		return
	}
	if issue {
		if s.opts.Pairing == nil {
			writeError(w, &httpError{status: http.StatusNotImplemented, message: "Pairing unavailable"})
			return
		}
		status, answer := s.opts.Pairing(r.Context())
		writeJSON(w, status, answer, nil)
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.Code) != 6 || strings.Trim(req.Code, "0123456789") != "" {
		writeError(w, &httpError{status: http.StatusBadRequest, message: "Expected a six-digit code"})
		return
	}
	if s.opts.Redeem == nil {
		writeError(w, &httpError{status: http.StatusNotImplemented, message: "Pairing unavailable"})
		return
	}
	status, answer := s.opts.Redeem(req.Code)
	writeJSON(w, status, answer, nil)
}

func (s *Server) toolList() map[string]any {
	defs := make([]map[string]any, 0, len(s.opts.Contract.Tools))
	for _, t := range s.opts.Contract.Tools {
		defs = append(defs, t.Definition())
	}
	return map[string]any{"tools": defs}
}

func (s *Server) serveToolCall(w http.ResponseWriter, r *http.Request) {
	body, e := readBody(w, r)
	if e == nil {
		var out map[string]any
		if out, e = s.toolCall(r.Context(), body); e == nil {
			writeJSON(w, 200, out, nil)
			return
		}
	}
	writeError(w, e)
}

// toolCall runs the tool call in body (contract/hook.json, schemas.toolCall) and returns the response body.
func (s *Server) toolCall(ctx context.Context, body []byte) (map[string]any, *httpError) {
	var req struct {
		Tool       string          `json:"tool"`
		Args       json.RawMessage `json:"args"`
		InstanceID any             `json:"instanceId"`
		Caller     json.RawMessage `json:"caller"`
		Confirm    any             `json:"confirm"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, &httpError{status: 400, message: "Request body must be a JSON object"}
	}
	if req.Tool == "" {
		return nil, &httpError{status: 400, message: "tool is required"}
	}
	tool := s.opts.Contract.Tool(req.Tool)
	s.mu.RLock()
	fn := s.tools[req.Tool]
	s.mu.RUnlock()
	if tool == nil || fn == nil {
		return nil, &httpError{status: 404, message: fmt.Sprintf("Unknown tool: '%s'", req.Tool)}
	}
	instance, _ := req.InstanceID.(string)
	confirm, _ := req.Confirm.(bool)
	caller := s.parseCaller(req.Caller)
	session := ""
	if caller != nil {
		session = s.opts.SessionOf(caller)
	}
	switch {
	case session != "":
		if wait := s.instances.Take("session:" + session); wait > 0 {
			return nil, rateLimited(wait, fmt.Sprintf("conversation '%s'", session))
		}
	case instance != "":
		if wait := s.instances.Take("instance:" + instance); wait > 0 {
			return nil, rateLimited(wait, fmt.Sprintf("instance '%s'", instance))
		}
	}
	args := req.Args
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	args, err := tool.StripArgs(args)
	if err != nil {
		return nil, &httpError{status: 400, message: fmt.Sprintf("Invalid arguments for %s: %s", req.Tool, err)}
	}
	if err := tool.ValidateArgs(args); err != nil {
		return nil, &httpError{status: 400, message: fmt.Sprintf("Invalid arguments for %s: %s", req.Tool, err)}
	}
	call := Call{Ctx: ctx, InstanceID: instance, Caller: caller, Session: session, Confirm: confirm, Args: args}
	result, err := fn(call)
	if err != nil {
		var te *ToolError
		if errors.As(err, &te) {
			status := te.Status
			if status == 0 {
				status = 400
			}
			return nil, &httpError{status: status, message: te.Message}
		}
		s.opts.Logger.Printf("tool %s failed: %v", req.Tool, err)
		return nil, &httpError{status: 500, message: err.Error()}
	}
	raw, err := json.Marshal(result)
	if err == nil {
		err = tool.ValidateResult(raw)
	}
	if err != nil {
		// A host defect, not the caller's fault.
		s.opts.Logger.Printf("result of %s does not match its contract: %v", req.Tool, err)
		return nil, &httpError{status: 500, message: fmt.Sprintf("Result of %s does not match its contract: %v", req.Tool, err)}
	}
	return map[string]any{"ok": true, "result": json.RawMessage(raw)}, nil
}

func (s *Server) parseCaller(raw json.RawMessage) *Caller {
	if len(raw) == 0 {
		return nil
	}
	var c Caller
	if json.Unmarshal(raw, &c) != nil {
		return nil
	}
	switch {
	case c.Client == "claude" && c.ToolUseID != "":
		return &Caller{Client: "claude", ToolUseID: c.ToolUseID}
	case c.Client == "codex" && c.SessionID != "":
		return &Caller{Client: "codex", SessionID: c.SessionID, ThreadID: c.ThreadID}
	case c.Client == "antigravity" && c.SessionID != "":
		return &Caller{Client: "antigravity", SessionID: c.SessionID, RootSessionID: c.RootSessionID}
	case c.Client == "pi" && len(c.ClientPIDs) > 0 && len(c.ClientPIDs) <= maxCallerPIDs && c.Machine != nil && c.Machine.Hostname != "":
		for _, pid := range c.ClientPIDs {
			if pid <= 0 {
				return nil
			}
		}
		return &Caller{Client: "pi", ClientPIDs: c.ClientPIDs, Machine: c.Machine}
	case c.SessionID != "" && s.opts.Contract.Hook.DirectClient(c.Client):
		return &Caller{Client: c.Client, SessionID: c.SessionID}
	}
	// A malformed caller names no session: direct-message tools then refuse, every other tool ignores it.
	return nil
}

func (s *Server) serveHook(w http.ResponseWriter, r *http.Request) {
	// Hooks are limited per conversation and per address, apart from tool calls: a busy session cannot starve the others.
	if wait := s.hookAddresses.Take("address:" + remoteIP(r)); wait > 0 {
		writeCloseError(w, rateLimited(wait, "this client address's hooks"))
		return
	}
	body, e := readBody(w, r)
	if e == nil {
		var out map[string]any
		if out, e = s.hookCall(r.Context(), body); e == nil {
			if r.Context().Err() == nil { // else the client went away (a background wait killed with its client)
				writeJSON(w, 200, out, nil)
			}
			return
		}
	}
	writeError(w, e)
}

// hookCall runs the hook event in body (contract/hook.json, schemas.hookRequest) and returns the response body.
func (s *Server) hookCall(ctx context.Context, body []byte) (map[string]any, *httpError) {
	var req struct {
		Client string         `json:"client"`
		Input  map[string]any `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Input == nil || !s.opts.Contract.Hook.ClientName(req.Client) {
		return nil, &httpError{status: 400, message: "Invalid hook request: expected {client: string, input: object}, the client starting with a lowercase letter, followed by up to 31 lowercase letters, digits and hyphens"}
	}
	if session, _ := req.Input["session_id"].(string); session != "" {
		if wait := s.hooks.Take("session:" + req.Client + ":" + session); wait > 0 {
			return nil, rateLimited(wait, "this session's hooks")
		}
	}
	s.mu.RLock()
	hook := s.hook
	s.mu.RUnlock()
	if hook == nil {
		return map[string]any{"output": nil}, nil
	}
	out, err := hook(ctx, req.Client, req.Input)
	if ctx.Err() != nil {
		return map[string]any{"output": nil}, nil // nobody reads it
	}
	if err != nil {
		var te *ToolError
		if errors.As(err, &te) {
			return nil, &httpError{status: 400, message: te.Message}
		}
		s.opts.Logger.Printf("hook %s failed: %v", req.Client, err)
		return nil, &httpError{status: 500, message: err.Error()}
	}
	var output any
	if out != nil {
		output = out
	}
	return map[string]any{"output": output}, nil
}

var bodyReadTimeout = 30 * time.Second

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, *httpError) {
	if r.ContentLength > MaxBodyBytes {
		return nil, &httpError{status: 413, message: fmt.Sprintf("Request body exceeds %d bytes", MaxBodyBytes)}
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(bodyReadTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, MaxBodyBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, &httpError{status: 413, message: fmt.Sprintf("Request body exceeds %d bytes", MaxBodyBytes)}
		}
		return nil, &httpError{status: 400, message: "Could not read the request body", headers: map[string]string{"Connection": "close"}}
	}
	_ = rc.SetReadDeadline(time.Time{})
	if len(body) == 0 {
		return []byte("{}"), nil
	}
	var probe any
	if json.Unmarshal(body, &probe) != nil {
		return nil, &httpError{status: 400, message: "Invalid JSON"}
	}
	if _, ok := probe.(map[string]any); !ok {
		return nil, &httpError{status: 400, message: "Request body must be a JSON object"}
	}
	return body, nil
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
