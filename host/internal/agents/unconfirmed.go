package agents

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"nexus/host/internal/api"
	"nexus/host/internal/cursors"
	"nexus/host/internal/store"
)

// A direct client confirms with WakeResult what it was handed: each wake, and
// the answers to the events, to read and to the chat and meeting tools that it
// asked for with "confirm". What
// it has not confirmed when its link ends, when it starts anew or when the host
// starts is undone and delivered again (undeliver, undoKept).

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

func newDispatchID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

// Any real event of the session follows a wake it was handed: delivered, or overtaken by real input.
// But a direct client confirms what it was handed: until then an event only says that the turn goes
// on. Its SessionStart is a new link: what it has not confirmed may have gone into the old one, whose
// end the host may not know yet. With its SessionEnd nothing is left that could confirm it.
func (a *deliveryState) beforeEvent(ctx context.Context, id, event string, direct bool, input map[string]any) (unconfirmed []*dispatch, answer *dispatch) {
	switch {
	case !direct:
		delete(a.dispatches, id)
	case event == "SessionStart" || event == "SessionEnd":
		unconfirmed = slices.Clone(a.dispatches[id])
	default:
		for _, d := range a.dispatches[id] {
			d.turn = false
		}
		if confirm, _ := input["confirm"].(bool); confirm {
			answer = newAnswer(ctx)
		}
	}
	return unconfirmed, answer
}

// newAnswer is the dispatch of an answer that a direct client confirms.
func newAnswer(ctx context.Context) *dispatch {
	return &dispatch{id: newDispatchID(), kept: true, link: api.FrameOf(ctx).Link}
}

// takes: d brings the messages and notices of b.
func (d *dispatch) takes(b batch) {
	for _, m := range b.messages {
		d.messageIDs = append(d.messageIDs, m.ID)
	}
	for _, n := range b.notices {
		d.noticeIDs = append(d.noticeIDs, n.ID)
	}
}

// handOver completes the answer out with d, which the client confirms from now
// on; it returns out. Without d, or when out brings nothing, it is out alone (mu held).
func (a *deliveryState) handOver(id string, d *dispatch, out map[string]any) map[string]any {
	if d == nil || out == nil {
		return out
	}
	out["dispatchId"] = d.id
	maps.Copy(out, d.items)
	d.items = nil
	a.track(id, d)
	return out
}

// A hook client can confirm only its last wake. A direct client must
// confirm each delivery, including the answers to chat and meeting tools.
func (a *deliveryState) track(id string, d *dispatch) {
	if !d.kept {
		a.dispatches[id] = nil
	}
	a.dispatches[id] = append(a.dispatches[id], d)
}

// Confirming (api.Confirmer) runs the store transaction of a chat or meeting
// tool. When the calling program confirms its answer, each marks reports what the
// answer brings, and the dispatchId it confirms is returned; "" when there is nothing.
func (a *Agents) Confirming(c api.Call, id api.Identity, tx func(api.MarkRead) error) (string, error) {
	client, _, _ := strings.Cut(id.ID, ":")
	if !c.Confirm || id.Kind != api.IdentitySession || !a.isDirect(client) {
		return "", tx(func(_ *sql.Tx, _, _ string, mark func() error) error { return mark() })
	}
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	d := newAnswer(c.Ctx)
	err := tx(func(tx *sql.Tx, contextType, contextID string, mark func() error) error {
		if a.late(id.ID, api.FrameOf(c.Ctx)) {
			return lateError(id.ID)
		}
		step, err := cursors.Begin(tx, id.ID, contextType, contextID)
		if err != nil {
			return err
		}
		if err := mark(); err != nil {
			return err
		}
		if err := step.End(tx, id.ID); err != nil || !step.Moved() {
			return err
		}
		d.chat = append(d.chat, step)
		return a.delivery.keep(tx, id.ID, d)
	})
	if err != nil || d.chat == nil {
		return "", err
	}
	a.delivery.track(id.ID, d)
	return d.id, nil
}

func lateError(id string) error {
	return api.Errorf("This link is no longer the one of %s: it has started on another since", id)
}

