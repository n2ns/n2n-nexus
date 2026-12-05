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
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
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
	o Options

	mu      sync.Mutex
	closed  bool
	closing chan struct{}
	// waiters are the held hooks per session, in the order they started: a
	// listening Stop hook (it delivers before any background wait) or background waits.
	waiters map[string][]*waiter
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

// wakeMark is a background wake: when, and whether the automatic-turn limit
// kept direct messages out of it.
type wakeMark struct {
	at     time.Time
	capped bool
}

// waiter is one held hook request. Its functions run with Agents.mu held.
type waiter struct {
	session string
	// background: a background wait, else a listening Stop hook.
	background bool
	check      func()
	onTimeout  func()
	onAbort    func()
	finished   bool
	out        map[string]any
	done       chan struct{}
}

// New returns the agents of a host whose database was just opened. No wait is
// held yet, so sessions a previous host left listening become idle (and can go stale).
// Preserve their last activity: only a real request establishes that a client
// survived the stop. An expired idle session can resume its background wait.
func New(o Options) (*Agents, error) {
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Logger == nil {
		o.Logger = log.Default()
	}
	if _, err := o.Store.DB.Exec("UPDATE agent_sessions SET status = 'idle' WHERE status = 'listening'"); err != nil {
		return nil, fmt.Errorf("reset listening sessions: %w", err)
	}
	return &Agents{
		o:             o,
		closing:       make(chan struct{}),
		waiters:       map[string][]*waiter{},
		autoTurns:     map[string]int{},
		wokenAt:       map[string]wakeMark{},
		dispatches:    map[string]*dispatch{},
		toolAnnounced: map[string][]string{},
		toolMeetings:  map[string]map[string]int64{},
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
	before := a.o.Clock.Now().Add(-ms(a.o.Contract.Hook.Timing.StaleSessionMs))
	var n int
	err := a.db().QueryRowContext(bg, "SELECT COUNT(*) FROM agent_sessions WHERE status != 'offline' AND NOT (status IN ('idle', 'working') AND last_active_at < ?)", a.iso(before)).Scan(&n)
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
		close(a.closing)
	}
}

// Cleanup (api.Cleaner) expires unread direct messages (telling the senders)
// and broadcast deliveries (telling nobody) past their expiry, deletes
// tool-use bindings past their TTL and, after RetentionDays, read or expired
// direct messages and broadcast deliveries (a broadcast with its last
// delivery), delivered notices, adapter instances not seen and sessions not
// active (with their notices, idle subscriptions, bindings and read cursors)
// that no direct message, broadcast or delivery references and that hold no wait. With dryRun it changes nothing and reports what it would do.
func (a *Agents) Cleanup(ctx context.Context, dryRun bool) (api.Cleanup, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out api.Cleanup
	now := a.o.Clock.Now()
	if dryRun {
		if err := a.db().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_inbox WHERE status = 'unread' AND expires_at <= ?", a.iso(now)).Scan(&out.MessagesExpired); err != nil {
			return out, err
		}
	} else {
		senders, expired, err := a.expireMessages(now)
		if err != nil {
			return out, err
		}
		out.MessagesExpired = int64(expired)
		a.wake(senders...)
	}
	cutoff := a.iso(now.AddDate(0, 0, -a.o.RetentionDays))
	bindingCutoff := a.iso(now.Add(-ms(a.o.Contract.Hook.Timing.ToolUseBindingTtlMs)))
	err := a.o.Store.Tx(ctx, func(tx *sql.Tx) error {
		old := "(status = 'read' AND read_at < ?) OR (status = 'expired' AND expires_at < ?)"
		// Replies keep their text when the message they answer goes.
		if _, err := tx.ExecContext(ctx, "UPDATE agent_messages SET reply_to = NULL WHERE reply_to IN (SELECT id FROM agent_messages WHERE "+old+")", cutoff, cutoff); err != nil {
			return err
		}
		var err error
		if out.Messages, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM agent_messages WHERE "+old, cutoff, cutoff)); err != nil {
			return err
		}
		// Broadcast deliveries go by the same rule; a broadcast goes with its
		// last delivery, and replies to it keep their text.
		deliveries, err := store.Affected(tx.ExecContext(ctx, `DELETE FROM broadcast_deliveries WHERE (status = 'read' AND read_at < ?)
			OR (status = 'expired' AND broadcast_id IN (SELECT id FROM broadcasts WHERE expires_at < ?))`, cutoff, cutoff))
		if err != nil {
			return err
		}
		out.Messages += deliveries
		orphan := "SELECT id FROM broadcasts b WHERE b.created_at < ? AND NOT EXISTS (SELECT 1 FROM broadcast_deliveries d WHERE d.broadcast_id = b.id)"
		if _, err := tx.ExecContext(ctx, "UPDATE agent_messages SET reply_to_broadcast = NULL WHERE reply_to_broadcast IN ("+orphan+")", cutoff); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM broadcasts WHERE id IN ("+orphan+")", cutoff); err != nil {
			return err
		}
		if out.Notices, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM agent_notices WHERE notified_at IS NOT NULL AND notified_at < ?", cutoff)); err != nil {
			return err
		}
		if out.ToolUseBindings, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM tool_use_bindings WHERE created_at <= ?", bindingCutoff)); err != nil {
			return err
		}
		if out.Instances, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM hooked_instances WHERE last_seen_at < ?", cutoff)); err != nil {
			return err
		}
		if out.Sessions, err = a.oldSessions(ctx, tx, cutoff); err != nil {
			return err
		}
		for _, s := range out.Sessions {
			for _, q := range []string{
				"DELETE FROM agent_notices WHERE session_id = ?1",
				"DELETE FROM agent_idle_subscriptions WHERE subscriber_id = ?1 OR target_id = ?1",
				"DELETE FROM tool_use_bindings WHERE session_id = ?1",
				"DELETE FROM read_cursors WHERE instance_id = ?1",
				"DELETE FROM agent_sessions WHERE id = ?1",
			} {
				if _, err := tx.ExecContext(ctx, q, s.ID); err != nil {
					return err
				}
			}
		}
		if dryRun {
			return store.ErrDryRun
		}
		return nil
	})
	if err != nil && !errors.Is(err, store.ErrDryRun) {
		return out, err
	}
	return out, nil
}

