// Package agents implements the conversations: agent sessions created by the
// client hooks (POST /api/hook), the direct-message tools (peers, send, read,
// reply, set_profile), the background-wait state machine and their tables (store/migrations/0002_agents.sql).
//
// Agents is the coordinator of one host: it holds every piece of in-memory
// state (background waits, automatic-turn counts, wake times) behind one mutex. Each hook and tool call runs under it, and so does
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
	"slices"
	"strings"
	"sync"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/clock"
	"nexus/host/internal/cursors"
	"nexus/host/internal/protocol"
	"nexus/host/internal/store"
)

// Options configure the agents.
type Options struct {
	Store    *store.Store
	Clock    clock.Clock
	Contract *protocol.Contract
	Logger   *log.Logger
	// ListenWait is how long one background-wait round is held open.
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
	// waiters are the background waits per session, in the order they started.
	waiters map[string][]*waiter
	// Before a Claude interrupt or failure: old inbox items alone must not restart the turn.
	interrupted map[string]*interruption
	// The current prompt or turn of each session whose client names it.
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
	// dispatches: per session, oldest first, what it was handed and has not confirmed yet (WakeResult).
	// Of a hook client that is only its last wake, until a real hook event of the session follows.
	dispatches map[string][]*dispatch
	// toolAnnounced: per session, the unread messages that may wake it and that only tool
	// calls or a brief held Stop announced (markNone) since its last prompt or Stop; see stop.
	toolAnnounced map[string][]string
	// toolMeetings records the boundary before news announced only that way.
	toolMeetings map[string]map[string]int64
	// goingOffline: sessions that called go_offline; their next Stop ends them as SessionEnd does.
	goingOffline map[string]bool
	// heldStop: sessions whose running turn goes on because its Stop was held.
	heldStop map[string]bool
	// inEvent is the session whose own hook event runs now: its background waits,
	// which an Antigravity event leaves open, deliver nothing meanwhile.
	inEvent string
	peers   peerWatches
	// turns: the links that watch what sessions say at the end of a turn.
	turns map[*api.Watch]bool
	// asked: what sessions ask their user, oldest first, and the links that watch it.
	asked           []*approval
	approvalWatches map[*api.Watch]bool
	// approvalOutputs: what ended an approval while its hook was about to ask again.
	approvalOutputs map[string]map[string]any
	// calls: per Claude Code session, its tool calls in progress by their ID.
	calls map[string]map[string]toolCall
	// frames: for each session with a link, the frame of its last SessionStart there, or the link alone (late).
	frames map[string]api.Frame
}

// dispatch is one wake handed to a client (backgroundWait), or one answer that a
// direct client confirms as it does a wake (newAnswer), kept so that a failed
// delivery can be undone: what it marked notified or read and, for a wake, the
// wake time it replaced.
type dispatch struct {
	id         string
	messageIDs []string
	noticeIDs  []int64
	// members are the session's meeting notification states before it.
	members []memberState
	// counted: the wake counted an automatic turn.
	counted bool
	// prevWokenAt is the session's wokenAt before this wake (zero: none).
	prevWokenAt wakeMark
	// turn: the session works because of this wake; false for an answer and once an event followed.
	turn bool
	// kept: of a direct client. The database has it too, for the next host (keep).
	kept bool
	// chat: what an answer of a chat or meeting tool made read (Confirming).
	chat []cursors.Step
	// link is where it went, 0 for an answer over HTTP.
	link int64
	// items: what it brings, as data for a direct client (addWakeItems), until it is handed over.
	items map[string]any
}

// A brief wake consuming the last automatic turn still owes its prompt
// the messages and notices it named. Later arrivals wait for the user.
type wakeMark struct {
	at         time.Time
	messageIDs []string
	noticeIDs  []int64
}

