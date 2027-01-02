package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// Where the work of a session came from: the phone whose words or task it has, or a computer. A task keeps it, so
// that a session with work of two phones calls the right one when a report brings it back to the work of the first.

// learnPhone keeps from which phone a direct client speaks as this session. What the phone leaves at the relay
// comes without its link.
func (a *Agents) learnPhone(session, client string, f api.Frame) {
	if f.Device == "" || !a.isDirect(client) {
		return
	}
	_, err := a.storage.db().ExecContext(bg, `INSERT INTO phone_sessions(session_id,device) VALUES(?,?)
		ON CONFLICT(session_id) DO UPDATE SET device=excluded.device WHERE device!=excluded.device`, session, f.Device)
	a.logErr("phone of a session", err)
}

// optional is the one string of a query, "" and false without a row.
func optional(row *sql.Row) (string, bool, error) {
	var s string
	err := row.Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return s, err == nil, err
}

func phoneOf(q querier, session string) (string, bool, error) {
	return optional(q.QueryRowContext(bg, "SELECT device FROM phone_sessions WHERE session_id=?", session))
}

func originOf(q querier, session string) (string, error) {
	device, _, err := optional(q.QueryRowContext(bg, "SELECT device FROM session_origins WHERE session_id=?", session))
	return device, err
}

func (a *conversationStore) setOrigin(session, device string) error {
	_, err := a.db().ExecContext(bg, "INSERT INTO session_origins(session_id,device) VALUES(?,?) ON CONFLICT(session_id) DO UPDATE SET device=excluded.device", session, device)
	return err
}

// typedOrigin: the user typed at a computer. With a question open that is about its work, else it is new work.
func (a *conversationStore) typedOrigin(session string) error {
	device, _, err := optional(a.db().QueryRowContext(bg, "SELECT device FROM user_events WHERE session_id=? AND asked=1 ORDER BY at DESC,rowid DESC LIMIT 1", session))
	if err != nil {
		return err
	}
	return a.setOrigin(session, device)
}

// gatherWork is gather without the work of another phone than the one whose turn it is: that waits for the end of the
// turn, since nothing tells which of them a question or a request for a call in a shared turn is about. begins: the
// batch begins a turn, and its first message says whose.
func (a *deliveryState) gatherWork(session string, all, capped, begins bool) (batch, error) {
	b, err := a.gather(session, all, capped)
	if err != nil || len(b.messages)+len(b.earlier) == 0 {
		return b, err
	}
	later, err := a.storage.otherWork(session, slices.Concat(b.earlier, b.messages), begins)
	if err != nil {
		return b, err
	}
	other := func(m *message) bool { return later[m.ID] }
	b.messages, b.earlier = slices.DeleteFunc(b.messages, other), slices.DeleteFunc(b.earlier, other)
	return b, nil
}

// otherWork names the messages that are about the work of another phone. A computer and the primary phone are one
// place, and work from a computer is no other work while there is no primary phone.
func (a *conversationStore) otherWork(session string, messages []*message, begins bool) (map[string]bool, error) {
	primary, err := primaryPhone(a.db())
	if err != nil {
		return nil, err
	}
	var at string
	if !begins {
		origin, known, err := optional(a.db().QueryRowContext(bg, "SELECT device FROM session_origins WHERE session_id=?", session))
		if err != nil {
			return nil, err
		}
		if known {
			at = targetOf(origin).at(primary)
		}
	}
	later := map[string]bool{}
	for _, m := range messages {
		origin, known, err := a.originOfMessage(session, m)
		if err != nil {
			return nil, err
		}
		if !known {
			continue
		}
		switch to := targetOf(origin).at(primary); {
		case to == "" || to == at:
		case at == "":
			at = to
		default:
			later[m.ID] = true
		}
	}
	return later, nil
}

// messageOrigin keeps where the work of a message that the session gets came from. One of another session about no
// task changes nothing.
func (a *conversationStore) messageOrigin(session string, m *message) error {
	device, known, err := a.originOfMessage(session, m)
	if err != nil || !known {
		return err
	}
	return a.setOrigin(session, device)
}

func (a *conversationStore) originOfMessage(session string, m *message) (device string, known bool, err error) {
	db := a.db()
	if m.Report != nil {
		var r struct {
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal([]byte(*m.Report), &r); err != nil {
			return "", false, err
		}
		return optional(db.QueryRowContext(bg, "SELECT device FROM call_work WHERE task_id=?", r.TaskID))
	}
	if m.Assignment {
		return optional(db.QueryRowContext(bg, "SELECT w.device FROM call_work w JOIN task_dispatches d ON d.task_id=w.task_id WHERE d.message_id=?", m.ID))
	}
	if m.Said != nil && m.Said.Answers != "" {
		if device, known, err = optional(db.QueryRowContext(bg, "SELECT device FROM user_events WHERE session_id=?1 AND (id=?2 OR turn_id=?2) ORDER BY at DESC LIMIT 1", session, m.Said.Answers)); known || err != nil {
			return device, known, err
		}
	}
	if device, known, err = phoneOf(db, m.FromID); known || err != nil || !m.ReplyInWindow {
		return device, known, err
	}
	// A program of the user on a computer.
	return "", true, nil
}

// samePlace: work from these two goes to the same phone. A computer stands for the primary phone, and for any while
// there is none.
func samePlace(primary, one, other string) bool {
	a, b := targetOf(one).at(primary), targetOf(other).at(primary)
	return a == "" || b == "" || a == b
}

// devicesOf lists the devices that a query finds and that are in the same place as origin.
func devicesOf(tx *sql.Tx, origin, query string, args ...any) ([]string, error) {
	primary, err := primaryPhone(tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(query, args...)
	devices, err := store.Append(nil, rows, err, store.ScanString)
	return slices.DeleteFunc(devices, func(device string) bool { return !samePlace(primary, device, origin) }), err
}

// callTargets are the devices to call for these requests. The phone that gets the call for the work of a computer
// too is called once.
func callTargets(tx *sql.Tx, devices []string) ([]string, error) {
	list := slices.Clone(devices)
	if len(list) < 2 {
		return list, nil
	}
	primary, err := primaryPhone(tx)
	if primary == "" || slices.Contains(list, primary) {
		list = slices.DeleteFunc(list, func(device string) bool { return device == "" })
	}
	return list, err
}
