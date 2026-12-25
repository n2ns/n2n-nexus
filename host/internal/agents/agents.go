// Package agents implements the conversations: agent sessions created by the
// client hooks (POST /api/hook), the direct-message tools (peers, send, read,
// reply, listen, set_profile), the listening / background-wait state machine
// and their tables (store/migrations/0002_agents.sql).
//
// Agents is the coordinator of one host: it holds every piece of in-memory
// state (held listening Stops, background waits, automatic-turn counts, wake
// times) behind one mutex. Each hook and tool call runs under it, and so does
// every wait's check, which wake runs synchronously like the event emitter of
// the TypeScript daemon: whoever stores a message or notice delivers it to a
// waiting hook before releasing the lock.
package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/n2ns/n2n-nexus/host/internal/api"
	"github.com/n2ns/n2n-nexus/host/internal/clock"
	"github.com/n2ns/n2n-nexus/host/internal/protocol"
	"github.com/n2ns/n2n-nexus/host/internal/store"
)

// Options configure the agents.
type Options struct {
	Store    *store.Store
	Clock    clock.Clock
	Contract *protocol.Contract
	Logger   *log.Logger
	// ListenWait is how long a listening Stop hook and one background-wait round are held open.
	ListenWait time.Duration
	// MaxAutoTurns limits automatic turns between user prompts; 0 = no limit.
	MaxAutoTurns int
	// RetentionDays: read or expired direct messages, delivered notices,
	// sessions offline and adapter instances not seen are kept this long.
	RetentionDays int
}

// Agents is the conversation state of one host.
type Agents struct {
	o       Options
	storage conversationStore
	// One stale interval for subscribers' targets to reconnect after startup.
	started time.Time

	mu      sync.Mutex
	closed  bool
	closing chan struct{}
	// waiters are the held hooks per session, in the order they started: a
	// listening Stop hook (it delivers before any background wait) or background waits.
	waiters map[string][]*waiter
	// Before a Claude interrupt or failure: old inbox items alone must not restart the turn.
	interrupted map[string]*interruption
	// The current prompt of each Claude session, when provided.
	prompts map[string]string
	// Pending Claude approvals and their tool calls in the current batch.
	approvals map[string]approvalBatch
	// A dropped background connection may be a killed client or just a
	// network break. Any new activity cancels its shorter idle deadline.
	disconnected map[string]time.Time
	monitors     map[string]*sessionMonitor
	// A disconnected owner may resume only its own monitor. A nil entry
	// fences an ended session until a new offer; absent after host restart.
	monitorOwners map[string]*sessionMonitor
	// autoTurns: automatic turns per session since its user last prompted.
	autoTurns map[string]int
	// wokenAt: when a background wait last woke each session, to tell the woken turn's prompt from the user's.
	wokenAt map[string]wakeMark
	// dispatches: the last wake per session whose delivery the client has not reported yet
	// (WakeResult) and that no real hook event of the session has followed.
	dispatches map[string]*dispatch
	// toolAnnounced: per session, the unread messages that may wake it and that only tool
	// calls or a brief held Stop announced (markNone) since its last prompt or Stop; see stop.
	toolAnnounced map[string][]string
	// toolMeetings records the boundary before news announced only that way.
	toolMeetings map[string]map[string]int64
	// goingOffline: sessions that called go_offline; their next Stop ends them as SessionEnd does.
	goingOffline map[string]bool
	// inEvent is the session whose own hook event runs now: its background waits,
	// which an Antigravity event leaves open, deliver nothing meanwhile.
	inEvent string
}

// dispatch is one wake handed to a client (backgroundWait), kept so that a
// failed delivery can be undone: what the wake marked notified, and the wake
// time it replaced.
type dispatch struct {
	id         string
	messageIDs []string
	noticeIDs  []int64
	// members are the session's meeting notification states before this wake.
	members []memberState
	// counted: the wake counted an automatic turn.
	counted bool
	// prevWokenAt is the session's wokenAt before this wake (zero: none).
	prevWokenAt wakeMark
}

