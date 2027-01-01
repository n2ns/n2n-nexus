package core

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"sync"
	"sync/atomic"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// All subscribers see the same active meetings, without joining them.
type meetingWatches struct {
	mu              sync.Mutex
	links           map[*api.Watch]bool
	last            json.RawMessage
	active, pending atomic.Bool
}

type meetingHead struct {
	ID           string  `json:"id"`
	Topic        string  `json:"topic"`
	Seat         *string `json:"seat"`
	DraftID      *int64  `json:"draftId"`
	MessageCount int64   `json:"messageCount"`
}

// The SQLite hook runs inside the write. The query waits for the single
// connection to become free, so neither a rollback nor a partial vote leaks.
func (c *Core) meetingsChanged() {
	w := &c.meetings
	if !w.active.Load() || !w.pending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.pending.Store(false)
		if len(w.links) == 0 {
			return
		}
		if err := c.publishMeetings(nil); err != nil {
			c.d.Logger.Printf("core: watch meetings: %v", err)
			for link := range w.links {
				link.End()
			}
		}
	}()
}

func (c *Core) watchMeetings(link *api.Watch) (func(), error) {
	w := &c.meetings
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.links == nil {
		w.links = map[*api.Watch]bool{}
	}
	w.active.Store(true)
	if err := c.publishMeetings(link); err != nil {
		w.active.Store(len(w.links) > 0)
		return nil, err
	}
	w.links[link] = true
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.links, link)
		if len(w.links) == 0 {
			w.active.Store(false)
			w.last = nil
		}
	}, nil
}

func (c *Core) publishMeetings(joining *api.Watch) error {
	rows, err := c.d.Store.DB.Query(`SELECT m.id,m.topic,m.seat_member_id,p.seq,
   (SELECT COUNT(*) FROM meeting_messages WHERE meeting_id=m.id)
   FROM meetings m LEFT JOIN meeting_messages p ON p.id=m.current_proposal_id
   WHERE m.status='active' ORDER BY m.created_at DESC,m.rowid DESC`)
	heads, err := store.Append([]meetingHead{}, rows, err, func(rows *sql.Rows) (meetingHead, error) {
		var h meetingHead
		return h, rows.Scan(&h.ID, &h.Topic, &h.Seat, &h.DraftID, &h.MessageCount)
	})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]any{"meetings": heads})
	if err != nil {
		return err
	}
	w := &c.meetings
	if !bytes.Equal(raw, w.last) {
		w.last = raw
		for link := range w.links {
			link.Delta(w.last)
		}
	}
	if joining != nil {
		joining.Snapshot(w.last)
	}
	return nil
}
