package agents

import (
	"context"
	"database/sql"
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
func (a *Agents) handOver(id string, d *dispatch, out map[string]any) map[string]any {
	if d == nil || out == nil {
		return out
	}
	out["dispatchId"] = d.id
	maps.Copy(out, d.items)
	d.items = nil
	if !d.kept {
		a.dispatches[id] = nil
	}
	a.dispatches[id] = append(a.dispatches[id], d)
	return out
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
		return a.keep(tx, id.ID, d)
	})
	if err != nil || d.chat == nil {
		return "", err
	}
	a.dispatches[id.ID] = append(a.dispatches[id.ID], d)
	return d.id, nil
}

func lateError(id string) error {
	return api.Errorf("This link is no longer the one of %s: it has started on another since", id)
}

// undoChat makes unread again what an answer that was not confirmed made read.
func (a *Agents) undoChat(id string, steps []cursors.Step) error {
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
func (a *Agents) keep(tx *sql.Tx, id string, d *dispatch) error {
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
func (a *Agents) forget(d *dispatch) error {
	if !d.kept {
		return nil
	}
	_, err := a.storage.db().ExecContext(bg, "DELETE FROM unconfirmed_deliveries WHERE dispatch_id = ?", d.id)
	return err
}

// undoKept undoes, before anything else, the deliveries that the last host
// could not settle, as LinkClosed does when only the link ends.
func (a *Agents) undoKept() error {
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
		if err := a.storage.unmarkNotified(r.session, k.MessageIDs, k.NoticeIDs); err != nil {
			return err
		}
		if err := a.restoreMembers(r.session, k.Members); err != nil {
			return err
		}
		if err := a.undoChat(r.session, k.Chat); err != nil {
			return err
		}
		if err := a.forget(&dispatch{id: r.dispatch, kept: true}); err != nil {
			return err
		}
		a.o.Logger.Printf("agents: the host ended before %s confirmed %s: its %d message(s) and %d notice(s) are delivered again", r.session, r.dispatch, len(k.MessageIDs), len(k.NoticeIDs))
	}
	return nil
}
