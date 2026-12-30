//go:build !darwin || cgo

// Package tray is the default mode of n2n-nexus-host: a system tray icon that
// runs the host in-process, or only controls it when another one (the
// background service) already answers on the configured port.
package tray

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"fyne.io/systray"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/program"
	"nexus/host/internal/service"
	"nexus/host/internal/update"
)

// refreshInterval is how often the menu re-reads the session count and whether the service answers.
const refreshInterval = 5 * time.Second

// updateCheckInterval is how often the tray checks release.json in the background.
var updateCheckInterval = 24 * time.Hour

// restartWait bounds how long a restart in controller mode waits for the service to answer again.
var restartWait = 20 * time.Second

// notify shows the user a message outside the menu (notice); tests replace it.
var notify = notice

type app struct {
	o      Options
	t      texts
	zh     bool
	logger *log.Logger // tray.log

	mu               sync.Mutex
	h                *host.Host     // the in-process host, nil when not running here
	hostLogs         io.WriteCloser // host.log of the in-process host, nil when none
	external         string         // address of a host running elsewhere (controller mode), "" if none
	holder           host.LockInfo  // the lock of that host, as last read
	version          string         // the version of that host
	lastErr          error
	logged           string // the last failed start in tray.log
	owner, ownerOf   string // the program on the port, and for which problem it was looked up
	closed           bool   // the tray is quitting: it starts no host any more
	online           int    // agent sessions not offline, as last read
	settings         config.Settings
	stopRestartWatch chan struct{}
	checkUpdate      func(string, *log.Logger)
	onUpdate         func()
	stopUpdateLoop   chan struct{}
	updateStatus     update.Status

	manualUpdate *systray.MenuItem // "a new version needs a manual upgrade"

	status, address, sessions, lan, autostart, checkUpdateItem, installUpdateItem, restart *systray.MenuItem
}

// Run shows the tray until Quit; it blocks. The tray logs to tray.log; only
// a host it runs in-process (which then holds host.lock) writes host.log.
func Run(o Options, checkUpdate func(string, *log.Logger)) error {
	a, logs := newApp(o)
	defer logs.Close()
	if info, err := host.ReadLock(o.DataDir); err == nil && info.Held && info.Role == host.RoleTray {
		a.logger.Printf("the tray with PID %d already runs the host for %s", info.PID, o.DataDir)
		notify(a.t.Tooltip, a.t.AlreadyOpen)
		return nil
	}
	a.checkUpdate = checkUpdate
	relaunch := make(chan struct{}, 1)
	a.onUpdate = func() {
		select {
		case relaunch <- struct{}{}:
		default:
		}
		systray.Quit()
	}
	a.quitOnSignal()
	runLoop(a)
	// On macOS the loop ends without calling a.exit, on Windows while it still runs.
	a.exit()
	select {
	case <-relaunch:
		if config.Bundled() {
			return service.Relaunch(program.Console(o.Exe))
		}
		return service.Relaunch(o.Exe)
	default:
		return nil
	}
}

// newApp is the tray's state, logging to tray.log.
func newApp(o Options) (*app, io.Closer) {
	logs := host.TrayLogWriter(o.LogDir)
	zh := systemChinese()
	return &app{o: o, t: textsFor(zh), zh: zh, logger: host.NewLogger(logs)}, logs
}

