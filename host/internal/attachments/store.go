// Package attachments owns uploaded files and publishes their metadata to module watchers.
package attachments

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"nexus/host/internal/clock"
	"nexus/host/internal/modules"
	"nexus/host/internal/store"
)

const (
	Module         = "nexus-attachments"
	maxUploads     = 8
	maxFiles       = 64
	maxStoredBytes = 512 << 20
)

// Invalid describes a request the caller can correct.
type Invalid string

func (e Invalid) Error() string { return string(e) }

type Upload struct {
	ID     string `json:"attachmentId"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type attachment struct {
	Upload
	Filename string `json:"filename"`
	Session  string `json:"session"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	SentAt   string `json:"sentAt"`
	MIME     string `json:"mimeType"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Chunk    int    `json:"chunkSize"`
	// InTurn: an image that a Turn lists, not one sent with send_file.
	InTurn bool `json:"inTurn,omitempty"`
}

// Pending uploads are private to the Host until a tool publishes them.
// Only metadata goes into the SQLite watch snapshot.
type Store struct {
	store   *store.Store
	clock   clock.Clock
	data    *modules.Data
	files   sync.RWMutex // exclude reads while deleting evicted files
	mu      sync.Mutex
	pending []pendingUpload
	active  int
}

func New(st *store.Store, clk clock.Clock, data *modules.Data) *Store {
	return &Store{store: st, clock: clk, data: data}
}

type pendingUpload struct {
	Upload
	expiry *time.Timer
}

func (d *Store) index(id string) int {
	return slices.IndexFunc(d.pending, func(p pendingUpload) bool { return p.ID == id })
}

// Caller holds d.mu. Publication keeps the file and drops only the timer.
func (d *Store) forget(i int) {
	d.pending[i].expiry.Stop()
	d.pending = slices.Delete(d.pending, i, i+1)
}

func (d *Store) file(id string) string {
	return filepath.Join(d.store.DataDir, "attachments", id)
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// A previous process may have stopped between writing the file and the metadata,
// or between removing the metadata and removing the file.
func (d *Store) prepareFiles() error {
	dir := d.file("")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !validID(id) || entry.IsDir() {
			continue
		}
		stored, err := d.hasFile(id)
		if err != nil {
			return err
		}
		if !stored {
			if err := os.Remove(d.file(id)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Store) hasFile(id string) (bool, error) {
	return store.Exists(d.store.DB.QueryRow("SELECT 1 FROM module_data WHERE module=? AND key=?", Module, "meta/"+id))
}

func (d *Store) reserve() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending == nil {
		if err := d.prepareFiles(); err != nil {
			return err
		}
		d.pending = make([]pendingUpload, 0, maxUploads)
	}
	if d.active >= maxUploads {
		return Invalid("Too many unfinished uploads")
	}
	d.active++
	return nil
}

// Upload streams the original bytes without blocking subscriptions or the agent coordinator.
func (d *Store) Upload(body io.Reader) (Upload, error) {
	var u Upload
	if err := d.reserve(); err != nil {
		return u, err
	}
	defer func() { d.mu.Lock(); d.active--; d.mu.Unlock() }()
	u.ID = uuid.NewString()
	path := d.file(u.ID)
	if err := receive(path, body, &u); err != nil {
		return u, err
	}
	d.mu.Lock()
	// A cancelled sender may never receive the receipt. Bound unclaimed
	// files separately so abandoned uploads cannot block further transfers.
	if len(d.pending) == maxUploads {
		os.Remove(d.file(d.pending[0].ID))
		d.forget(0)
	}
	expiry := time.AfterFunc(10*time.Minute, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if i := d.index(u.ID); i >= 0 {
			d.forget(i)
			os.Remove(path)
		}
	})
	d.pending = append(d.pending, pendingUpload{u, expiry})
	d.mu.Unlock()
	return u, nil
}

// Publish serializes publication and expiry, without holding the watch lock during image decoding.
func (d *Store) Publish(ctx context.Context, id, session, name, filename, text string) (any, error) {
	return d.publish(ctx, id, attachment{Session: session, Name: name, Filename: filename, Text: text})
}

// PublishInTurn publishes an image that the end of a turn links to.
func (d *Store) PublishInTurn(ctx context.Context, id, session, name, filename string) (attachment, error) {
	return d.publish(ctx, id, attachment{Session: session, Name: name, Filename: filename, InTurn: true})
}

func (d *Store) publish(ctx context.Context, id string, item attachment) (attachment, error) {
	filename := item.Filename
	if !validID(id) || strings.TrimSpace(filename) == "" || filename == "." || filename == ".." ||
		strings.ContainsAny(filename, "/\\:") || strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return item, Invalid("Expected an upload ID and a file name without directories")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.index(id)
	if i < 0 {
		var raw string
		err := d.store.DB.QueryRowContext(ctx, "SELECT value FROM module_data WHERE module=? AND key=?", Module, "meta/"+id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return item, err
		}
		var prev attachment
		if err == nil && json.Unmarshal([]byte(raw), &prev) == nil && prev.Session == item.Session && prev.Filename == filename && prev.Text == item.Text {
			return prev, nil
		}
		return item, Invalid("Upload not found, expired or already sent with different details")
	}
	item.Upload, item.Chunk = d.pending[i].Upload, chunkSize
	if err := d.inspect(&item); err != nil {
		return item, err
	}
	now := store.ISO(d.clock.Now())
	item.SentAt = store.Local(now)
	// The value says what it is, like what comes on the other watches.
	raw, err := json.Marshal(struct {
		attachment
		Type string `json:"type"`
		Way  string `json:"way"`
	}{item, "file", "media"})
	if err != nil {
		return item, err
	}
	d.files.Lock()
	defer d.files.Unlock()
	var removed []string
	err = d.data.Commit(ctx, func(tx *sql.Tx) ([]modules.Change, error) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO module_data(module,key,value,updated_at) VALUES(?,?,?,?)", Module, "meta/"+id, string(raw), now); err != nil {
			return nil, err
		}
		// Keep publication order even when the system clock moves backwards.
		rows, err := tx.QueryContext(ctx, `SELECT key FROM (
            SELECT key, row_number() OVER w AS position, sum(json_extract(value,'$.size')) OVER w AS bytes
            FROM module_data WHERE module=? WINDOW w AS (ORDER BY rowid DESC)
        ) WHERE position>? OR bytes>?`, Module, maxFiles, maxStoredBytes)
		removed, err = store.Append([]string{}, rows, err, store.ScanString)
		if err != nil {
			return nil, err
		}
		changes := make([]modules.Change, 0, len(removed)+1)
		for _, key := range removed {
			if _, err := tx.ExecContext(ctx, "DELETE FROM module_data WHERE module=? AND key=?", Module, key); err != nil {
				return nil, err
			}
			changes = append(changes, modules.Change{Module: Module, Key: key, Deleted: true})
		}
		return append(changes, modules.Change{Module: Module, Key: "meta/" + id, Value: raw}), nil
	})
	if err != nil {
		return item, err
	}
	d.forget(i)
	for _, key := range removed {
		if old, ok := strings.CutPrefix(key, "meta/"); ok && validID(old) {
			os.Remove(d.file(old))
		}
	}
	return item, nil
}