// A brief wake consuming the last automatic turn still owes its prompt
// the messages and notices it named. Later arrivals wait for the user.
type wakeMark struct {
	at         time.Time
	messageIDs []string
	noticeIDs  []int64
}

// waiter is one held hook request. Its functions run with Agents.mu held.
type waiter struct {
	session string
	// background: a background wait, else a listening Stop hook.
	background bool
	turnWait   bool
	superseded bool
	check      func()
	onTimeout  func()
	onAbort    func()
	finished   bool
	out        map[string]any
	done       chan struct{}
}

// New starts with offline profiles. Only fresh client activity establishes presence.
func New(o Options) (*Agents, error) {
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Logger == nil {
		o.Logger = log.Default()
	}
	return &Agents{
		o:             o,
		started:       o.Clock.Now(),
		storage:       conversationStore{store: o.Store, hook: &o.Contract.Hook},
		closing:       make(chan struct{}),
		waiters:       map[string][]*waiter{},
		interrupted:   map[string]*interruption{},
		prompts:       map[string]string{},
		approvals:     map[string]approvalBatch{},
		disconnected:  map[string]time.Time{},
		monitors:      map[string]*sessionMonitor{},
		monitorOwners: map[string]*sessionMonitor{},
		autoTurns:     map[string]int{},
		wokenAt:       map[string]wakeMark{},
		dispatches:    map[string]*dispatch{},
		toolAnnounced: map[string][]string{},
		toolMeetings:  map[string]map[string]int64{},
		goingOffline:  map[string]bool{},
	}, nil
}

// Register adds the direct-message tools and the hook handler to srv.
func (a *Agents) Register(srv *api.Server) {
	srv.Register("peers", a.locked(api.Tool(peersArgs{}, a.toolPeers)))
	srv.Register("send", a.locked(api.Tool(sendArgs{ExpectsReply: true}, a.toolSend)))
	srv.Register("read", a.locked(api.Tool(readArgs{Count: 10}, a.toolRead)))
	srv.Register("reply", a.locked(api.Tool(replyArgs{ExpectsReply: true}, a.toolReply)))
	srv.Register("broadcast", a.locked(api.Tool(broadcastArgs{}, a.toolBroadcast)))
	srv.Register("listen", a.locked(api.Tool(listenArgs{}, a.toolListen)))
	srv.Register("set_profile", a.locked(api.Tool(profileArgs{}, a.toolSetProfile)))
	srv.Register("go_offline", a.locked(api.Tool(goOfflineArgs{}, a.toolGoOffline)))
	srv.Register("assign_task", a.locked(api.Tool(assignTaskArgs{}, a.toolAssignTask)))
	srv.Register("report_task", a.locked(api.Tool(reportTaskArgs{}, a.toolReportTask)))
	srv.SetHook(a.Hook)
}

func (a *Agents) locked(fn api.ToolFunc) api.ToolFunc {
	return func(c api.Call) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return fn(c)
	}
}

// OnlineSessions counts the sessions that are not offline; an idle or working
// session without activity past the stale limit counts as offline, as the next
// hook would mark it.
func (a *Agents) OnlineSessions() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.o.Clock.Now()
	if err := a.expireMonitors(now); err != nil {
		return 0, err
	}
	where, args := a.sessionExpiry(now).Condition()
	var n int
	err := a.storage.db().QueryRowContext(bg, "SELECT COUNT(*) FROM session_runtime WHERE status != 'offline' AND NOT ("+where+")", args...).Scan(&n)
	return n, err
}

// Health is the agents' part of GET /health: {"sessions": {"online": n}}.
func (a *Agents) Health() map[string]any {
	n, err := a.OnlineSessions()
	if err != nil {
		a.o.Logger.Printf("health: count sessions: %v", err)
		return nil
	}
	return map[string]any{"sessions": map[string]any{"online": n}}
}

