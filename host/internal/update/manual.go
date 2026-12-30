package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// manualFile in the data directory names the release that this host does not upgrade to by itself.
const manualFile = "host-manual-update"

// Manual is a release that is only installed when the user asks for it.
type Manual struct {
	Version string `json:"version"`
	// Failed says why the release did not start after an upgrade that was then
	// undone. It is "" when its protocol or database needs a manual upgrade.
	Failed string `json:"failed,omitempty"`
}

// noteManual records m for ManualUpdate, or removes the record when m has no version.
func noteManual(root string, m Manual) error {
	path := filepath.Join(root, manualFile)
	if m.Version == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// ManualUpdate is the release newer than running that this host does not
// upgrade to by itself, without a version when there is none.
func ManualUpdate(root, running string) Manual {
	raw, err := os.ReadFile(filepath.Join(root, manualFile))
	var m Manual
	if err != nil || json.Unmarshal(raw, &m) != nil || !StableVersion(m.Version) || !StableVersion(running) || compare(m.Version, running) <= 0 {
		return Manual{}
	}
	m.Failed = strings.TrimSpace(m.Failed)
	return m
}
