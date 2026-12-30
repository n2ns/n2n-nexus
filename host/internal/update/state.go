package update

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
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
	installLogName = "install.log" // written by the platform installer
	partSuffix     = ".part"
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

	Downloaded   int64        `json:"downloaded,omitempty"`   // while downloading
	InstallerPID int          `json:"installerPid,omitempty"` // while installing
	LastInstall  *LastInstall `json:"lastInstall,omitempty"`
}

// LastInstall is how the last installation that the updater started ended.
type LastInstall struct {
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Error   string `json:"error"` // for the user, empty when OK
}

// Details are the optional fields of the update status in contract/control.json, which sixer-update prints too.
type Details struct {
	Downloaded  *int64       `json:"downloaded,omitempty"`
	Total       *int64       `json:"total,omitempty"`
	LastInstall *LastInstall `json:"lastInstall,omitempty"`
}

// Details returns the optional fields for programs that show the update status.
func (s Status) Details() Details {
	d := Details{LastInstall: s.LastInstall}
	if s.State == StateDownloading {
		d.Downloaded, d.Total = &s.Downloaded, &s.Size
	}
	return d
}

// InstallFailed reports whether the state is that of an installation that did not finish.
func (s Status) InstallFailed() bool {
	return s.State == StateError && s.LastInstall != nil && !s.LastInstall.OK && s.Error == s.LastInstall.Error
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

// retryBusy tries again for a moment: on Windows the state file cannot be replaced while another program reads it,
// nor read while it is being replaced, and a window reads it during a download.
func retryBusy(do func() error) error {
	err := do()
	for try := 0; try < 20 && err != nil && !os.IsNotExist(err); try++ {
		time.Sleep(10 * time.Millisecond)
		err = do()
	}
	return err
}

func readStatus(root string) Status {
	var raw []byte
	err := retryBusy(func() (err error) {
		raw, err = os.ReadFile(stateFilePath(root))
		return err
	})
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
	return st
}

// LoadStatus reads the persisted update state for root.
// If this build has no releaseURL, it returns StateDisabled.
// Once the installer has ended, it records in LastInstall whether currentVersion is the installed version.
// If currentVersion is already >= the recorded newer version, stale downloads
// are removed and the state is reset to StateIdle.
func LoadStatus(root, currentVersion string, zh bool) Status {
	if !Enabled() {
		return Status{State: StateDisabled}
	}
	st := readStatus(root)
	if st.State == StateDownloading || st.State == StateInstalling {
		// Install holds the lock until it has recorded the installer it started.
		lock := flock.New(filepath.Join(UpdatesDir(root), lockFileName))
		if ok, err := lock.TryLock(); err != nil || !ok {
			return st
		}
		defer func() { _ = lock.Unlock() }()
		st = readStatus(root)
	}
	installed := false // currentVersion is the recorded version or a later one
	if cmp, ok := CompareVersion(st.Version, currentVersion); ok && cmp <= 0 {
		installed = true
	}
	switch {
	case st.State == StateInstalling && installerRunning(st.InstallerPID, filepath.Join(UpdatesDir(root), st.File)):
		return st
	case installed:
		last := st.LastInstall
		if st.State == StateInstalling {
			last = &LastInstall{Version: st.Version, OK: true}
		}
		cleanupInstaller(root, st.File)
		st = Status{
			State:           StateIdle,
			CheckedAt:       st.CheckedAt,
			NotifiedVersion: st.NotifiedVersion,
			LastInstall:     last,
		}
		_ = SaveStatus(root, st)
	case st.State == StateInstalling:
		st.State, st.InstallerPID = StateError, 0
		st.Error = installFailure(root, st.Version, currentVersion, zh)
		st.LastInstall = &LastInstall{Version: st.Version, Error: st.Error}
		_ = SaveStatus(root, st)
	case st.State == StateDownloading:
		// The program that downloaded it was ended.
		st = Status{
			State:           StateIdle,
			CheckedAt:       st.CheckedAt,
			NotifiedVersion: st.NotifiedVersion,
			LastInstall:     st.LastInstall,
		}
		_ = SaveStatus(root, st)
	}
	if last := st.LastInstall; last != nil && !last.OK {
		// The user has installed it in another way since.
		if cmp, ok := CompareVersion(last.Version, currentVersion); ok && cmp <= 0 {
			st.LastInstall = nil
			_ = SaveStatus(root, st)
		}
	}
	return st
}

// installFailure tells the user that the installer ended without installing version, with what its log says.
func installFailure(root, version, current string, zh bool) string {
	text := fmt.Sprintf("version %s was not installed; the installed version is still %s", version, current)
	if zh {
		text = fmt.Sprintf("版本 %s 没有安装成功，当前仍是 %s", version, current)
	}
	path := filepath.Join(UpdatesDir(root), installLogName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return text
	}
	// macOS: the last message of /usr/sbin/installer gives the reason.
	lines := strings.Split(string(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if reason, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "installer: "); ok {
			if zh {
				text += "：" + reason
			} else {
				text += ": " + reason
			}
			break
		}
	}
	if zh {
		return text + "（安装日志：" + path + "）"
	}
	return text + " (installation log: " + path + ")"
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
	if err := retryBusy(func() error { return os.Rename(tmpPath, stateFilePath(root)) }); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// MarkNotified records that the user was already notified about ver so the
// tray shows a prompt at most once per version.
func MarkNotified(root, currentVersion, ver string, zh bool) error {
	st := LoadStatus(root, currentVersion, zh)
	if st.State == StateDisabled {
		return nil
	}
	st.NotifiedVersion = ver
	return SaveStatus(root, st)
}

// The standalone updater also stores preferences and pending service requests
// in this directory. Only remove the installer named by the completed update, and unfinished downloads.
func cleanupInstaller(root, name string) {
	removeParts(root, "")
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return
	}
	switch filepath.Ext(name) {
	case ".exe", ".pkg":
		_ = os.Remove(filepath.Join(UpdatesDir(root), name))
	}
}

// removeParts deletes the unfinished downloads except the one named keep.
func removeParts(root, keep string) {
	entries, _ := os.ReadDir(UpdatesDir(root))
	for _, e := range entries {
		if e.Name() != keep && filepath.Ext(e.Name()) == partSuffix {
			_ = os.Remove(filepath.Join(UpdatesDir(root), e.Name()))
		}
	}
}