// undoChat makes unread again what an answer that was not confirmed made read.
func (a *deliveryState) undoChat(id string, steps []cursors.Step) error {
	return a.storage.tx(func(tx *sql.Tx) error {
		for _, s := range steps {
			if err := s.Undo(tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// undeliver undoes the deliveries of a session, the last one first (mu held).
func (a *Agents) undeliver(id string, list []*dispatch) error {
	for _, d := range slices.Backward(list) {
		if err := a.wakeResult(id, d.id, false); err != nil {
			return err
		}
	}
	return nil
}

// keptDelivery is the part of a dispatch that the database keeps until a direct
// client confirms it: a host that was killed could not undo it.
type keptDelivery struct {
	MessageIDs []string
	NoticeIDs  []int64
	Members    []memberState
	Chat       []cursors.Step
}

// keep records the delivery d with what it marks, in one transaction (mu held).
func (a *deliveryState) keep(tx *sql.Tx, id string, d *dispatch) error {
	if !d.kept {
		return nil
	}
	raw, err := json.Marshal(keptDelivery{d.messageIDs, d.noticeIDs, d.members, d.chat})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(bg, "INSERT INTO unconfirmed_deliveries (dispatch_id, session_id, delivery) VALUES (?, ?, ?)", d.id, id, string(raw))
	return err
}

// forget: the delivery d is settled (mu held).
func (a *deliveryState) forget(d *dispatch) error {
	if !d.kept {
		return nil
	}
	_, err := a.storage.db().ExecContext(bg, "DELETE FROM unconfirmed_deliveries WHERE dispatch_id = ?", d.id)
	return err
}

// undoKept undoes, before anything else, the deliveries that the last host
// could not settle, as LinkClosed does when only the link ends.
func (a *deliveryState) undoKept() error {
	type row struct{ dispatch, session, delivery string }
	rows, err := a.storage.db().QueryContext(bg, "SELECT dispatch_id, session_id, delivery FROM unconfirmed_deliveries ORDER BY rowid DESC")
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
		var r row
		return r, rows.Scan(&r.dispatch, &r.session, &r.delivery)
	})
	if err != nil {
		return err
	}
	for _, r := range list {
		var k keptDelivery
		if err := json.Unmarshal([]byte(r.delivery), &k); err != nil {
			return err
		}
		d := &dispatch{id: r.dispatch, kept: true, messageIDs: k.MessageIDs, noticeIDs: k.NoticeIDs, members: k.Members, chat: k.Chat}
		if err := a.restore(r.session, d); err != nil {
			return err
		}
		a.o.Logger.Printf("agents: the host ended before %s confirmed %s: its %d message(s) and %d notice(s) are delivered again", r.session, r.dispatch, len(k.MessageIDs), len(k.NoticeIDs))
	}
	return nil
}

// undecided: a delivery with this message can still be undone.
func (a *deliveryState) undecided(message string) bool {
	for _, list := range a.dispatches {
		if slices.ContainsFunc(list, func(d *dispatch) bool { return slices.Contains(d.messageIDs, message) }) {
			return true
		}
	}
	return false
}

func (a *deliveryState) takeDispatch(sessionID, dispatchID string) *dispatch {
	at := slices.IndexFunc(a.dispatches[sessionID], func(d *dispatch) bool { return d.id == dispatchID })
	if at < 0 {
		return nil
	}
	d := a.dispatches[sessionID][at]
	if a.dispatches[sessionID] = slices.Delete(a.dispatches[sessionID], at, at+1); len(a.dispatches[sessionID]) == 0 {
		delete(a.dispatches, sessionID)
	}
	return d
}

// restore undoes a delivery after a failed confirmation or a host restart.
// Only a live session needs to undo its automatic turn and check its waits.
func (a *deliveryState) restore(sessionID string, d *dispatch) error {
	if err := a.storage.unmarkNotified(sessionID, d.messageIDs, d.noticeIDs); err != nil {
		return err
	}
	if err := a.restoreMembers(sessionID, d.members); err != nil {
		return err
	}
	if err := a.undoChat(sessionID, d.chat); err != nil {
		return err
	}
	return a.forget(d)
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
	d := a.delivery.takeDispatch(sessionID, dispatchID)
	if d == nil {
		return nil
	}
	if ok {
		if a.delivery.armed(sessionID) && strings.HasPrefix(sessionID, "codex:") {
			// After an interrupt Codex can hold the queued turn back until the user goes on: its
			// UserPromptSubmit says when it begins.
			return a.storage.setStatusIf(sessionID, "working", "idle")
		}
		return a.delivery.forget(d)
	}
	a.o.Logger.Printf("agents: wake %s of %s was not delivered (the client reported it failed or did not confirm it): its %d message(s) and %d notice(s) count as not announced and are delivered again", dispatchID, sessionID, len(d.messageIDs), len(d.noticeIDs))
	if err := a.delivery.restore(sessionID, d); err != nil {
		return err
	}
	if d.turn {
		a.delivery.undoTurn(sessionID, d)
		status := "idle"
		if a.hasActiveWait(sessionID) {
			status = "listening"
		}
		if err := a.storage.setStatusIf(sessionID, "working", status); err != nil {
			return err
		}
	}
	// A restored unread message may have expired while the client was trying
	// to deliver it. A waiter already on this session can run immediately.
	senders, _, err := a.storage.expireMessages(a.o.Clock.Now())
	if err != nil {
		return err
	}
	a.waiters.wake(append(senders, sessionID)...)
	return nil
}
