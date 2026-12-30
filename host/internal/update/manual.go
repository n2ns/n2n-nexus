package update

import (
	"os"
	"path/filepath"
	"strings"
)

// manualFile in the data directory names the release that this host cannot upgrade to by itself.
const manualFile = "host-manual-update"

// noteManual records version for ManualVersion, or removes the record when version is "".
func noteManual(root, version string) error {
	path := filepath.Join(root, manualFile)
	if version == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(version+"\n"), 0o600)
}

// ManualVersion is the release newer than running that the last check found
// and that needs a manual upgrade, "" when there is none.
func ManualVersion(root, running string) string {
	raw, err := os.ReadFile(filepath.Join(root, manualFile))
	v := strings.TrimSpace(string(raw))
	if err != nil || !StableVersion(v) || !StableVersion(running) || compare(v, running) <= 0 {
		return ""
	}
	return v
}
