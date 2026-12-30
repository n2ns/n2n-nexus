package modules

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"nexus/host/internal/store"
)

const (
	attachmentModule   = "nexus-attachments"
	MaxAttachmentBytes = 128 << 20
	chunkSize          = 1 << 20
	maxUploads         = 8
	maxFiles           = 64
	maxStoredBytes     = 512 << 20
)

// AttachmentError describes a request the caller can correct.
type AttachmentError string

func (e AttachmentError) Error() string { return string(e) }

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
}

// Pending uploads are private to the Host until a tool publishes them.
// Only metadata goes into the SQLite watch snapshot.
type attachmentStore struct {
	mu      sync.Mutex
	pending []pendingUpload
	active  int
}

type pendingUpload struct {
	Upload
	expiry *time.Timer
}

func (a *attachmentStore) index(id string) int {
	return slices.IndexFunc(a.pending, func(p pendingUpload) bool { return p.ID == id })
}

// Caller holds a.mu. Publication keeps the file and drops only the timer.
func (a *attachmentStore) forget(i int) {
	a.pending[i].expiry.Stop()
	a.pending = slices.Delete(a.pending, i, i+1)
}

func (d *Data) file(id string) string {
	return filepath.Join(d.store.DataDir, "attachments", id)
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// A previous process may have stopped between writing the file and the metadata,
// or between removing the metadata and removing the file.
func (d *Data) prepareFiles() error {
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

func (d *Data) hasFile(id string) (bool, error) {
	return store.Exists(d.store.DB.QueryRow("SELECT 1 FROM module_data WHERE module=? AND key=?", attachmentModule, "meta/"+id))
}

func (d *Data) reserve() error {
	a := &d.attachments
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		if err := d.prepareFiles(); err != nil {
			return err
		}
		a.pending = make([]pendingUpload, 0, maxUploads)
	}
	if a.active >= maxUploads {
		return AttachmentError("Too many unfinished uploads")
	}
	a.active++
	return nil
}

// Upload streams the original bytes without blocking subscriptions or the agent coordinator.
func (d *Data) Upload(body io.Reader) (Upload, error) {
	var u Upload
	if err := d.reserve(); err != nil {
		return u, err
	}
	a := &d.attachments
	defer func() { a.mu.Lock(); a.active--; a.mu.Unlock() }()
	u.ID = uuid.NewString()
	path := d.file(u.ID)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return u, err
	}
	h := sha256.New()
	u.Size, err = io.Copy(io.MultiWriter(file, h), body)
	if err == nil {
		err = file.Sync()
	}
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil || u.Size == 0 {
		os.Remove(path)
		var tooLarge *http.MaxBytesError
		var disk *os.PathError
		if errors.As(err, &tooLarge) || errors.As(err, &disk) {
			return u, err
		}
		return u, AttachmentError("Expected a complete, nonempty upload")
	}
	u.SHA256 = hex.EncodeToString(h.Sum(nil))
	a.mu.Lock()
	// A cancelled sender may never receive the receipt. Bound unclaimed
	// files separately so abandoned uploads cannot block further transfers.
	if len(a.pending) == maxUploads {
		os.Remove(d.file(a.pending[0].ID))
		a.forget(0)
	}
	expiry := time.AfterFunc(10*time.Minute, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if i := a.index(u.ID); i >= 0 {
			a.forget(i)
			os.Remove(path)
		}
	})
	a.pending = append(a.pending, pendingUpload{u, expiry})
	a.mu.Unlock()
	return u, nil
}

func (d *Data) inspect(item *attachment) error {
	file, err := os.Open(d.file(item.ID))
	if err != nil {
		return err
	}
	defer file.Close()
	var head [512]byte
	n, err := file.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		return err
	}
	item.MIME = http.DetectContentType(head[:n])
	if item.MIME == "video/webm" {
		item.MIME = webmType(file)
		return nil
	}
	if item.MIME == "image/png" || item.MIME == "image/jpeg" {
		cfg, _, err := image.DecodeConfig(file)
		if err == nil && cfg.Height > 0 && cfg.Width > 0 && cfg.Width <= 24_000_000/cfg.Height {
			if _, err = file.Seek(0, 0); err != nil {
				return err
			}
			if _, _, err = image.Decode(file); err == nil {
				item.Width, item.Height = cfg.Width, cfg.Height
				return nil
			}
		}
	}
	if item.MIME == "application/octet-stream" || strings.HasPrefix(item.MIME, "text/plain") {
		if byName := mime.TypeByExtension(filepath.Ext(item.Filename)); byName != "" {
			item.MIME = byName
		}
	}
	return nil
}

