package host

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// hostIDFile in the data directory holds the hostId.
const hostIDFile = "host-id"

// ReadID returns the hostId, empty before the first start.
func ReadID(dataDir string) string {
	raw, _ := os.ReadFile(filepath.Join(dataDir, hostIDFile))
	id, err := uuid.Parse(strings.TrimSpace(string(raw)))
	if err != nil {
		return ""
	}
	return id.String()
}

// hostID is the random ID by which a paired device tells this host from
// others (GET /health). It is made at the first start and is no secret.
func hostID(dataDir string) (string, error) {
	path := filepath.Join(dataDir, hostIDFile)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if id, err := uuid.Parse(strings.TrimSpace(string(raw))); err == nil {
		return id.String(), nil
	}
	id := uuid.NewString()
	if err := os.WriteFile(path+".tmp", []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, os.Rename(path+".tmp", path)
}