func (a *app) ready() {
	// The tray starts at login by default (first run only; the menu toggle changes it).
	if err := service.EnsureAutostartDefaultWithRoot(a.o.Exe, a.o.AutostartRoot); err != nil {
		a.logger.Printf("start at login: %v", err)
	}
	systray.SetTemplateIcon(templatePNG(32), trayIcon())
	systray.SetTooltip(a.t.Tooltip)
	a.status = systray.AddMenuItem("…", "")
	a.status.Disable()
	a.address = systray.AddMenuItem("…", "")
	a.address.Disable()
	a.sessions = systray.AddMenuItem("…", "")
	a.sessions.Disable()
	a.addManualUpdate()
	systray.AddSeparator()
	logs := systray.AddMenuItem(a.t.OpenLogs, "")
	data := systray.AddMenuItem(a.t.OpenData, "")
	systray.AddSeparator()
	a.lan = systray.AddMenuItemCheckbox(a.t.LAN, "", false)
	a.autostart = systray.AddMenuItemCheckbox(a.t.Autostart, "", service.AutostartEnabled(a.o.Exe))
	var checkUpdateCh, installUpdateCh <-chan struct{}
	if update.Enabled() {
		systray.AddSeparator()
		a.checkUpdateItem = systray.AddMenuItem(a.t.CheckUpdates, "")
		checkUpdateCh = a.checkUpdateItem.ClickedCh
		a.installUpdateItem = systray.AddMenuItem(fmt.Sprintf(a.t.UpdateTo, ""), "")
		a.installUpdateItem.Hide()
		installUpdateCh = a.installUpdateItem.ClickedCh
	}
	systray.AddSeparator()
	a.restart = systray.AddMenuItem(a.t.Restart, "")
	quit := systray.AddMenuItem(a.t.Quit, "")

	a.mu.Lock()
	a.start()
	a.poll()
	a.refresh()
	if update.Enabled() {
		a.stopUpdateLoop = make(chan struct{})
		go a.updateLoop(a.stopUpdateLoop)
	}
	a.mu.Unlock()

	go func() {
		for range time.Tick(refreshInterval) {
			a.mu.Lock()
			a.poll()
			a.refresh()
			a.mu.Unlock()
		}
	}()

	go func() {
		for {
			select {
			case <-logs.ClickedCh:
				a.open(a.o.LogDir)
			case <-data.ClickedCh:
				a.open(a.o.DataDir)
			case <-a.lan.ClickedCh:
				a.toggleLAN()
			case <-a.autostart.ClickedCh:
				a.toggleAutostart()
			case <-checkUpdateCh:
				go a.checkForUpdate(true)
			case <-installUpdateCh:
				go a.installUpdate()
			case <-a.restart.ClickedCh:
				a.doRestart()
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func (a *app) exit() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if a.stopUpdateLoop != nil {
		close(a.stopUpdateLoop)
		a.stopUpdateLoop = nil
	}
	a.stopHost()
}

// stopHost (a.mu held) stops the in-process host, if any, and closes host.log.
func (a *app) stopHost() {
	if a.stopRestartWatch != nil {
		close(a.stopRestartWatch)
		a.stopRestartWatch = nil
	}
	if a.h != nil {
		a.h.Stop()
		a.h = nil
		a.logger.Print("stopped")
	}
	if a.hostLogs != nil {
		_ = a.hostLogs.Close()
		a.hostLogs = nil
	}
}

// start (a.mu held) loads the settings and either finds a running host or starts
// one here. After a failure poll calls it again.
func (a *app) start() {
	if a.closed {
		return
	}
	started := time.Now()
	a.lastErr, a.external = nil, ""
	s, err := config.LoadSettings(a.o.DataDir)
	a.settings = s
	if err != nil {
		a.fail(fmt.Errorf(a.t.SettingsWrong, err))
		return
	}
	if addr, v := findRunning(s); addr != "" {
		if !a.control(addr) {
			a.fail(a.foreignHost(addr, v))
		}
		return
	}
	logs := host.LogWriter(a.o.LogDir)
	hostLogger := host.NewLogger(logs)
	h, err := host.Start(host.Options{Version: a.o.Version, DataDir: a.o.DataDir, Settings: s, Logger: hostLogger, Role: host.RoleTray})
	if err != nil {
		_ = logs.Close()
		// A host of this data directory may listen on another port, or have only just started.
		if lock, lockErr := host.ReadLock(a.o.DataDir); lockErr != nil || !lock.Held || !a.control(lockAddr(lock)) {
			a.fail(a.startError(err))
		}
		return
	}
	a.logged, a.ownerOf = "", ""
	a.h, a.hostLogs = h, logs
	if !config.Bundled() && a.checkUpdate != nil {
		a.checkUpdate(a.o.DataDir, a.logger)
	}
	// Watch for restart requests (e.g. `n2n-nexus-host control lan on|off`) so the in-process host reloads settings.json.
	a.stopRestartWatch = make(chan struct{})
	if a.onUpdate != nil {
		h.WatchUpgrade(a.o.DataDir, a.stopRestartWatch, a.onUpdate)
		update.WatchHost(a.o.Exe, a.o.DataDir, a.stopRestartWatch, a.logger)
	}
	a.watchRestart(h, started)
	for _, l := range []*log.Logger{hostLogger, a.logger} {
		l.Print(host.ReadyLine(a.o.Version, h))
		l.Printf("data: %s", a.o.DataDir)
	}
}

// poll (a.mu held) reads the session count, and in controller mode whether the service answers.
func (a *app) poll() {
	if !config.Bundled() && a.o.ServiceUpdateRequested != nil {
		a.o.ServiceUpdateRequested(a.logger)
	}
	if update.Enabled() {
		a.loadUpdateStatus()
	}
	switch {
	case a.h != nil:
		n, err := a.h.OnlineSessions()
		if err != nil {
			a.logger.Printf("count sessions: %v", err)
			return
		}
		a.online = n
	case a.external != "":
		if a.control(a.external) {
			return
		}
		// The service may be back on other settings (service install --port, an edited file).
		if s, err := config.LoadSettings(a.o.DataDir); err == nil {
			a.settings = s
			if addr, v := findRunning(s); addr != "" {
				if !a.control(addr) {
					a.fail(a.foreignHost(addr, v))
				}
				return
			}
		}
		a.lastErr = errors.New(a.gone())
	default:
		a.start()
	}
}

// loadUpdateStatus (a.mu held) reads the update state, and tells the user once when an installation did not finish.
func (a *app) loadUpdateStatus() {
	before := a.updateStatus
	a.updateStatus = update.LoadStatus(a.o.DataDir, a.bundle(), a.zh)
	if a.updateStatus.InstallFailed() && !before.InstallFailed() {
		a.logger.Printf("update install: %s", a.updateStatus.Error)
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.UpdateFailed, a.updateStatus.Error))
	}
}

// running (a.mu held) reports whether a host answers: this tray's own, or the
// service's with no error since.
func (a *app) running() bool { return a.h != nil || (a.external != "" && a.lastErr == nil) }

// statusTitle (a.mu held) is the status line: running (and where), or not, and the version.
func (a *app) statusTitle() string {
	switch {
	case a.h != nil:
		return fmt.Sprintf(a.t.StatusRunning, a.o.Version)
	case !a.running():
		return fmt.Sprintf(a.t.StoppedVersion, a.t.StatusStopped, a.o.Version)
	case a.supervised():
		return fmt.Sprintf(a.t.StatusService, a.version)
	case a.holder.Role == host.RoleTray:
		return fmt.Sprintf(a.t.StatusOtherTray, a.version)
	}
	return fmt.Sprintf(a.t.StatusServe, a.version)
}

// tooltip (a.mu held) is the text over the icon: it says so when no host runs.
func (a *app) tooltip() string {
	if a.running() {
		return a.t.Tooltip
	}
	return a.t.Tooltip + " · " + a.t.StatusStopped
}

// addressURL (a.mu held) is the URL of a running host: the address it listens
// on, not the loopback address the tray probes a LAN host on; "" when none runs.
func (a *app) addressURL() string {
	switch {
	case a.h != nil:
		return "http://" + a.h.Addr.String()
	case !a.running():
		return ""
	}
	addr := a.external
	if _, port, err := net.SplitHostPort(a.external); err == nil && a.settings.Host != "" {
		addr = net.JoinHostPort(a.settings.Host, port)
	}
	return "http://" + addr
}

// addressTitle (a.mu held) is the line under the status: the URL, or the
// error when no host answers.
func (a *app) addressTitle() string {
	if !a.running() {
		if a.lastErr == nil {
			return ""
		}
		return a.lastErr.Error()
	}
	return a.addressURL()
}

// refresh (a.mu held) updates the menu from the state.
func (a *app) refresh() {
	systray.SetTooltip(a.tooltip())
	a.refreshManualUpdate()
	a.status.SetTitle(a.statusTitle())
	a.address.SetTitle(a.addressTitle())
	if a.running() {
		a.sessions.SetTitle(fmt.Sprintf(a.t.OnlineSessions, a.online))
		a.sessions.Show()
	} else {
		a.sessions.Hide()
	}
	if IsLAN(a.settings) {
		a.lan.Check()
	} else {
		a.lan.Uncheck()
	}
	if service.AutostartEnabled(a.o.Exe) {
		a.autostart.Check()
	} else {
		a.autostart.Uncheck()
	}
	a.refreshUpdateMenu()
}

// refreshUpdateMenu (a.mu held) updates the "Update to x.y.z" menu item from a.updateStatus.
func (a *app) refreshUpdateMenu() {
	if a.installUpdateItem == nil {
		return
	}
	if a.updateStatus.State == update.StateAvailable && a.updateStatus.Version != "" {
		a.installUpdateItem.SetTitle(fmt.Sprintf(a.t.UpdateTo, a.updateStatus.Version))
		a.installUpdateItem.Enable()
		a.installUpdateItem.Show()
	} else {
		a.installUpdateItem.Hide()
	}
}

func (a *app) updateLoop(stop <-chan struct{}) {
	a.checkForUpdate(false)
	ticker := time.NewTicker(updateCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			a.checkForUpdate(false)
		}
	}
}

