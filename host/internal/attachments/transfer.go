package attachments

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	MaxBytes          = 128 << 20
	chunkSize         = 1 << 20
	TooLarge  Invalid = "File exceeds 128 MiB"
)

// receive streams the original bytes to disk and hashes them in the same pass.
func receive(path string, body io.Reader, u *Upload) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	u.Size, err = io.Copy(io.MultiWriter(file, h), io.LimitReader(body, MaxBytes+1))
	if err == nil && u.Size > 0 && u.Size <= MaxBytes {
		err = file.Sync()
	}
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil || u.Size == 0 || u.Size > MaxBytes {
		os.Remove(path)
		if u.Size > MaxBytes {
			return TooLarge
		}
		var disk *os.PathError
		if errors.As(err, &disk) {
			return err
		}
		return Invalid("Expected a complete, nonempty upload")
	}
	u.SHA256 = hex.EncodeToString(h.Sum(nil))
	return nil
}

// Chunk reads one file/<id>/<index> part. A nil slice means the part is absent.
// The JSON encoder on the outgoing link supplies the wire's base64 encoding.
func (d *Store) Chunk(key string) ([]byte, error) {
	id, part, ok := strings.Cut(strings.TrimPrefix(key, "file/"), "/")
	index, err := strconv.ParseUint(part, 10, 32)
	if !ok || !validID(id) || err != nil {
		return nil, Invalid("data: expected file/<attachmentId>/<chunk index>")
	}
	d.files.RLock()
	defer d.files.RUnlock()
	found, err := d.hasFile(id)
	if err != nil || !found || index >= MaxBytes/chunkSize {
		return nil, err
	}
	file, err := os.Open(d.file(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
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
		return nil, nil
	}
	return buf[:n], nil
}
