//go:build !darwin || cgo

package tray

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fyne.io/systray"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/program"
	"nexus/host/internal/service"
	"nexus/host/internal/update"
)

// Tests replace the menu loop and the removal of the Windows firewall rules.
var (
	runLoop     = func(a *app) { systray.Run(a.ready, a.exit) }
	removeRules = removeLAN
)

// quitOnSignal quits the tray, which stops the host, when the desktop session ends it.
func (a *app) quitOnSignal() {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		systray.Quit()
	}()
}

// control (a.mu held) reports whether the host answering at addr holds this
// data directory's lock, and then takes its state: the tray only controls it.
// The lock is read only once a host answers: reading takes a free lock for a
// moment, which a serve that is just starting would find taken.
func (a *app) control(addr string) bool {
	if addr == "" {
		return false
	}
	info, ok := service.Health(addr, time.Second)
	if !ok {
		return false
	}
	lock, err := host.ReadLock(a.o.DataDir)
	if err != nil || !lock.Held {
		return false
	}
	if own := lockAddr(lock); own != "" && own != addr {
		// Another host answers here; this data directory's listens elsewhere (serve --port).
		if info, ok = service.Health(own, time.Second); !ok {
			return false
		}
		addr = own
	}
	if a.external == "" {
		a.logger.Printf("a host (PID %d, %s) already answers on http://%s; the tray only controls it", lock.PID, lock.Role, addr)
	}
	a.external, a.holder, a.version, a.online = addr, lock, info.Version, info.Online
	a.lastErr, a.logged, a.ownerOf = nil, "", ""
	return true
}

// lockAddr is the address to probe the holder of lock on, "" when it recorded none.
func lockAddr(lock host.LockInfo) string {
	bind, port, err := net.SplitHostPort(lock.Address)
	if err != nil {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return ""
	}
	return service.HealthAddr(bind, n)
}

// relaunchRequested reports whether an updater asks this tray, by its PID, to
// start again as the program on disk. A running host watches for that itself;
// this is for a tray whose host does not start, such as after a failed upgrade.
func (a *app) relaunchRequested() bool {
	file := filepath.Join(a.o.DataDir, host.UpdateRestartFile)
	data, err := os.ReadFile(file)
	return err == nil && string(data) == strconv.Itoa(os.Getpid()) && os.Remove(file) == nil
}

// supervised (a.mu held) reports whether the controlled host is the background service's.
func (a *app) supervised() bool {
	return a.holder.Role == host.RoleSupervised || a.holder.Supervisor > 0
}

// gone (a.mu held) says why the controlled host does not answer.
func (a *app) gone() string {
	if a.supervised() {
		return a.t.ServiceDown
	}
	return a.t.HostGone
}

// fail (a.mu held) records why no host runs, in tray.log only when it changed.
func (a *app) fail(err error) {
	a.lastErr = err
	if err.Error() != a.logged {
		a.logged = err.Error()
		a.logger.Print(err)
	}
}

// foreignHost (a.mu held) is the error when the host answering at addr belongs to another data directory.
func (a *app) foreignHost(addr, version string) error {
	return fmt.Errorf(a.t.PortUsedByHost, a.settings.Port, version, a.portOwner(addr+" "+version))
}

// startError (a.mu held) explains why host.Start failed.
func (a *app) startError(err error) error {
	if service.PortInUse(err) {
		return fmt.Errorf(a.t.PortUsed, a.settings.Port, a.portOwner(strconv.Itoa(a.settings.Port)))
	}
	if lock, lockErr := host.ReadLock(a.o.DataDir); lockErr == nil && lock.Held {
		return fmt.Errorf(a.t.AlreadyRunning, lock.PID)
	}
	return err
}

// portOwner (a.mu held) is the program on the port, in brackets, or "". It is
// looked up once per problem: on Windows that starts PowerShell.
func (a *app) portOwner(problem string) string {
	if a.ownerOf != problem {
		a.ownerOf, a.owner = problem, ""
		if owner := service.PortOwner(a.settings.Port); owner != "" {
			a.owner = " (" + owner + ")"
		}
	}
	return a.owner
}

// watchRestart (a.mu held) restarts h on a request written after since (e.g.
// `n2n-nexus-host control lan on|off`), so that it reloads settings.json.
func (a *app) watchRestart(h *host.Host, since time.Time) {
	host.WatchRestart(a.o.DataDir, since, time.Second, a.stopRestartWatch, func() {
		go func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.h != h {
				return
			}
			a.restartHost()
			if a.h == h { // refused: h still waits for requests
				a.watchRestart(h, time.Now())
			}
			if a.status != nil {
				a.refresh()
			}
		}()
	})
}

// refuseRestart (a.mu held) tells the user why nothing was restarted.
func (a *app) refuseRestart(why string) {
	a.logger.Print(why)
	go notify(a.t.Tooltip, why)
}

// doRestart is the menu's Restart. A host in this tray restarts together with
// the tray, as the program on disk now: a package manager may have replaced it.
func (a *app) doRestart() {
	a.mu.Lock()
	relaunch := a.restartFromDisk()
	if !relaunch {
		a.refresh()
	}
	a.mu.Unlock()
	if relaunch {
		a.onUpdate() // not under a.mu: quitting takes it
	}
}

// restartFromDisk (a.mu held) reports whether the tray has to start again as
// the program on disk; a host running elsewhere it restarts itself.
func (a *app) restartFromDisk() bool {
	if _, err := config.LoadSettings(a.o.DataDir); err != nil {
		a.refuseRestart(fmt.Sprintf(a.t.SettingsWrong, err))
		return false
	}
	disk, err := diskVersion(a.o.Exe)
	if a.external != "" {
		a.restartHost()
		return err == nil && a.running() && a.supervised() && disk != a.o.Version
	}
	if err != nil {
		a.refuseRestart(fmt.Sprintf(a.t.NewProgramFails, a.o.Exe, err))
		return false
	}
	a.logger.Printf("restarting %s (version %s)", a.o.Exe, disk)
	return true
}

// diskVersion asks the program that a relaunch starts for its version.
func diskVersion(exe string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program.Console(exe), "version")
	service.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return "", errors.New("no version")
	}
	return v, nil
}

// addManualUpdate adds the line about a release that needs a manual upgrade, hidden until there is one.
func (a *app) addManualUpdate() {
	a.manualUpdate = systray.AddMenuItem("…", "")
	a.manualUpdate.Disable()
	a.manualUpdate.Hide()
}

// refreshManualUpdate (a.mu held) shows the release that the running host cannot upgrade to by itself.
func (a *app) refreshManualUpdate() {
	running := a.o.Version
	if a.external != "" && a.version != "" {
		running = a.version
	}
	if m := update.ManualUpdate(a.o.DataDir, running); m.Version != "" {
		text := a.t.UpdateByHand
		if m.Failed != "" {
			text = a.t.UpdateFailed
		}
		a.manualUpdate.SetTitle(fmt.Sprintf(text, m.Version))
		a.manualUpdate.Show()
	} else {
		a.manualUpdate.Hide()
	}
}
