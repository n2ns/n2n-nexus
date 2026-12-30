package host

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

// ErrTrayRunning says that a tray is already open for the data directory.
var ErrTrayRunning = errors.New("another tray is open for this data directory")

// trayLockFile is the single-instance lock of the tray of a data directory. A
// tray that only controls the background service does not hold host.lock. The
// system frees the lock when the tray ends, however it ends.
func trayLockFile(dataDir string) string { return filepath.Join(dataDir, "tray.lock") }

// AcquireTrayLock takes the tray lock of dataDir, or returns ErrTrayRunning.
func AcquireTrayLock(dataDir string) (*Lock, error) {
	file := trayLockFile(dataDir)
	fl := flock.New(file)
	ok, err := fl.TryLock()
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", file, err)
	}
	if !ok {
		return nil, ErrTrayRunning
	}
	if err := writeRecord(file, os.Getpid(), 0, RoleTray); err != nil {
		_ = fl.Unlock()
		return nil, err
	}
	return &Lock{fl: fl}, nil
}

// TrayPID is the PID of the tray that is open for dataDir, 0 when none is.
func TrayPID(dataDir string) (int, error) {
	file := trayLockFile(dataDir)
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	buf := make([]byte, 256)
	n, _ := f.ReadAt(buf, lockRecordOffset)
	f.Close()
	fl := flock.New(file)
	ok, err := fl.TryLock()
	if err != nil {
		return 0, err
	}
	if ok {
		return 0, fl.Unlock()
	}
	pid, _, _ := parseRecord(string(buf[:n]))
	return pid, nil
}
