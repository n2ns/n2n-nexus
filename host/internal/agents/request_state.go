package agents

import (
	"context"
	"database/sql"
	"errors"

	"nexus/host/internal/api"
)

// What became of the requests of a program that lost its link (requestState in contract/errors.json).

type requestState struct {
	RequestID   string           `json:"requestId"`
	Kind        string           `json:"kind,omitempty"`
	State       string           `json:"state,omitempty"`
	MessageID   string           `json:"messageId,omitempty"`
	BroadcastID string           `json:"broadcastId,omitempty"`
	TaskID      string           `json:"taskId,omitempty"`
	Recipients  []recipientState `json:"recipients,omitempty"`
}

type recipientState struct {
	Session string `json:"session"`
	State   string `json:"state"`
}

// inboxState is the state of a message or a broadcast delivery for its sender. A session that was shown it has it.
const inboxState = "CASE WHEN notified_at IS NOT NULL OR status='read' THEN 'taken' WHEN status='expired' THEN 'expired' ELSE 'waiting' END"

func (a *Agents) stateOf(query string, args ...any) (id, state string, err error) {
	err = a.storage.db().QueryRowContext(bg, query, args...).Scan(&id, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "unknown", nil
	}
	return id, state, err
}

func (a *Agents) messageState(id string) (string, error) {
	to, state, err := a.stateOf("SELECT to_id,"+inboxState+" FROM agent_messages WHERE id=?", id)
	return a.settled(to, id, state), err
}

// settled: a delivery that its client has not confirmed can still be undone, and the message waits on (mu held).
// session is the recipient: the copies of a broadcast share its ID.
func (a *Agents) settled(session, id, state string) string {
	if state == "taken" && a.delivery.undecided(session, id) {
		return "waiting"
	}
	return state
}

// requestStates answers and follows the messages still waiting. Both happen under the lock, so no change is lost between them.
func (a *Agents) requestStates(ctx context.Context, w *api.Watch, caller *api.Caller, ids []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	session, err := a.callerSession(api.Call{Caller: caller}, false)
	if err != nil {
		return err
	}
	out := make([]requestState, len(ids))
	for i, id := range ids {
		if out[i], err = a.requestState(session, id); err != nil {
			return err
		}
	}
	w.Snapshot(map[string]any{"requests": out})
	for _, r := range out {
		if r.Kind == "send" && r.State == "waiting" {
			a.receipts.follow(r.MessageID, api.FrameOf(ctx).Link, func(state string) {
				w.Delta(map[string]string{"messageId": r.MessageID, "state": state})
			})
		}
	}
	return nil
}

func (a *Agents) requestState(session, requestID string) (requestState, error) {
	r := requestState{RequestID: requestID}
	var err error
	if r.MessageID, r.State, err = a.stateOf("SELECT id,"+inboxState+" FROM agent_messages WHERE from_id=? AND request_id=?", session, requestID); err != nil {
		return r, err
	}
	if r.MessageID != "" {
		r.Kind = "send"
		r.State, err = a.messageState(r.MessageID)
		return r, err
	}
	if r.TaskID, r.State, err = a.stateOf("SELECT id,'accepted' FROM tasks WHERE creator_id=? AND request_id=?", session, requestID); err != nil {
		return r, err
	}
	if r.TaskID != "" {
		r.Kind = "task"
		return r, nil
	}
	receipt, err := a.storage.requestedBroadcast(session, requestID)
	if err != nil || receipt == nil {
		return r, err
	}
	r.Kind, r.State, r.BroadcastID = "broadcast", "", receipt.ID
	for _, to := range receipt.Recipients {
		_, state, err := a.stateOf("SELECT to_id,"+inboxState+" FROM broadcast_deliveries WHERE broadcast_id=? AND to_id=?", receipt.ID, to.ID)
		if err != nil {
			return r, err
		}
		r.Recipients = append(r.Recipients, recipientState{to.ID, a.settled(to.ID, receipt.ID, state)})
	}
	return r, nil
}
