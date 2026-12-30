package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"nexus/host/internal/api"
)

// taskWatches keeps the task lists of the links that watch them. The store
// reports each write to a row that list_tasks shows, whoever makes it, and one
// query then finds what changed for every link.
type taskWatches struct {
	// mu orders registration, snapshots and changes.
	mu sync.Mutex
	// links holds what each link has: its tasks as JSON by their IDs.
	links map[*api.TaskWatch]map[string]string
	// timer waits for the next deadline: an assigned task then reads as failed without a write.
	timer *time.Timer
	// active: a link watches. pending: a refresh will still query.
	active, pending atomic.Bool
}

// tasksChanged runs inside the write, on the only database connection. The
// refresh waits for that connection and so reads the committed state; writes
// that come before its query share it.
func (c *Core) tasksChanged() {
	if c.tasks.active.Load() && c.tasks.pending.CompareAndSwap(false, true) {
		go c.refreshTasks()
	}
}

func (c *Core) refreshTasks() {
	w := &c.tasks
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending.Store(false)
	if len(w.links) == 0 {
		return
	}
	if err := c.publishTasks(nil); err != nil {
		c.d.Logger.Printf("core: watch tasks: %v", err)
		for link := range w.links {
			link.End()
		}
	}
}

func (c *Core) watchTasks(link *api.TaskWatch) (func(), error) {
	w := &c.tasks
	w.mu.Lock()
	defer w.mu.Unlock()
	if link.Limit == 0 {
		link.Limit = defaultTaskLimit
	}
	if w.links == nil {
		w.links = map[*api.TaskWatch]map[string]string{}
	}
	w.links[link] = nil
	// Before the snapshot: a write that it misses must cause a refresh.
	w.active.Store(true)
	leave := func() {
		delete(w.links, link)
		if len(w.links) == 0 {
			w.active.Store(false)
			w.stopTimer()
		}
	}
	if err := c.publishTasks(link); err != nil {
		leave()
		return nil, err
	}
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		leave()
	}, nil
}

func (w *taskWatches) stopTimer() {
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

// publishTasks sends joining its snapshot and every other link what changed (mu held).
func (c *Core) publishTasks(joining *api.TaskWatch) error {
	w := &c.tasks
	limit := 0
	for link := range w.links {
		limit = max(limit, link.Limit)
	}
	var tasks []task
	var now time.Time
	err := c.d.Store.Tx(context.Background(), func(tx *sql.Tx) error {
		// Once the connection is ours: waiting for it can take time.
		now = c.d.Clock.Now()
		var err error
		tasks, err = queryTasks(tx, now, listTasksArgs{Limit: limit})
		return err
	})
	if err != nil {
		return err
	}
	items := make([]json.RawMessage, len(tasks))
	var next time.Time
	for i, t := range tasks {
		if items[i], err = json.Marshal(t); err != nil {
			return err
		}
		if t.Dispatch == nil || t.TTL == nil || (t.Status != "pending" && t.Status != "running") {
			continue
		}
		created, err := time.Parse(time.RFC3339Nano, t.CreatedAt)
		if err != nil {
			return err
		}
		if at := time.UnixMilli(created.UnixMilli() + *t.TTL); at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	for link, had := range w.links {
		n := min(link.Limit, len(tasks))
		has := make(map[string]string, n)
		upsert, removed := []json.RawMessage{}, []string{}
		for i, t := range tasks[:n] {
			has[t.ID] = string(items[i])
			if had[t.ID] != has[t.ID] {
				upsert = append(upsert, items[i])
			}
		}
		for id := range had {
			if _, ok := has[id]; !ok {
				removed = append(removed, id)
			}
		}
		w.links[link] = has
		if link == joining {
			link.Snapshot(map[string]any{"tasks": items[:n]})
		} else if len(upsert)+len(removed) > 0 {
			link.Delta(map[string]any{"upsert": upsert, "removed": removed})
		}
	}
	w.stopTimer()
	if !next.IsZero() {
		w.timer = time.AfterFunc(next.Sub(now), c.refreshTasks)
	}
	return nil
}
