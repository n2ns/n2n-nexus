package update

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gofrs/flock"

	"nexus/host/internal/program"
	"nexus/host/internal/service"
)

func autoFile(root string) string { return filepath.Join(root, "host-auto-update") }

func HostAuto(root string) bool {
	b, err := os.ReadFile(autoFile(root))
	return err == nil && string(b) == "on\n"
}

func SetHostAuto(root string, on bool) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	state := "off\n"
	if on {
		state = "on\n"
	}
	return os.WriteFile(autoFile(root), []byte(state), 0600)
}

// Run out of process: the updater must outlive the Host it is replacing.
func WatchHost(exe, root string, done <-chan struct{}, logger *log.Logger) {
	if !Enabled() {
		return
	}
	exe = program.Console(exe)
	if runtime.GOOS == "windows" {
		// The previous image cannot be deleted until the updater itself exits.
		go func() {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Second):
			}
			lock := flock.New(filepath.Join(filepath.Dir(exe), ".nexus-component.lock"))
			if ok, err := lock.TryLock(); err == nil && ok {
				defer lock.Unlock()
				if _, err := os.Stat(exe); err == nil {
					_ = os.Remove(exe + ".nexus-previous")
					_ = os.Remove(exe + ".nexus-supervisor")
				}
			}
		}()
	}
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		var next time.Time
		for {
			if !HostAuto(root) {
				next = time.Time{}
			} else if time.Now().After(next) {
				cmd := exec.Command(exe, "auto-update", "startup", "--root", root)
				service.HideWindow(cmd)
				if err := cmd.Run(); err != nil {
					next = time.Now().Add(time.Hour)
					logger.Print(fmt.Errorf("automatic Host update: %w", err))
				} else {
					next = time.Now().Add(24 * time.Hour)
				}
			}
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
}