// waiter is one held background-wait request. Its functions run with Agents.mu held.
type waiter struct {
	session  string
	turnWait bool
	// sessionStart: opened by the SessionStart hook. Until that event was handled, the client asks again.
	sessionStart bool
	// stopDue: the turn's Stop comes before this time or not at all; zero when none is missed.
	stopDue    time.Time
	stopTimer  *time.Timer
	superseded bool
	check      func()
	onTimeout  func()
	onAbort    func()
	finished   bool
	out        map[string]any
	done       chan struct{}
}

// New starts with offline profiles. Only fresh client activity establishes presence.
// It undoes first what the last host could not (undoKept) and knows which turns the user stopped.
func New(o Options) (*Agents, error) {
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Logger == nil {
		o.Logger = log.Default()
	}
	a := &Agents{
		o:               o,
		started:         o.Clock.Now(),
		storage:         conversationStore{store: o.Store, hook: &o.Contract.Hook},
		closing:         make(chan struct{}),
		waiters:         map[string][]*waiter{},
		interrupted:     map[string]*interruption{},
		frames:          map[string]api.Frame{},
		prompts:         map[string]string{},
		approvals:       map[string]approvalBatch{},
		disconnected:    map[string]time.Time{},
		monitors:        map[string]*sessionMonitor{},
		monitorOwners:   map[string]*sessionMonitor{},
		autoTurns:       map[string]int{},
		wokenAt:         map[string]wakeMark{},
		dispatches:      map[string][]*dispatch{},
		toolAnnounced:   map[string][]string{},
		toolMeetings:    map[string]map[string]int64{},
		goingOffline:    map[string]bool{},
		turns:           map[*api.Watch]bool{},
		calls:           map[string]map[string]toolCall{},
		approvalWatches: map[*api.Watch]bool{},
		approvalOutputs: map[string]map[string]any{},
		heldStop:        map[string]bool{},
	}
	if err := a.undoKept(); err != nil {
		return nil, err
	}
	if err := a.restoreQuestions(); err != nil {
		return nil, err
	}
	return a, a.restoreInterruptions()
}

// Register adds the direct-message tools and the hook handler to srv.
func (a *Agents) Register(srv *api.Server) {
	srv.Register("peers", a.locked(api.Tool(peersArgs{}, a.toolPeers)))
	srv.Register("send", a.locked(api.Tool(sendArgs{ExpectsReply: true}, a.toolSend)))
	srv.Register("read", a.locked(api.Tool(readArgs{Count: 10}, a.toolRead)))
	srv.Register("reply", a.locked(api.Tool(replyArgs{ExpectsReply: true}, a.toolReply)))
	srv.Register("broadcast", a.locked(api.Tool(broadcastArgs{}, a.toolBroadcast)))
	srv.Register("set_profile", a.locked(api.Tool(profileArgs{}, a.toolSetProfile)))
	srv.Register("go_offline", a.locked(api.Tool(goOfflineArgs{}, a.toolGoOffline)))
	srv.Register("assign_task", a.locked(api.Tool(assignTaskArgs{}, a.toolAssignTask)))
	srv.Register("report_task", a.locked(api.Tool(reportTaskArgs{}, a.toolReportTask)))
	srv.SetHook(a.Hook)
	srv.SetPeerWatch(a.watchPeers)
	srv.SetTurnWatch(a.watchTurns)
	srv.SetApprovalWatch(a.watchApprovals)
	srv.SetApprove(a.approve)
}

func (a *Agents) locked(fn api.ToolFunc) api.ToolFunc {
	return func(c api.Call) (any, error) {
		a.mu.Lock()
		defer a.unlockAndNotifyPeers()
		return fn(c)
	}
}

// OnlineSessions counts the sessions that are not offline; an idle or working
// session without activity past the stale limit counts as offline, as the next
// hook would mark it.
func (a *Agents) OnlineSessions() (int, error) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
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
		a.peers.stopTimer()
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

// backgroundWaits is a copy of the session's background waits in progress (mu held)
// that stays valid while they end.
func (a *Agents) backgroundWaits(sessionID string) []*waiter {
	return append([]*waiter(nil), a.waiters[sessionID]...)
}