// PublishAttachment serializes publication and expiry, without holding the watch lock during image decoding.
func (d *Data) PublishAttachment(ctx context.Context, id, session, name, filename, text string) (any, error) {
	if !validID(id) || strings.TrimSpace(filename) == "" || filename == "." || filename == ".." ||
		strings.ContainsAny(filename, "/\\:") || strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return nil, AttachmentError("Expected an upload ID and a file name without directories")
	}
	a := &d.attachments
	a.mu.Lock()
	defer a.mu.Unlock()
	i := a.index(id)
	if i < 0 {
		var raw string
		err := d.store.DB.QueryRowContext(ctx, "SELECT value FROM module_data WHERE module=? AND key=?", attachmentModule, "meta/"+id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		var prev attachment
		if err == nil && json.Unmarshal([]byte(raw), &prev) == nil && prev.Session == session && prev.Filename == filename && prev.Text == text {
			return prev, nil
		}
		return nil, AttachmentError("Upload not found, expired or already sent with different details")
	}
	item := attachment{Upload: a.pending[i].Upload, Session: session, Name: name, Text: text, Filename: filename, Chunk: chunkSize}
	if err := d.inspect(&item); err != nil {
		return nil, err
	}
	now := store.ISO(d.clock.Now())
	item.SentAt = store.Local(now)
	raw, err := json.Marshal(item)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var removed []string
	err = d.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO module_data(module,key,value,updated_at) VALUES(?,?,?,?)", attachmentModule, "meta/"+id, string(raw), now); err != nil {
			return err
		}
		// Keep publication order even when the system clock moves backwards.
		rows, err := tx.QueryContext(ctx, `SELECT key FROM (
            SELECT key, row_number() OVER w AS position, sum(json_extract(value,'$.size')) OVER w AS bytes
            FROM module_data WHERE module=? WINDOW w AS (ORDER BY rowid DESC)
        ) WHERE position>? OR bytes>?`, attachmentModule, maxFiles, maxStoredBytes)
		removed, err = store.Append([]string{}, rows, err, store.ScanString)
		if err != nil {
			return err
		}
		for _, key := range removed {
			if _, err := tx.ExecContext(ctx, "DELETE FROM module_data WHERE module=? AND key=?", attachmentModule, key); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	a.forget(i)
	for _, key := range removed {
		if old, ok := strings.CutPrefix(key, "meta/"); ok && validID(old) {
			os.Remove(d.file(old))
		}
		d.tell(Change{Module: attachmentModule, Key: key, Deleted: true})
	}
	d.tell(Change{Module: attachmentModule, Key: "meta/" + id, Value: raw})
	return item, nil
}

// chunk serves a bounded read over the existing link, including through a relay.
func (d *Data) chunk(key string) (map[string]any, error) {
	id, part, ok := strings.Cut(strings.TrimPrefix(key, "file/"), "/")
	index, err := strconv.ParseUint(part, 10, 32)
	if !ok || !validID(id) || err != nil {
		return nil, badRequest("data: expected file/<attachmentId>/<chunk index>")
	}
	found, err := d.hasFile(id)
	missing := map[string]any{"found": false}
	if err != nil || !found || index >= MaxAttachmentBytes/chunkSize {
		return missing, err
	}
	file, err := os.Open(d.file(id))
	if errors.Is(err, os.ErrNotExist) {
		return missing, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	buf := make([]byte, chunkSize)
	n, err := file.ReadAt(buf, int64(index)*chunkSize)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if n == 0 {
		return missing, nil
	}
	return map[string]any{"found": true, "value": base64.StdEncoding.EncodeToString(buf[:n])}, nil
}
