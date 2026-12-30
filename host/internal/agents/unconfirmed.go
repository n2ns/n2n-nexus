package agents

import (
	"database/sql"
	"encoding/json"

	"nexus/host/internal/store"
)

// keptWake is the part of a dispatch that the database keeps until a direct
// client confirms it: a host that was killed could not undo it.
type keptWake struct {
	MessageIDs []string
	NoticeIDs  []int64
	Members    []memberState
}

// keepWake records the pending wake d of a direct client (mu held).
func (a *Agents) keepWake(id string, d *dispatch) error {
	raw, err := json.Marshal(keptWake{d.messageIDs, d.noticeIDs, d.members})
	if err != nil {
		return err
	}
	d.kept = true
	_, err = a.storage.db().ExecContext(bg, "INSERT OR REPLACE INTO unconfirmed_wakes (session_id, wake) VALUES (?, ?)", id, string(raw))
	return err
}

// forgetWake: the wake d is settled (mu held).
func (a *Agents) forgetWake(id string, d *dispatch) error {
	if d == nil || !d.kept {
		return nil
	}
	_, err := a.storage.db().ExecContext(bg, "DELETE FROM unconfirmed_wakes WHERE session_id = ?", id)
	return err
}

// undoKeptWakes undoes, before anything else, the wakes that the last host
// could not settle, as LinkClosed does when only the link ends.
func (a *Agents) undoKeptWakes() error {
	type row struct{ session, wake string }
	rows, err := a.storage.db().QueryContext(bg, "SELECT session_id, wake FROM unconfirmed_wakes")
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
		var r row
		return r, rows.Scan(&r.session, &r.wake)
	})
	if err != nil {
		return err
	}
	for _, r := range list {
		var w keptWake
		if err := json.Unmarshal([]byte(r.wake), &w); err != nil {
			return err
		}
		if err := a.storage.unmarkNotified(r.session, w.MessageIDs, w.NoticeIDs); err != nil {
			return err
		}
		if err := a.restoreMembers(r.session, w.Members); err != nil {
			return err
		}
		if err := a.forgetWake(r.session, &dispatch{kept: true}); err != nil {
			return err
		}
		a.o.Logger.Printf("agents: the host ended before %s confirmed its wake: %d message(s) and %d notice(s) are delivered again", r.session, len(w.MessageIDs), len(w.NoticeIDs))
	}
	return nil
}