// checkForUpdate checks release.json, updates menu state, and notifies the user
// at most once per version for background checks (always on manual checks).
func (a *app) checkForUpdate(manual bool) {
	if !update.Enabled() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := update.CheckAndSave(ctx, a.o.DataDir, a.bundle(), a.zh)

	a.mu.Lock()
	a.updateStatus = st
	if a.status != nil {
		a.refreshUpdateMenu()
	}
	a.mu.Unlock()

	if err != nil {
		a.logger.Printf("update check: %v", err)
		if manual {
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.UpdateFailed, st.Error))
		}
		return
	}
	if st.State == update.StateDownloading || st.State == update.StateInstalling {
		if manual {
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.UpdateFailed, update.LocalizeError(update.ErrInstallBusy, a.zh)))
		}
		return
	}
	if st.State == update.StateAvailable && st.Version != "" {
		shouldNotify := manual || st.NotifiedVersion != st.Version
		if st.NotifiedVersion != st.Version {
			_ = update.MarkNotified(a.o.DataDir, a.bundle(), st.Version, a.zh)
		}
		if shouldNotify {
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.UpdateAvailable, st.Version))
		}
		return
	}
	if manual {
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.UpdateUpToDate, a.bundle()))
	}
}

func (a *app) installUpdate() {
	if !update.Enabled() {
		return
	}
	st, err := update.Install(context.Background(), a.o.DataDir, a.bundle(), a.zh)

	a.mu.Lock()
	a.updateStatus = st
	if a.status != nil {
		a.refreshUpdateMenu()
	}
	a.mu.Unlock()

	if err != nil {
		a.logger.Printf("update install: %v", err)
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.UpdateFailed, update.LocalizeError(err, a.zh)))
	}
}