// oldSessions lists the sessions not active since cutoff that no direct
// message, broadcast or broadcast delivery references, that own no unfinished
// dispatched task, and that hold no wait (mu held).
func (a *Agents) oldSessions(ctx context.Context, tx *sql.Tx, cutoff string) ([]api.CleanedSession, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, s.name FROM agent_sessions s
		WHERE s.last_active_at < ?
			AND NOT EXISTS (SELECT 1 FROM agent_messages m WHERE m.from_id = s.id OR m.to_id = s.id)
			AND NOT EXISTS (SELECT 1 FROM broadcasts b WHERE b.from_id = s.id)
			AND NOT EXISTS (SELECT 1 FROM broadcast_deliveries d WHERE d.to_id = s.id)
			AND NOT EXISTS (SELECT 1 FROM task_dispatches d JOIN tasks t ON t.id = d.task_id
				WHERE d.owner_id = s.id AND t.status IN ('pending', 'running'))
		ORDER BY s.last_active_at, s.id`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []api.CleanedSession{}
	for rows.Next() {
		var s api.CleanedSession
		if err := rows.Scan(&s.ID, &s.Name); err != nil {
			return nil, err
		}
		if len(a.waiters[s.ID]) == 0 {
			list = append(list, s)
		}
	}
	return list, rows.Err()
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
		end = w.onAbort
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
		a.logErr("listening stop", a.setStatusIf(sessionID, "listening", "idle"))
		finish(nil)
		a.wake(sessionID) // a background wait takes over
	}
	w.onTimeout, w.onAbort = stopWaiting, stopWaiting
	w.check = func() {
		if w.finished {
			return
		}
		s, err := getSession(a.db(), sessionID)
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
		a.logErr("listening stop", a.setStatus(sessionID, "working"))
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
func (a *Agents) backgroundWait(ctx context.Context, sessionID string) *waiter {
	w := &waiter{session: sessionID, background: true}
	finish := func(out map[string]any) {
		if !a.endWait(w, out) {
			return
		}
		// Nothing waits for the session any more: it stops counting as listening (even with listen on).
		_, woke := out["wake"]
		if !woke && len(a.waiters[sessionID]) == 0 {
			a.logErr("background wait", a.setStatusIf(sessionID, "listening", "idle"))
		}
	}
	stopWaiting := func() { finish(nil) }
	w.onAbort = stopWaiting
	w.onTimeout = func() { finish(map[string]any{"timeout": true}) }
	w.check = func() {
		if w.finished {
			return
		}
		s, err := getSession(a.db(), sessionID)
		if err != nil {
			a.logErr("background wait", err)
			return
		}
		if s == nil || s.Status == "offline" {
			stopWaiting()
			return
		}
		if s.Status == "working" || a.listeningStop(sessionID) || a.inEvent == sessionID {
			return
		}
		if s.Status == "idle" {
			a.logErr("background wait", a.setStatus(sessionID, "listening"))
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
		a.logErr("background wait", a.setStatus(sessionID, "working"))
		a.wokenAt[sessionID] = wakeMark{at: a.o.Clock.Now(), capped: capped}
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
	if err := a.unmarkNotified(sessionID, d.messageIDs, d.noticeIDs); err != nil {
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
	if len(a.waiters[sessionID]) > 0 {
		status = "listening"
	}
	if err := a.setStatusIf(sessionID, "working", status); err != nil {
		return err
	}
	// A restored unread message may have expired while the client was trying
	// to deliver it. A waiter already on this session can run immediately.
	senders, _, err := a.expireMessages(a.o.Clock.Now())
	if err != nil {
		return err
	}
	a.wake(append(senders, sessionID)...)
	return nil
}

// cancelBackgroundWaits: the session became active again; its background waits
// end and the client handles messages itself (mu held).
func (a *Agents) cancelBackgroundWaits(sessionID string) {
	for _, w := range a.backgroundWaits(sessionID) {
		w.onAbort()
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
// just began; it reports whether it does, and whether that wake was capped.
func (a *Agents) userPrompted(sessionID string, now time.Time) (woken, capped bool) {
	wake, ok := a.wokenAt[sessionID]
	delete(a.wokenAt, sessionID)
	if !ok || now.Sub(wake.at) > ms(a.o.Contract.Hook.Timing.WakePromptWindowMs) {
		delete(a.autoTurns, sessionID)
		return false, false
	}
	return true, wake.capped
}

// ---------------------------------------------------------------------------
// Notifications
// ---------------------------------------------------------------------------

// batch is what one notification announces.
type batch struct {
	// messages: unread direct messages not announced yet, listed in full.
	messages []*message
	// earlier: unread direct messages announced before, only counted.
	earlier []*message
	notices []notice
	news    []meetingNews
	// earlierNews: meeting messages of others announced before (or before a
	// join that starts at the beginning) and still unread, only counted.
	earlierNews []earlierMeeting
}

func (b batch) empty() bool {
	return len(b.messages) == 0 && len(b.earlier) == 0 && len(b.notices) == 0 && len(b.news) == 0 && len(b.earlierNews) == 0
}

// wakes: the batch may wake the session or hold its Stop: a direct message, a
// broadcast delivered while the session was listening, a notice that is not from a meeting the session takes part in
// asynchronously, or news or earlier unread messages of a meeting it takes part in actively.
func (b batch) wakes() bool {
	for _, m := range append(append([]*message(nil), b.messages...), b.earlier...) {
		if m.Wake {
			return true
		}
	}
	for _, n := range b.news {
		if n.active {
			return true
		}
	}
	for _, n := range b.earlierNews {
		if n.active {
			return true
		}
	}
	for _, n := range b.notices {
		if n.Wakes {
			return true
		}
	}
	return false
}

// counts: delivering the batch is an automatic turn (maxAutoTurns): it has
// direct messages or notices that do not come from a meeting.
func (b batch) counts() bool {
	if len(b.messages) > 0 || len(b.earlier) > 0 {
		return true
	}
	for _, n := range b.notices {
		if n.MeetingID == "" {
			return true
		}
	}
	return false
}

// gather collects what to announce to a session: direct messages not announced
// yet (with all, the earlier unread ones too, counted), pending notices and
// meeting news (with all, the earlier unread meeting messages too, counted). With capped (the automatic-turn limit is reached), direct
// messages and their notices are left for the user's next prompt.
func (a *Agents) gather(sessionID string, all, capped bool) (batch, error) {
	var b batch
	unreadMessages, err := unread(a.db(), sessionID)
	if err != nil {
		return b, err
	}
	notices, err := a.pendingNotices(sessionID)
	if err != nil {
		return b, err
	}
	if b.news, err = a.news(sessionID); err != nil {
		return b, err
	}
	if all {
		if b.earlierNews, err = a.earlierNews(sessionID); err != nil {
			return b, err
		}
	}
	for _, n := range notices {
		if !capped || n.MeetingID != "" {
			b.notices = append(b.notices, n)
		}
	}
	if capped {
		return b, nil
	}
	for _, m := range unreadMessages {
		switch {
		case m.NotifiedAt == nil:
			b.messages = append(b.messages, m)
		case all:
			b.earlier = append(b.earlier, m)
		}
	}
	return b, nil
}

// readMark says which of the messages an announcement shows whole it also marks read.
type readMark int

const (
	// markNone: a tool call's context can reach a sub-agent only, and a brief held Stop shows
	// no text, so every message stays unread for read; the Stop of a turn that an earlier Stop
	// continued offers those still unread again (stop).
	markNone readMark = iota
	// markBrief: a brief listening Stop shows no text; every message stays unread for read.
	markBrief
	// markNoReply: a prompt's context reaches the conversation; a message that needs no reply is done once shown.
	markNoReply
	// markShown: the text drives the turn (it wakes the session or holds its Stop), so what it shows whole is read.
	markShown
)

// announce builds the notification text of a batch and marks it notified.
// Each listed message is shown with its text, all texts together cut to the
// contract's notifyTextChars; mark says which of those shown whole are also
// marked read. The others, and a message cut or not listed, stay unread until
// read returns them or reply answers them, so Stop holds the turn for them.
// closing ends the direct-message part when a message expects a reply.
func (a *Agents) announce(sessionID string, b batch, label, closing string, mark readMark) (string, error) {
	h := a.o.Contract.Hook
	limit := h.Limits.NotifyListLimit
	var lines []string
	var shown []string // messages shown whole, marked read
	rest := false      // a message is cut or not listed
	if n := len(b.messages); n > 0 {
		plural := "s"
		if n == 1 {
			plural = ""
		}
		lines = append(lines, fmt.Sprintf("%s %d %s direct message%s:", h.Texts.NoticePrefix, n, label, plural))
		budget := h.Limits.NotifyTextChars
		for i, m := range b.messages {
			if i == limit {
				break
			}
			from := displayName(m.FromName, m.FromMachine, m.FromTitle)
			if m.Kind == "broadcast" {
				to := h.Texts.BroadcastToAll
				if m.Scope != nil {
					to = fmt.Sprintf(h.Texts.BroadcastToProject, *m.Scope)
				}
				lines = append(lines, fmt.Sprintf(h.Texts.BroadcastHeader, m.ID, from, m.FromID, m.CreatedAt, to))
			} else {
				lines = append(lines, fmt.Sprintf(h.Texts.MessageHeader, m.ID, from, m.FromID, m.CreatedAt))
			}
			switch {
			case m.ReplyKind != nil && *m.ReplyKind == "broadcast":
				lines = append(lines, fmt.Sprintf(h.Texts.MessageReplyToBroadcast, *m.ReplyTo))
			case m.ReplyTo != nil:
				lines = append(lines, fmt.Sprintf(h.Texts.MessageReplyTo, *m.ReplyTo))
			}
			text, cut := protocol.CutBudget(m.Text, &budget)
			lines = append(lines, text)
			if cut {
				rest = true
				lines = append(lines, fmt.Sprintf(h.Texts.MessageCut, protocol.UnitLen(text), protocol.UnitLen(m.Text)))
			} else if mark == markShown || (mark == markNoReply && !m.ExpectsReply) {
				shown = append(shown, m.ID)
			}
			lines = append(lines, fmt.Sprintf(h.Texts.MessageEnd, m.ID))
			if m.ExpectsReply {
				lines = append(lines, fmt.Sprintf(h.Texts.ReplyInstruction, m.ID))
			} else {
				lines = append(lines, h.Texts.NoReplyMark)
			}
		}
		if n > limit {
			rest = true
			lines = append(lines, fmt.Sprintf("- ...and %d more", n-limit))
		}
	}
	if len(b.earlier) > 0 {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.EarlierUnread, len(b.earlier)))
	}
	if len(b.notices) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "Notices:")
		} else {
			lines = append(lines, h.Texts.NoticePrefix+" Notices:")
		}
		for _, n := range b.notices {
			lines = append(lines, "- "+n.Text)
		}
	}
	if len(b.messages) > 0 || len(b.earlier) > 0 {
		reply := false
		for _, m := range append(append([]*message(nil), b.messages...), b.earlier...) {
			reply = reply || m.ExpectsReply
		}
		if reply {
			lines = append(lines, h.Texts.MessageTrustNote+" "+closing)
			// Claude Code names an MCP tool mcp__<server>__<tool>; the full name saves the model a lookup.
			if s, err := getSession(a.db(), sessionID); err != nil {
				return "", err
			} else if s != nil && s.Client == "claude" {
				lines = append(lines, fmt.Sprintf(h.Texts.ReplyTool, "mcp__"+h.MCPServerName+"__reply"))
			}
		} else {
			lines = append(lines, h.Texts.MessageInfoNote)
		}
		if rest {
			lines = append(lines, h.Texts.ReadRest)
		}
	}
	for _, n := range b.earlierNews {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.MeetingEarlierUnread, n.topic, n.meetingID, n.count))
	}
	var read map[string]int64
	if len(b.news) > 0 {
		news, cut, whole := a.newsLines(b.news)
		lines = append(lines, news...)
		if cut {
			lines = append(lines, h.Texts.MeetingReadRest)
		}
		lines = append(lines, h.Texts.MeetingClosing)
		if mark != markNone {
			read = whole
		}
	}
	if err := a.markAnnounced(sessionID, b, shown, read, mark); err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}

// markAnnounced marks a batch notified, the messages in shown and, up to the
// message named per meeting in read, its meeting news read.
func (a *Agents) markAnnounced(sessionID string, b batch, shown []string, read map[string]int64, mark readMark) error {
	now := a.iso(a.o.Clock.Now())
	err := a.tx(func(tx *sql.Tx) error {
		for _, m := range b.messages {
			if err := updateItem(tx, sessionID, m.ID, "notified_at = ?", "notified_at IS NULL", now); err != nil {
				return err
			}
		}
		for _, id := range shown {
			if err := updateItem(tx, sessionID, id, "status = 'read', read_at = ?", "status = 'unread'", now); err != nil {
				return err
			}
		}
		for _, n := range b.notices {
			if _, err := tx.ExecContext(bg, "UPDATE agent_notices SET notified_at = ? WHERE id = ? AND notified_at IS NULL", now, n.ID); err != nil {
				return err
			}
		}
		return a.markMeetingsNotified(tx, sessionID, b.news, read)
	})
	if err != nil {
		return err
	}
	if mark == markNone {
		for _, n := range b.news {
			if !n.active {
				continue
			}
			if a.toolMeetings[sessionID] == nil {
				a.toolMeetings[sessionID] = map[string]int64{}
			}
			if _, tracked := a.toolMeetings[sessionID][n.meetingID]; !tracked {
				a.toolMeetings[sessionID][n.meetingID] = n.messages[0].row - 1
			}
		}
		// A tool call's announcement may have reached a sub-agent only: the Stop of a turn
		// that an earlier Stop continued offers these again (stop).
		for _, m := range b.messages {
			if m.Wake {
				a.toolAnnounced[sessionID] = append(a.toolAnnounced[sessionID], m.ID)
			}
		}
	}
	return nil
}

// briefClient: what starts or continues a turn of this client is shown in its
// chat as the user's message (Codex: the prompt of codex queue and the reason of
// a Stop), so it only says what is new; the context of its hooks is not shown.
func briefClient(client string) bool { return client == "codex" }

// briefNews says in one line what a batch has, without the texts; notices are
// counted only with countNotices. "" when there is nothing new.
func (a *Agents) briefNews(b batch, countNotices bool) string {
	h := a.o.Contract.Hook
	var parts []string
	if n := len(b.messages); n > 0 {
		var from []string
		for _, m := range b.messages {
			if !slices.Contains(from, m.FromName) {
				from = append(from, m.FromName)
			}
		}
		if rest := len(from) - h.Limits.NotifyListLimit; rest > 0 {
			from = append(from[:h.Limits.NotifyListLimit], fmt.Sprintf("%d more", rest))
		}
		parts = append(parts, fmt.Sprintf(h.Texts.BriefMessages, n, strings.Join(from, ", ")))
	}
	for _, n := range b.news {
		parts = append(parts, fmt.Sprintf(h.Texts.BriefMeeting, len(n.messages), oneLine(n.topic), n.meetingID))
	}
	if n := len(b.notices); n > 0 && countNotices {
		parts = append(parts, fmt.Sprintf(h.Texts.BriefNotices, n))
	}
	return strings.Join(parts, "; ")
}

// announceBriefly is announce for a Stop of a brief client: one line says what
// is new, read and read_messages return the texts. Only notices, which no tool
// returns, are shown.
func (a *Agents) announceBriefly(sessionID string, b batch, mark readMark) (string, error) {
	h := a.o.Contract.Hook
	var lines []string
	if news := a.briefNews(b, false); news != "" {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.BriefHold, news))
	}
	if len(b.earlier) > 0 {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.EarlierUnread, len(b.earlier)))
	}
	for _, n := range b.earlierNews {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.MeetingEarlierUnread, n.topic, n.meetingID, n.count))
	}
	if len(b.notices) > 0 {
		lines = append(lines, h.Texts.NoticePrefix+" Notices:")
		for _, n := range b.notices {
			lines = append(lines, "- "+n.Text)
		}
	}
	return strings.Join(lines, "\n"), a.markAnnounced(sessionID, b, nil, nil, mark)
}

// notifyAll: for a prompt, every unread message (the earlier ones counted), pending notices and meeting news; "" when there are none.
func (a *Agents) notifyAll(sessionID, closing string) (string, error) {
	return a.notifyWith(sessionID, true, false, "unread", closing, markNoReply)
}

// notifyFresh: for a tool call, or the prompt of a woken turn, what was not announced yet, or "" when nothing is new.
func (a *Agents) notifyFresh(sessionID, closing string, mark readMark) (string, error) {
	return a.notifyWith(sessionID, false, false, "new", closing, mark)
}

func (a *Agents) notifyWith(sessionID string, all, capped bool, label, closing string, mark readMark) (string, error) {
	b, err := a.gather(sessionID, all, capped)
	if err != nil || b.empty() {
		return "", err
	}
	return a.announce(sessionID, b, label, closing, mark)
}

// continueWith announces a batch that wakes the session or holds its Stop: it
// counts the meeting wakes and, for direct messages, the automatic turn. It
// returns the text and the meeting states before (mu held).
func (a *Agents) continueWith(sessionID string, b batch, label, closing string) (string, []memberState, error) {
	return a.continueTurn(sessionID, b, func() (string, error) { return a.announce(sessionID, b, label, closing, markShown) })
}

// holdWith is continueWith for a Stop, brief for a brief client with what it
// marks then.
func (a *Agents) holdWith(client, sessionID string, b batch, label string, brief readMark) (string, error) {
	var text string
	var err error
	if briefClient(client) {
		text, _, err = a.continueTurn(sessionID, b, func() (string, error) { return a.announceBriefly(sessionID, b, brief) })
	} else {
		text, _, err = a.continueWith(sessionID, b, label, a.o.Contract.Hook.Texts.StopClosing)
	}
	return text, err
}

// wakeWith is continueWith for a background wait. The wake of a brief client
// says what is new and marks nothing: the prompt it becomes brings the texts
// (UserPromptSubmit).
func (a *Agents) wakeWith(client, sessionID string, b batch) (string, []memberState, error) {
	h := a.o.Contract.Hook
	if !briefClient(client) {
		return a.continueWith(sessionID, b, "new", h.Texts.NotifyClosing)
	}
	return a.continueTurn(sessionID, b, func() (string, error) {
		return h.Texts.NoticePrefix + " " + fmt.Sprintf(h.Texts.BriefWake, a.briefNews(b, true)), nil
	})
}

// continueTurn counts what continueWith says around the announcement build makes (mu held).
func (a *Agents) continueTurn(sessionID string, b batch, build func() (string, error)) (string, []memberState, error) {
	before, err := a.countMeetingWakes(sessionID, b.news)
	if err != nil {
		return "", nil, err
	}
	if err := a.countEarlierWakes(sessionID, b); err != nil {
		return "", nil, err
	}
	text, err := build()
	if err != nil {
		return "", nil, err
	}
	if b.counts() {
		text = a.autoTurn(sessionID, text)
	}
	return text, before, nil
}

// introduce: the SessionStart introduction, who this session is and which other sessions are online now.
func (a *Agents) introduce(sessionID string) (string, error) {
	h := a.o.Contract.Hook
	self, err := getSession(a.db(), sessionID)
	if err != nil {
		return "", err
	}
	online, err := a.listPeers(sessionID)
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
