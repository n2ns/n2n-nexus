package agents

import (
	"database/sql"
	"encoding/json"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// receiptState has, for each message that waits for its recipient, the links to tell how it ends, by their
// number (api.Frame). A link follows a message once and until it ends, however often it asks.
type receiptState map[string]map[int64]func(state string)

func (r receiptState) follow(message string, link int64, tell func(state string)) {
	if r[message] == nil {
		r[message] = map[int64]func(string){}
	}
	if r[message][link] == nil {
		r[message][link] = tell
	}
}

// leave forgets a link that has ended.
func (r receiptState) leave(link int64) {
	for id, links := range r {
		delete(links, link)
		if len(links) == 0 {
			delete(r, id)
		}
	}
}

// followMessage tells the link that sent a message how it ends (receipt in contract/errors.json).
func (a *Agents) followMessage(c api.Call, m sent) error {
	follow := api.Follow(c.Ctx)
	if follow == nil {
		return nil
	}
	tell := func(state string) {
		follow(map[string]any{"receipt": map[string]string{"messageId": m.MessageID, "state": state}})
	}
	state, err := a.messageState(m.MessageID)
	if err != nil {
		return err
	}
	if state != "waiting" {
		tell(state)
		return nil
	}
	if m.To.Status == "working" {
		tell(state)
	}
	a.receipts.follow(m.MessageID, api.FrameOf(c.Ctx).Link, tell)
	return nil
}

// tellReceipts tells of the messages that have come to their end since (mu held).
func (a *Agents) tellReceipts() error {
	if len(a.receipts) == 0 {
		return nil
	}
	ids := make([]string, 0, len(a.receipts))
	for id := range a.receipts {
		ids = append(ids, id)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := a.storage.db().QueryContext(bg, "SELECT id,to_id,"+inboxState+" FROM agent_messages WHERE id IN (SELECT value FROM json_each(?))", string(raw))
	type message struct{ id, to, state string }
	list, err := store.Append([]message{}, rows, err, func(rows *sql.Rows) (message, error) {
		var m message
		return m, rows.Scan(&m.id, &m.to, &m.state)
	})
	if err != nil {
		return err
	}
	states := map[string]string{}
	for _, m := range list {
		states[m.id] = a.settled(m.to, m.id, m.state)
	}
	for id, links := range a.receipts {
		state, known := states[id]
		if state == "waiting" {
			continue
		}
		delete(a.receipts, id)
		if !known {
			continue
		}
		for _, tell := range links {
			tell(state)
		}
	}
	return nil
}
