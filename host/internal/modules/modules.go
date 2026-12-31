// Package modules keeps the data of modules: small programs such as a memory or
// reminders, which the programs that connect to the host load. The host knows none of them;
// it stores JSON values under the module's keys and tells the links that watch
// them about every change (GET /api/link, frame "data").
package modules

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"

	"nexus/host/internal/clock"
	"nexus/host/internal/store"
)

// Request is one operation on a module's data. Key is a prefix for list and watch ("" for everything).
type Request struct {
	Module string          `json:"module"`
	Op     string          `json:"op"`
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
}

// Item is one value.
type Item struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// Change is what a link that watches is told: the new value, or that the key was deleted.
type Change struct {
	Module  string          `json:"module"`
	Key     string          `json:"key"`
	Value   json.RawMessage `json:"value,omitempty"`
	Deleted bool            `json:"deleted,omitempty"`
}

// Watcher is one link. Notify must not block; it is called in the order of the changes.
type Watcher struct {
	Notify  func(Change)
	watches []watch
}

type watch struct{ module, prefix string }

// Data is the modules' data of one host.
type Data struct {
	store *store.Store
	clock clock.Clock
	// mu orders the writes, the answers and what the watchers are told.
	mu       sync.Mutex
	watchers map[*Watcher]bool
}

func New(st *store.Store, clk clock.Clock) *Data {
	return &Data{store: st, clock: clk, watchers: map[*Watcher]bool{}}
}

var moduleName = regexp.MustCompile(`^[a-z0-9-]{1,48}$`)

const maxKeyBytes = 300

// Commit orders a host-owned transaction and its notifications with watch snapshots.
// The callback returns changes in delivery order. A rollback delivers none.
func (d *Data) Commit(ctx context.Context, write func(*sql.Tx) ([]Change, error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var changes []Change
	if err := d.store.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		changes, err = write(tx)
		return err
	}); err != nil {
		return err
	}
	for _, c := range changes {
		d.tell(c)
	}
	return nil
}

// Do queues the answer before releasing the watch lock. The callback must not block.
func (d *Data) Do(w *Watcher, r Request, answer func(map[string]any, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	answer(d.do(w, r))
}

// Leave forgets a link that ended.
func (d *Data) Leave(w *Watcher) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.watchers, w)
}

type BadRequest string

func (b BadRequest) Error() string { return string(b) }

func Parse(raw []byte) (Request, error) {
	var r Request
	if json.Unmarshal(raw, &r) != nil || !moduleName.MatchString(r.Module) {
		return r, BadRequest("data: expected {module, op, key, value}; a module name has up to 48 lowercase letters, digits and hyphens")
	}
	if len(r.Key) > maxKeyBytes {
		return r, BadRequest("data: a key has at most 300 bytes")
	}
	if r.Key == "" && r.Op != "list" && r.Op != "watch" {
		return r, BadRequest("data: key is required")
	}
	return r, nil
}

func (d *Data) do(w *Watcher, r Request) (map[string]any, error) {
	// Keep transient notifications separate from persisted module state.
	if r.Op == "publish" && !strings.HasPrefix(r.Module, "live-") {
		return nil, BadRequest("data: publish requires a live- channel")
	}
	switch r.Op {
	case "get":
		var value string
		err := d.store.DB.QueryRow("SELECT value FROM module_data WHERE module = ? AND key = ?", r.Module, r.Key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return map[string]any{"found": false}, nil
		}
		return map[string]any{"found": true, "value": json.RawMessage(value)}, err
	case "put", "publish":
		if len(r.Value) == 0 {
			return nil, BadRequest("data: value is required")
		}
		// Presence changes and discovery replies are only meaningful to
		// current listeners. They must never become a stored snapshot.
		if r.Op == "publish" {
			d.tell(Change{Module: r.Module, Key: r.Key, Value: r.Value})
			return map[string]any{}, nil
		}
		_, err := d.store.DB.Exec(`INSERT INTO module_data (module, key, value, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(module, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			r.Module, r.Key, string(r.Value), store.ISO(d.clock.Now()))
		if err != nil {
			return nil, err
		}
		d.tell(Change{Module: r.Module, Key: r.Key, Value: r.Value})
		return map[string]any{}, nil
	case "delete":
		res, err := d.store.DB.Exec("DELETE FROM module_data WHERE module = ? AND key = ?", r.Module, r.Key)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			d.tell(Change{Module: r.Module, Key: r.Key, Deleted: true})
		}
		return map[string]any{}, nil
	case "list", "watch":
		items, err := d.list(r.Module, r.Key)
		if err != nil {
			return nil, err
		}
		if r.Op == "watch" {
			w.watches = append(w.watches, watch{r.Module, r.Key})
			d.watchers[w] = true
		}
		return map[string]any{"items": items}, nil
	}
	return nil, BadRequest("data: op is get, put, publish, delete, list or watch")
}

func (d *Data) list(module, prefix string) ([]Item, error) {
	rows, err := d.store.DB.Query("SELECT key, value FROM module_data WHERE module = ? AND substr(key, 1, length(?)) = ? ORDER BY key", module, prefix, prefix)
	return store.Append([]Item{}, rows, err, func(rows *sql.Rows) (Item, error) {
		var key, value string
		err := rows.Scan(&key, &value)
		return Item{key, json.RawMessage(value)}, err
	})
}

// tell passes a change to each link that watches it, once (mu held).
func (d *Data) tell(c Change) {
	for w := range d.watchers {
		for _, watched := range w.watches {
			if watched.module == c.Module && strings.HasPrefix(c.Key, watched.prefix) {
				w.Notify(c)
				break
			}
		}
	}
}
