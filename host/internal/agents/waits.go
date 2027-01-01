package agents

import (
	"context"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/api"
)

// waitQueue holds only background waits, in registration order. Approval
// hooks wait on the same completion signal but are never woken by messages.
type waitQueue map[string][]*waiter

// waiter is one held hook request. Its functions run with Agents.mu held.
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

// wake runs the checks of every wait held for the sessions (mu held).
func (q waitQueue) wake(ids ...string) {
	for _, id := range ids {
		for _, w := range slices.Clone(q[id]) {
			if !w.finished {
				w.check()
			}
		}
	}
}

// An unarmed prompt waiter can arrive before UserPromptSubmit or after
// Stop. It cannot deliver anything on its own and must not imply listening.
func (a *Agents) hasActiveWait(id string) bool {
	armed := a.delivery.armed(id)
	for _, w := range a.waiters[id] {
		if !w.turnWait || armed {
			return true
		}
	}
	return false
}

// startWait registers w and runs its first check (mu held). ctx is the hook's
// request: a wait whose client is already gone ends without its first check,
// so nothing is marked delivered that nobody received.
func (q waitQueue) startWait(ctx context.Context, w *waiter, closed bool) {
	w.done = make(chan struct{})
	q[w.session] = append(q[w.session], w)
	if ctx.Err() != nil {
		w.onAbort()
		return
	}
	if closed {
		w.onTimeout()
		return
	}
	w.check()
}

// finish delivers the first result to the request, even if a timer fires
// while the hook is already completing (mu held).
func (w *waiter) finish(out map[string]any) bool {
	if w.finished {
		return false
	}
	w.finished = true
	w.out = out
	if w.stopTimer != nil {
		w.stopTimer.Stop()
	}
	close(w.done)
	return true
}

func (q waitQueue) end(w *waiter, out map[string]any) bool {
	if w.finished {
		return false
	}
	list := slices.DeleteFunc(q[w.session], func(x *waiter) bool { return x == w })
	if len(list) == 0 {
		delete(q, w.session)
	} else {
		q[w.session] = list
	}
	return w.finish(out)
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

// openBackgroundWait establishes reachability before registering a wait.
// A standby wait for a running turn cannot establish presence by itself.
func (a *Agents) openBackgroundWait(ctx context.Context, client, id string, input map[string]any, now time.Time) (map[string]any, *waiter, error) {
	delete(a.disconnected, id)
	atStart, _ := input["session_start"].(bool)
	s, err := getSession(a.storage.db(), id)
	if err != nil {
		return nil, nil, err
	}
	if atStart && (s == nil || s.HasRuntime && s.Status == "offline") {
		// Its SessionStart, sent at the same time, has not been handled yet.
		return map[string]any{"retry": true}, nil, nil
	}
	if s == nil {
		return nil, nil, nil
	}
	turnWait, _ := input["turn_wait"].(bool)
	turnWait = turnWait && client == "claude"
	// Only these waits are launched at the end of a turn. If Stop itself
	// was lost, process heartbeats must not preserve a false working state.
	waitPrompt, _ := input["prompt_id"].(string)
	if !turnWait && waitPrompt != "" && a.prompts[id] != "" && waitPrompt != a.prompts[id] {
		return nil, nil, nil
	}
	atStop := s.Status == "working" && !turnWait && !atStart && client != "antigravity"
	if m := a.monitors[id]; m != nil && !a.heldStop[id] && atStop {
		m.postTurnWait = true
	}
	// The wait that came with a held Stop belongs to a turn that goes on.
	active, _ := input["stop_hook_active"].(bool)
	atStop = atStop && client == "claude" && (active || !a.heldStop[id])
	if !s.HasRuntime {
		// A reconnecting client can establish presence after a restart.
		// A standby wait for a Claude turn cannot establish reachability.
		if turnWait {
			return nil, a.backgroundWait(ctx, id, true), nil
		}
		if err := a.storage.setStatus(id, "idle"); err != nil {
			return nil, nil, err
		}
	} else if s.Status == "offline" {
		// Another request may have expired this idle session before its
		// wait reconnected after downtime. The wait is evidence it survived.
		// Explicit SessionEnd and expired working sessions remain offline.
		if s.StaleFrom == "" {
			// Ended by SessionEnd or go_offline: the client's waiter exits.
			return map[string]any{"offline": true}, nil, nil
		}
		if s.StaleFrom != "idle" {
			if turnWait {
				return nil, a.backgroundWait(ctx, id, true), nil
			}
			return nil, nil, nil
		}
		if err := a.storage.setStatus(id, "idle"); err != nil {
			return nil, nil, err
		}
	}
	// The client is waiting on its behalf: activity, so a long wait does not let the session go stale.
	// Not for a working session: its activity is its own events, and a wait is all that
	// touches a session whose Stop was lost, which must go stale like any other.
	if s.Status != "working" {
		if err := a.storage.touch(id, client, "", nil, nil, now); err != nil {
			return nil, nil, err
		}
	}
	// A wait asks again every few minutes: other sessions that went stale meanwhile tell their subscribers.
	if err := a.expireAll(now); err != nil {
		return nil, nil, err
	}
	w := a.backgroundWait(ctx, id, turnWait)
	w.sessionStart = atStart
	if atStop && !w.finished {
		a.expectStop(w)
	}
	return nil, w, nil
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
		a.waiters.endTurnWait(sessionID)
	}
	w := &waiter{session: sessionID, turnWait: turnWait}
	finish := func(out map[string]any) {
		if !a.waiters.end(w, out) {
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
		if turnWait && !a.delivery.armed(sessionID) {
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
		if turnWait && !a.delivery.armed(sessionID) {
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
		out, d, err := a.delivery.prepareWake(s, api.FrameOf(ctx).Link)
		if err != nil || out == nil {
			a.logErr("background wait", err)
			return
		}
		a.logErr("background wait", a.storage.setStatus(sessionID, "working"))
		// Some clients go straight from a wake to Stop without reporting a prompt.
		if a.delivery.meetingTurns[sessionID] != "" {
			a.logErr("meeting turn", a.beginTurn(s.Client, sessionID, true, a.o.Clock.Now()))
		}
		a.delivery.recordWake(s, d)
		finish(out)
	}
	a.waiters.startWait(ctx, w, a.closed)
	return w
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
	a.approvals.endBatch(s.ID)
	if a.goingOffline[s.ID] {
		a.endTurn(s.Client, s.ID, nil, turnStopped)
		return a.endSession(s.Client, s.ID, a.o.Clock.Now())
	}
	_, err := a.stop(s.Client, s.ID, map[string]any{"stop_hook_active": true}, nil)
	return err
}

func (q waitQueue) endTurnWait(id string) {
	for _, w := range slices.Clone(q[id]) {
		if w.turnWait {
			w.onAbort()
		}
	}
}

// cancel: the session became active again; its background waits
// end and the client handles messages itself (mu held). keepTurn is false for a
// SessionStart: the wait opened with it came first and is asked for again.
func (q waitQueue) cancel(sessionID string, keepTurn bool) {
	for _, w := range slices.Clone(q[sessionID]) {
		if !keepTurn && w.sessionStart {
			q.end(w, map[string]any{"retry": true})
		} else if !keepTurn || !w.turnWait {
			w.onAbort()
		}
	}
}

// expire releases all waits for a session whose monitor timed out.
func (q waitQueue) expire(id string) {
	for _, w := range slices.Clone(q[id]) {
		q.end(w, map[string]any{"timeout": true})
	}
}