// An unarmed prompt waiter can arrive before UserPromptSubmit or after
// Stop. It cannot deliver anything on its own and must not imply listening.
func (a *Agents) hasActiveWait(id string) bool {
	prior := a.interrupted[id]
	for _, w := range a.waiters[id] {
		if !w.turnWait || (prior != nil && prior.Armed) {
			return true
		}
	}
	return false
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
	if w.stopTimer != nil {
		w.stopTimer.Stop()
	}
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
			if !a.closed && !w.superseded && len(a.waiters[w.session]) == 0 &&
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
		a.unlockAndNotifyPeers()
	}
	<-w.done
	return w.out
}

func (a *Agents) logErr(what string, err error) {
	if err != nil {
		a.o.Logger.Printf("agents: %s: %v", what, err)
	}
}

// backgroundWait (the BackgroundWait pseudo event): the session counts as
// listening, and the wait returns {wake, dispatchId} with what was not notified
// yet as soon as there is any (the client reports the delivery with a
// WakeResult naming dispatchId, see wakeResult), {timeout: true} when the wait runs out (the client asks
// again) and null when the session became active or the client went away. It
// never delivers while the session is working: the wait starts alongside Stop, which
// announces what is unread at the end of the turn itself, and Stop wakes the
// wait again once the turn has ended (mu held).
func (a *Agents) backgroundWait(ctx context.Context, sessionID string, turnWait bool) *waiter {
	if turnWait {
		a.endTurnWait(sessionID)
	}
	w := &waiter{session: sessionID, turnWait: turnWait}
	finish := func(out map[string]any) {
		if !a.endWait(w, out) {
			return
		}
		// Nothing waits for the session any more: it stops counting as listening.
		_, woke := out["wake"]
		if !woke && !a.hasActiveWait(sessionID) {
			a.logErr("background wait", a.storage.setStatusIf(sessionID, "listening", "idle"))
		}
	}
	stopWaiting := func() { finish(nil) }
	w.onAbort = stopWaiting
	w.onTimeout = func() {
		if prior := a.interrupted[sessionID]; turnWait && (prior == nil || !prior.Armed) {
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
		if turnWait && (before == nil || !before.Armed) {
			return
		}
		if s.Status == "working" && !w.stopDue.IsZero() && !a.o.Clock.Now().Before(w.stopDue) && a.inEvent != sessionID {
			w.stopDue = time.Time{}
			a.logErr("background wait", a.stopWasLost(s)) // checks this wait again
			return
		}
		if s.Status == "working" || a.inEvent == sessionID {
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
		d := &dispatch{id: newDispatchID(), prevWokenAt: a.wokenAt[sessionID], counted: b.counts(), turn: true, kept: a.isDirect(s.Client), link: api.FrameOf(ctx).Link}
		text, err := a.wakeWith(s.Client, sessionID, b, d)
		if err != nil {
			a.logErr("background wait", err)
			return
		}
		out := map[string]any{"wake": text}
		a.handOver(sessionID, d, out)
		a.logErr("background wait", a.storage.setStatus(sessionID, "working"))
		wake := wakeMark{at: a.o.Clock.Now()}
		if briefClient(s.Client) && d.counted && !a.autoTurnAllowed(sessionID) {
			wake.messageIDs, wake.noticeIDs = d.messageIDs, d.noticeIDs
		}
		a.wokenAt[sessionID] = wake
		finish(out)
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
// delivered the wake dispatchID, or whether it has the answer dispatchID. A
// failed delivery that is still pending is undone: its messages and notices
// count as not notified again; for a wake that no event of the session followed
// the session leaves working (listening while another wait holds it, else idle),
// and the automatic turn and wake time it counted are taken back; any wait
// still held is woken to deliver it again; the failure is logged (host.log).
// A success (but one after an interrupt of Codex, see below) or an unknown id,
// such as a hook client's wake that a real hook event of the session already
// followed, changes nothing (mu held).
func (a *Agents) wakeResult(sessionID, dispatchID string, ok bool) error {
	at := slices.IndexFunc(a.dispatches[sessionID], func(d *dispatch) bool { return d.id == dispatchID })
	if at < 0 {
		return nil
	}
	d := a.dispatches[sessionID][at]
	if a.dispatches[sessionID] = slices.Delete(a.dispatches[sessionID], at, at+1); len(a.dispatches[sessionID]) == 0 {
		delete(a.dispatches, sessionID)
	}
	if ok {
		if prior := a.interrupted[sessionID]; prior != nil && prior.Armed && strings.HasPrefix(sessionID, "codex:") {
			// After an interrupt Codex can hold the queued turn back until the user goes on: its
			// UserPromptSubmit says when it begins.
			return a.storage.setStatusIf(sessionID, "working", "idle")
		}
		return a.forget(d)
	}
	a.o.Logger.Printf("agents: wake %s of %s was not delivered (the client reported it failed or did not confirm it): its %d message(s) and %d notice(s) count as not announced and are delivered again", dispatchID, sessionID, len(d.messageIDs), len(d.noticeIDs))
	if err := a.storage.unmarkNotified(sessionID, d.messageIDs, d.noticeIDs); err != nil {
		return err
	}
	if err := a.restoreMembers(sessionID, d.members); err != nil {
		return err
	}
	if err := a.undoChat(sessionID, d.chat); err != nil {
		return err
	}
	if err := a.forget(d); err != nil {
		return err
	}
	if d.turn {
		if err := a.undoTurn(sessionID, d); err != nil {
			return err
		}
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

// undoTurn takes back the turn that the undelivered wake d counted as begun (mu held).
func (a *Agents) undoTurn(sessionID string, d *dispatch) error {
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
	return a.storage.setStatusIf(sessionID, "working", status)
}

// lostStopMargin is how much later than the time limit of a Stop hook its event may still arrive,
// counted from the wait that Claude Code starts with it.
const lostStopMargin = 5 * time.Second

// expectStop: w was opened next to the Stop of the turn that still runs. A hook that Claude Code
// ended at its time limit sends none, and nothing else would say that the turn is over (mu held).
func (a *Agents) expectStop(w *waiter) {
	d := time.Duration(a.o.Contract.Hook.Timing.HookTimeoutSec)*time.Second + lostStopMargin
	w.stopDue = a.o.Clock.Now().Add(d)
	w.stopTimer = time.AfterFunc(d, func() {
		a.mu.Lock()
		defer a.unlockAndNotifyPeers()
		if !a.closed {
			w.check()
		}
	})
}

// stopWasLost ends the turn of s as its Stop would have, without holding it: the wait that
// noticed delivers what is unread (mu held).
func (a *Agents) stopWasLost(s *session) error {
	a.o.Logger.Printf("agents: the Stop of %s did not arrive within its time limit: its turn counts as ended", s.ID)
	a.setHeldStop(s.ID, false)
	delete(a.approvals, s.ID)
	if a.goingOffline[s.ID] {
		a.endTurn(s.Client, s.ID, nil, turnStopped)
		return a.endSession(s.Client, s.ID, a.o.Clock.Now())
	}
	_, err := a.stop(s.Client, s.ID, map[string]any{"stop_hook_active": true}, nil)
	return err
}

func (a *Agents) endTurnWait(id string) {
	for _, w := range a.backgroundWaits(id) {
		if w.turnWait {
			w.onAbort()
		}
	}
}

// cancelBackgroundWaits: the session became active again; its background waits
// end and the client handles messages itself (mu held). keepTurn is false for a
// SessionStart: the wait opened with it came first and is asked for again.
func (a *Agents) cancelBackgroundWaits(sessionID string, keepTurn bool) {
	for _, w := range a.backgroundWaits(sessionID) {
		if !keepTurn && w.sessionStart {
			a.endWait(w, map[string]any{"retry": true})
		} else if !keepTurn || !w.turnWait {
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
	if self.Client == web {
		lines = append(lines, h.Texts.WebInstructions)
	} else {
		lines = append(lines, h.Texts.SessionStartClosing, h.Texts.CollaborationRules)
	}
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
