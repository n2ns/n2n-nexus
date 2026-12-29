package update

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	StateDisabled    = "disabled"
	StateIdle        = "idle"
	StateChecking    = "checking"
	StateAvailable   = "available"
	StateDownloading = "downloading"
	StateInstalling  = "installing"
	StateError       = "error"
)

const (
	updatesDirName = "updates"
	stateFileName  = "state.json"
	lockFileName   = "install.lock"
)

// Status is the persisted update state stored under <root>/updates/state.json.
type Status struct {
	State           string `json:"state"`
	Version         string `json:"version"`
	NotesZH         string `json:"notesZh,omitempty"`
	NotesEN         string `json:"notesEn,omitempty"`
	File            string `json:"file,omitempty"`
	Size            int64  `json:"size,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	Error           string `json:"error"`
	CheckedAt       int64  `json:"checkedAt,omitempty"`
	NotifiedVersion string `json:"notifiedVersion,omitempty"`
}

// Notes returns the localized release notes for zh.
func (s Status) Notes(zh bool) string {
	return NotesFor(Notes{ZH: s.NotesZH, EN: s.NotesEN}, zh)
}

// UpdatesDir returns the update working directory under root.
func UpdatesDir(root string) string {
	return filepath.Join(root, updatesDirName)
}

func stateFilePath(root string) string {
	return filepath.Join(UpdatesDir(root), stateFileName)
}

// LoadStatus reads the persisted update state for root.
// If this build has no releaseURL, it returns StateDisabled.
// If currentVersion is already >= the recorded newer version, stale downloads
// are removed and the state is reset to StateIdle.
func LoadStatus(root, currentVersion string) Status {
	if !Enabled() {
		return Status{State: StateDisabled}
	}
	raw, err := os.ReadFile(stateFilePath(root))
	if err != nil {
		return Status{State: StateIdle}
	}
	var st Status
	if err := json.Unmarshal(raw, &st); err != nil {
		return Status{State: StateIdle}
	}
	switch st.State {
	case StateIdle, StateChecking, StateAvailable, StateDownloading, StateInstalling, StateError:
	default:
		st.State = StateIdle
	}
	if st.Version != "" {
		if cmp, ok := CompareVersion(st.Version, currentVersion); ok && cmp <= 0 {
			cleanupInstaller(root, st.File)
			st = Status{
				State:           StateIdle,
				CheckedAt:       st.CheckedAt,
				NotifiedVersion: st.NotifiedVersion,
			}
			_ = SaveStatus(root, st)
		}
	}
	return st
}

// SaveStatus atomically writes st to <root>/updates/state.json.
func SaveStatus(root string, st Status) error {
	dir := UpdatesDir(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	enc := json.NewEncoder(tmp)
	enc.SetEscapeHTML(false)
	err = enc.Encode(st)
	closeErr := tmp.Close()
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if err := os.Rename(tmpPath, stateFilePath(root)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// MarkNotified records that the user was already notified about ver so the
// tray shows a prompt at most once per version.
func MarkNotified(root, currentVersion, ver string) error {
	st := LoadStatus(root, currentVersion)
	if st.State == StateDisabled {
		return nil
	}
	st.NotifiedVersion = ver
	return SaveStatus(root, st)
}

// The standalone updater also stores preferences and pending service requests
// in this directory. Only remove the installer named by the completed update.
func cleanupInstaller(root, name string) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return
	}
	switch filepath.Ext(name) {
	case ".exe", ".pkg":
		file := filepath.Join(UpdatesDir(root), name)
		_ = os.Remove(file)
		_ = os.Remove(file + ".part")
	}
}