func (a *app) open(dir string) {
	if err := openFolder(dir); err != nil {
		a.logger.Printf("open %s: %v", dir, err)
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.Error, err))
	}
}

// restartHost (a.mu held) applies settings.json: it restarts the in-process
// host, or, in controller mode, asks the service's serve to restart (a request
// file in the data directory: the tray may not end a process of another logon
// session) so its supervisor starts it again with the new settings, and
// waits up to restartWait for it to answer. While the service exists the tray
// stays a controller: a host in-process would take the lock from the service.
// When the controlled host is gone for good, the host starts here. With a wrong
// settings.json nothing is stopped: the host could not start again.
func (a *app) restartHost() {
	s, err := config.LoadSettings(a.o.DataDir)
	if err != nil {
		a.refuseRestart(fmt.Sprintf(a.t.SettingsWrong, err))
		return
	}
	if a.external == "" {
		a.stopHost()
		a.start()
		return
	}
	info, err := host.ReadLock(a.o.DataDir)
	switch {
	case err == nil && !info.Held && a.supervised() && service.Running(a.holder.Supervisor):
		// Its supervisor is about to start serve again.
	case err == nil && !info.Held:
		a.start()
		return
	case err != nil || info.Supervisor == 0:
		go notify(a.t.Tooltip, a.t.RestartNoControl)
		return
	default:
		if err := host.RequestRestart(a.o.DataDir); err != nil {
			a.logger.Printf("restart request: %v", err)
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.Error, err))
			return
		}
		a.holder = info
		a.logger.Printf("asked serve PID %d to restart; its supervisor starts it again", info.PID)
	}
	a.settings = s // the service restarts with what settings.json says now
	a.mu.Unlock()
	addr := awaitService(a.o.DataDir, s, info.PID, restartWait)
	a.mu.Lock()
	if addr == "" {
		a.lastErr = errors.New(a.t.ServiceDown)
		a.logger.Printf("the service did not answer within %s of the restart", restartWait)
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.ServiceNotBack, int(restartWait/time.Second)))
		return
	}
	a.control(addr)
	a.logger.Printf("the service answers again on http://%s", addr)
}