// Close ends every held wait (host shutting down); later waits end at once.
func (a *Agents) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.closed {
		a.closed = true
		for id := range a.monitors {
			a.forgetMonitor(id)
		}
		close(a.closing)
	}
}

// ---------------------------------------------------------------------------
// Waits
// ---------------------------------------------------------------------------

// wake runs the checks of every wait held for the sessions (mu held).
func (a *Agents) wake(ids ...string) {
	for _, id := range ids {
		for _, w := range append([]*waiter(nil), a.waiters[id]...) {
			if !w.finished {
				w.check()
			}
		}
	}
}

// backgroundWaits are the session's background waits in progress (mu held).
func (a *Agents) backgroundWaits(sessionID string) []*waiter {
	var out []*waiter
	for _, w := range a.waiters[sessionID] {
		if w.background {
			out = append(out, w)
		}
	}
	return out
}

// An unarmed prompt waiter can arrive before UserPromptSubmit or after
// Stop. It cannot deliver anything on its own and must not imply listening.
func (a *Agents) hasActiveWait(id string) bool {
	prior := a.interrupted[id]
	for _, w := range a.waiters[id] {
		if !w.turnWait || (prior != nil && prior.armed) {
			return true
		}
	}
	return false
}

// listeningStop: the session's listening Stop hook waits (mu held).
func (a *Agents) listeningStop(sessionID string) bool {
	return len(a.waiters[sessionID]) > len(a.backgroundWaits(sessionID))
}

// startWait registers w and runs its first check (mu held). ctx is the hook's
// request: a wait whose client is already gone ends without its first check,
// so nothing is marked delivered that nobody received.
func (a *Agents) startWait(ctx context.Context, w *waiter) {
	w.done = make(chan struct{})
	a.waiters[w.session] = append(a.waiters[w.session], w)
	if ctx.Err() != nil {
		w.onAbort()
		return
	}
	if a.closed {
		w.onTimeout()
		return
	}
	w.check()
}

