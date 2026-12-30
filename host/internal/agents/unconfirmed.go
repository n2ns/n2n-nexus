package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// A direct client confirms with WakeResult what it was handed: each wake, and
// the answers to the events and to read that it asked for with "confirm". What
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
}

// keep records the delivery d with what it marks, in one transaction (mu held).
func (a *Agents) keep(tx *sql.Tx, id string, d *dispatch) error {
	if !d.kept {
		return nil
	}
	raw, err := json.Marshal(keptDelivery{d.messageIDs, d.noticeIDs, d.members})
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
		if err := a.forget(&dispatch{id: r.dispatch, kept: true}); err != nil {
			return err
		}
		a.o.Logger.Printf("agents: the host ended before %s confirmed %s: its %d message(s) and %d notice(s) are delivered again", r.session, r.dispatch, len(k.MessageIDs), len(k.NoticeIDs))
	}
	return nil
}