// awaitService waits up to wait for a host other than oldPID to answer for
// dataDir and returns its address, or "". The lock is read only once a host
// answers, so the read never races the new serve for a free lock.
func awaitService(dataDir string, s config.Settings, oldPID int, wait time.Duration) string {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		addr, _ := findRunning(s)
		if addr == "" {
			continue
		}
		if info, err := host.ReadLock(dataDir); err == nil && info.Held && info.PID != oldPID {
			return addr
		}
	}
	return ""
}

func (a *app) toggleLAN() {
	a.mu.Lock()
	defer a.mu.Unlock()
	on := !IsLAN(a.settings)
	s, err := SetLAN(a.o.DataDir, on)
	if err != nil {
		a.logger.Print(err)
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.Error, err))
		a.refresh()
		return
	}
	a.settings = s
	a.logger.Printf("settings: host %s", s.Host)
	if on {
		if lanNeedsNotice {
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.FirewallNotice, s.Port, s.DiscoveryPort))
		} else if err := allowLAN(s.Port, s.DiscoveryPort); err != nil {
			a.logger.Printf("firewall: %v", err)
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.FirewallFailed, s.Port, s.DiscoveryPort, err))
		}
	}
	a.restartHost()
	if !on {
		if err := removeRules(s.Port, s.DiscoveryPort); err != nil {
			a.logger.Printf("firewall: %v", err)
			go notify(a.t.Tooltip, fmt.Sprintf(a.t.FirewallKept, s.Port, s.DiscoveryPort, err))
		}
	}
	a.refresh()
}

func (a *app) toggleAutostart() {
	a.mu.Lock()
	defer a.mu.Unlock()
	on := !service.AutostartEnabled(a.o.Exe)
	where, err := service.SetAutostartWithRoot(a.o.Exe, a.o.AutostartRoot, on)
	if err != nil {
		a.logger.Printf("autostart %s: %v", where, err)
		go notify(a.t.Tooltip, fmt.Sprintf(a.t.Error, err))
	}
	a.refresh()
}

func (a *app) bundle() string {
	if a.o.BundleVersion != "" {
		return a.o.BundleVersion
	}
	return a.o.Version
}