// endWait records the output and unregisters w (mu held); it reports whether w was still waiting.
func (a *Agents) endWait(w *waiter, out map[string]any) bool {
	if w.finished {
		return false
	}
	w.finished = true
	w.out = out
	list := a.waiters[w.session]
	for i, x := range list {
		if x == w {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(a.waiters, w.session)
	} else {
		a.waiters[w.session] = list
	}
	close(w.done)
	return true
}

// await blocks (without mu) until w ends: delivered by a check, timed out, the
// client gone or the host closing.
func (a *Agents) await(ctx context.Context, w *waiter) map[string]any {
	timer := time.NewTimer(a.o.ListenWait)
	defer timer.Stop()
	var end func()
	select {
	case <-w.done:
	case <-timer.C:
		end = w.onTimeout
	case <-ctx.Done():
		end = func() {
			w.onAbort()
			// A clean timeout, a delivered wake and cancellation by a new turn
			// all finish elsewhere. Antigravity has no SessionEnd, and Codex
			// can lose it if the entire terminal process tree is closed.
			if !a.closed && w.background && !w.superseded && len(a.waiters[w.session]) == 0 &&
				(strings.HasPrefix(w.session, "codex:") || strings.HasPrefix(w.session, "antigravity:")) {
				a.disconnected[w.session] = a.o.Clock.Now().Add(time.Minute)
			}
		}
	case <-a.closing:
		end = w.onTimeout
	}
	if end != nil {
		a.mu.Lock()
		if !w.finished {
			end()
		}
		a.mu.Unlock()
	}
	<-w.done
	return w.out
}

func (a *Agents) logErr(what string, err error) {
	if err != nil {
		a.o.Logger.Printf("agents: %s: %v", what, err)
	}
}

// waitForMessages holds a listening Stop hook: until something not notified
// yet arrives (then the stop is blocked with it), the wait runs out, or the
// hook's client goes away (mu held).
func (a *Agents) waitForMessages(ctx context.Context, client, sessionID string) *waiter {
	w := &waiter{session: sessionID}
	finish := func(out map[string]any) { a.endWait(w, out) }
	stopWaiting := func() {
		if w.finished {
			return
		}
		a.logErr("listening stop", a.storage.setStatusIf(sessionID, "listening", "idle"))
		finish(nil)
		a.endTurnWait(sessionID)
		a.wake(sessionID) // a background wait takes over
	}
	w.onTimeout, w.onAbort = stopWaiting, stopWaiting
	w.check = func() {
		if w.finished {
			return
		}
		s, err := getSession(a.storage.db(), sessionID)
		if err != nil {
			a.logErr("listening stop", err)
			return
		}
		// SessionEnd (or listen off) during the wait: nobody will act on a block any more.
		// stopWaiting sets idle only while still listening, so SessionEnd stays offline.
		if s == nil || !s.Listening {
			stopWaiting()
			return
		}
		// Past the automatic-turn limit, direct messages wait for the user; meeting news still continues the session.
		b, err := a.gather(sessionID, false, !a.autoTurnAllowed(sessionID))
		if err != nil || !b.wakes() {
			a.logErr("listening stop", err)
			return
		}
		text, err := a.holdWith(client, sessionID, b, "new", markBrief)
		if err != nil {
			a.logErr("listening stop", err)
			return
		}
		a.logErr("listening stop", a.storage.setStatus(sessionID, "working"))
		a.monitorTurn(sessionID, true)
		finish(blockOutput(client, text))
	}
	a.startWait(ctx, w)
	return w
}

// backgroundWait (the BackgroundWait pseudo event): the session counts as
// listening, and the wait returns {wake, dispatchId} with what was not notified
// yet as soon as there is any (the client reports the delivery with a
// WakeResult naming dispatchId, see wakeResult), {timeout: true} when the wait runs out (the client asks
// again) and null when the session became active or the client went away.
// While a listening Stop hook waits, that hook delivers instead. It never
// delivers while the session is working: the wait starts alongside Stop, which
// announces what is unread at the end of the turn itself, and Stop wakes the
// wait again once the turn has ended (mu held).
func (a *Agents) backgroundWait(ctx context.Context, sessionID string, turnWait bool) *waiter {
	if turnWait {
		a.endTurnWait(sessionID)
	}
	w := &waiter{session: sessionID, background: true, turnWait: turnWait}
	finish := func(out map[string]any) {
		if !a.endWait(w, out) {
			return
		}
		// Nothing waits for the session any more: it stops counting as listening (even with listen on).
		_, woke := out["wake"]
		if !woke && !a.hasActiveWait(sessionID) {
			a.logErr("background wait", a.storage.setStatusIf(sessionID, "listening", "idle"))
		}
	}
	stopWaiting := func() { finish(nil) }
	w.onAbort = stopWaiting
	w.onTimeout = func() {
		if prior := a.interrupted[sessionID]; turnWait && (prior == nil || !prior.armed) && !a.listeningStop(sessionID) {
			s, err := getSession(a.storage.db(), sessionID)
			if err == nil && (s == nil || (s.HasRuntime && s.Status != "working" && s.StaleFrom != "working")) {
				stopWaiting()
				return
			}
		}
		finish(map[string]any{"timeout": true})
	}
	w.check = func() {
		if w.finished {
			return
		}
		s, err := getSession(a.storage.db(), sessionID)
		if err != nil {
			a.logErr("background wait", err)
			return
		}
		if s == nil {
			stopWaiting()
			return
		}
		if turnWait && !s.HasRuntime {
			return
		}
		if s.Status == "offline" {
			if s.StaleFrom == "" {
				// Ended (SessionEnd or go_offline): the client's waiter exits, Antigravity's too.
				finish(map[string]any{"offline": true})
			} else if !turnWait || s.StaleFrom != "working" {
				// A silent turn can still be interrupted: its standby wait stays.
				stopWaiting()
			}
			return
		}
		before := a.interrupted[sessionID]
		if turnWait && (before == nil || !before.armed) {
			return
		}
		if s.Status == "working" || a.listeningStop(sessionID) || a.inEvent == sessionID {
			return
		}
		if s.Status == "idle" {
			a.logErr("background wait", a.storage.setStatus(sessionID, "listening"))
		}
		// Past the automatic-turn limit, direct messages wait for the user; meeting news still wakes the session.
		capped := !a.autoTurnAllowed(sessionID)
		b, err := a.gather(sessionID, false, capped)
		if err != nil || !b.wakes() {
			a.logErr("background wait", err)
			return
		}
		d := &dispatch{id: newDispatchID(), prevWokenAt: a.wokenAt[sessionID], counted: b.counts()}
		text, members, err := a.wakeWith(s.Client, sessionID, b)
		if err != nil {
			a.logErr("background wait", err)
			return
		}
		d.members = members
		for _, m := range b.messages {
			d.messageIDs = append(d.messageIDs, m.ID)
		}
		for _, n := range b.notices {
			d.noticeIDs = append(d.noticeIDs, n.ID)
		}
		a.dispatches[sessionID] = d
		a.logErr("background wait", a.storage.setStatus(sessionID, "working"))
		wake := wakeMark{at: a.o.Clock.Now()}
		if briefClient(s.Client) && d.counted && !a.autoTurnAllowed(sessionID) {
			wake.messageIDs, wake.noticeIDs = d.messageIDs, d.noticeIDs
		}
		a.wokenAt[sessionID] = wake
		finish(map[string]any{"wake": text, "dispatchId": d.id})
	}
	a.startWait(ctx, w)
	return w
}

func newDispatchID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

// wakeResult (the WakeResult pseudo event): the client reports whether it
// delivered the wake dispatchID. A failed delivery of the session's pending
// wake is undone: its messages and notices count as not notified again, the
// session leaves working (listening while another wait holds it, else idle),
// and the automatic turn and wake time it counted are taken back; any wait
// still held is woken to deliver it again; the failure is logged (host.log).
// A success, an unknown id or a wake that a real hook event of the session
// already followed changes nothing (mu held).
func (a *Agents) wakeResult(sessionID, dispatchID string, ok bool) error {
	d := a.dispatches[sessionID]
	if d == nil || dispatchID == "" || d.id != dispatchID {
		return nil
	}
	delete(a.dispatches, sessionID)
	if ok {
		return nil
	}
	a.o.Logger.Printf("agents: wake %s of %s was not delivered (the client reported the wake failed): its %d message(s) and %d notice(s) count as not announced and are delivered again", dispatchID, sessionID, len(d.messageIDs), len(d.noticeIDs))
	if err := a.storage.unmarkNotified(sessionID, d.messageIDs, d.noticeIDs); err != nil {
		return err
	}
	if err := a.restoreMembers(sessionID, d.members); err != nil {
		return err
	}
	if d.counted {
		if n := a.autoTurns[sessionID] - 1; n > 0 {
			a.autoTurns[sessionID] = n
		} else {
			delete(a.autoTurns, sessionID)
		}
	}
	if d.prevWokenAt.at.IsZero() {
		delete(a.wokenAt, sessionID)
	} else {
		a.wokenAt[sessionID] = d.prevWokenAt
	}
	status := "idle"
	if a.hasActiveWait(sessionID) {
		status = "listening"
	}
	if err := a.storage.setStatusIf(sessionID, "working", status); err != nil {
		return err
	}
	// A restored unread message may have expired while the client was trying
	// to deliver it. A waiter already on this session can run immediately.
	senders, _, err := a.storage.expireMessages(a.o.Clock.Now())
	if err != nil {
		return err
	}
	a.wake(append(senders, sessionID)...)
	return nil
}

func (a *Agents) endTurnWait(id string) {
	for _, w := range a.backgroundWaits(id) {
		if w.turnWait {
			w.onAbort()
		}
	}
}

// cancelBackgroundWaits: the session became active again; its background waits
// end and the client handles messages itself (mu held).
func (a *Agents) cancelBackgroundWaits(sessionID string, keepTurn bool) {
	for _, w := range a.backgroundWaits(sessionID) {
		if !keepTurn || !w.turnWait {
			w.onAbort()
		}
	}
}

// ---------------------------------------------------------------------------
// Automatic turns
// ---------------------------------------------------------------------------

func (a *Agents) autoTurnAllowed(sessionID string) bool {
	return a.o.MaxAutoTurns == 0 || a.autoTurns[sessionID] < a.o.MaxAutoTurns
}

// autoTurn counts an automatic turn for text (a notification that continues the session) and says so in it.
func (a *Agents) autoTurn(sessionID, text string) string {
	n := a.autoTurns[sessionID] + 1
	a.autoTurns[sessionID] = n
	if a.o.MaxAutoTurns == 0 {
		return text
	}
	return fmt.Sprintf("%s\n%s Automatic turn %d of %d since your user's last prompt; after turn %d, messages wait until your user prompts again.",
		text, a.o.Contract.Hook.Texts.NoticePrefix, n, a.o.MaxAutoTurns, a.o.MaxAutoTurns)
}

// userPrompted: a prompt resets the count, unless it starts the turn a wake
// just began; in that case return the wake.
func (a *Agents) userPrompted(sessionID string, now time.Time) (bool, wakeMark) {
	wake, ok := a.wokenAt[sessionID]
	delete(a.wokenAt, sessionID)
	if !ok || now.Sub(wake.at) > ms(a.o.Contract.Hook.Timing.WakePromptWindowMs) {
		delete(a.autoTurns, sessionID)
		return false, wakeMark{}
	}
	return true, wake
}

// introduce: the SessionStart introduction, who this session is and which other sessions are online now.
func (a *Agents) introduce(sessionID string) (string, error) {
	h := a.o.Contract.Hook
	self, err := getSession(a.storage.db(), sessionID)
	if err != nil {
		return "", err
	}
	online, err := a.storage.listPeers(sessionID)
	if err != nil {
		return "", err
	}
	lines := []string{fmt.Sprintf("%s This conversation is %s (%s) on n2n-nexus, where AI sessions can message each other.", h.Texts.NoticePrefix, self.Name, self.ID)}
	if n := len(online); n == 0 {
		lines = append(lines, "No other AI sessions are online.")
	} else {
		verb := "s are"
		if n == 1 {
			verb = " is"
		}
		lines = append(lines, fmt.Sprintf("%d other AI session%s online:", n, verb))
		for i, p := range online {
			if i == h.Limits.NotifyListLimit {
				break
			}
			line := fmt.Sprintf("- %s (%s), %s, %s", displayName(p.Name, p.machineName(), p.Title), p.ID, p.Client, p.Status)
			if p.Cwd != "" {
				line += ", " + p.Cwd
			}
			if p.Note != "" {
				line += ": " + p.Note
			}
			lines = append(lines, line)
		}
		if n > h.Limits.NotifyListLimit {
			lines = append(lines, fmt.Sprintf("- ...and %d more", n-h.Limits.NotifyListLimit))
		}
		lines = append(lines, h.Texts.StatusNote)
	}
	lines = append(lines, h.Texts.SessionStartClosing, h.Texts.CollaborationRules)
	return strings.Join(lines, "\n"), nil
}

// contextOutput is what a hook prints to add text to the conversation: Antigravity
// injects it as a system message step, the other clients read additionalContext.
func contextOutput(client, event, text string) map[string]any {
	if text == "" {
		return nil
	}
	if client == "antigravity" {
		return map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]any{"systemMessage": text}}}}
	}
	return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": text}}
}

// blockOutput is what a Stop hook prints to continue the turn with reason.
func blockOutput(client, reason string) map[string]any {
	if client == "antigravity" {
		return map[string]any{"decision": "continue", "reason": reason}
	}
	return map[string]any{"decision": "block", "reason": reason}
}
