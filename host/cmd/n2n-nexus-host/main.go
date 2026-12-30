// Command n2n-nexus-host runs the n2n-nexus host: by default as a tray
// program, with `serve` in the foreground without a user interface.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/service"
	"nexus/host/internal/testhooks"
	"nexus/host/internal/tray"
)

// version is set at build time: -ldflags "-X main.version=0.9.0".
var version = "dev"

const usage = `usage:
  n2n-nexus-host [--root <dir>]                    tray (default)
  n2n-nexus-host serve [--host <addr>] [--port <port>] [--root <dir>] [--supervise [--log-dir <dir>]]
  n2n-nexus-host service install|uninstall|status [--host <addr>] [--port <port>] [--root <dir>]
  n2n-nexus-host autostart on|off [--root <dir>]
  n2n-nexus-host install [--dir <dir>]             Windows, macOS: install or upgrade from this release folder
  n2n-nexus-host install --if-absent [--dir <dir>] install unless this computer has a host; prints one line of JSON
  n2n-nexus-host relay pair|status [--root <dir>]   pair reads the pairing code of one relay from standard input
  n2n-nexus-host relay off [--root <dir>] [<address of the relay>]   without the address: all relays
  n2n-nexus-host pair [--root <dir>]
  n2n-nexus-host control status|pair|lan|autostart|relay-pair|relay-off|update-check|update-install [--root <dir>]
  n2n-nexus-host auto-update check|off|status
  n2n-nexus-host auto-update run|on [--root <dir>]
  n2n-nexus-host version
`

func main() {
	args := os.Args[1:]
	if len(args) == 0 || (strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help") {
		root, code := parseTrayArgs(args)
		if code != 0 {
			os.Exit(code)
		}
		// Windows: the console build hands the tray to the GUI build next to it and returns.
		if launchTray(executable(), args) {
			fmt.Println("Started the n2n-nexus-host tray.")
			return
		}
		os.Exit(runTray(root))
	}
	// The Windows tray build has no console (-H=windowsgui): print to the
	// terminal it was started from, if any.
	attachConsole()
	cmd, args := args[0], args[1:]
	switch cmd {
	case "auto-update":
		os.Exit(autoUpdate(args))
	case "serve":
		os.Exit(serve(args))
	case "service":
		os.Exit(serviceCmd(args))
	case "autostart":
		os.Exit(autostart(args))
	case "install":
		os.Exit(install(args))
	case "relay":
		os.Exit(relayCmd(args, os.Stdin, os.Stdout, os.Stderr))
	case "pair":
		os.Exit(pairCmd(args, os.Stdout, os.Stderr))
	case "control":
		os.Exit(controlCmd(args, os.Stdin, os.Stdout, os.Stderr))
	case "version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n%s", cmd, usage)
		os.Exit(2)
	}
}

func parseTrayArgs(args []string) (string, int) {
	if len(args) == 0 {
		return "", 0
	}
	fs := flag.NewFlagSet("n2n-nexus-host", flag.ContinueOnError)
	root := fs.String("root", "", "data directory (default: NEXUS_ROOT, then the platform data directory)")
	if err := fs.Parse(args); err != nil {
		attachConsole()
		return "", 2
	}
	if fs.NArg() > 0 {
		attachConsole()
		fmt.Fprintf(os.Stderr, "unexpected argument %q\n%s", fs.Arg(0), usage)
		return "", 2
	}
	return *root, 0
}

func executable() string {
	exe, err := service.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return exe
}

func runTray(root string) int {
	dataDir := config.DataDir()
	autostartRoot := ""
	if root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			attachConsole()
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		dataDir = abs
		autostartRoot = abs
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return 1
	}
	err := tray.Run(tray.Options{
		Version:                version,
		DataDir:                dataDir,
		LogDir:                 config.LogDir(),
		Exe:                    trayExecutable(executable()),
		AutostartRoot:          autostartRoot,
		ServiceUpdateRequested: trayServiceUpdateRecovery(),
	}, startHostUpdate)
	if err != nil {
		attachConsole()
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// serve runs the host in the foreground until SIGINT / SIGTERM; with
// --supervise it runs `serve` with the other flags as a child instead,
// restarting it 5 s after it exits, and logs to host.log in --log-dir.
func serve(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	hostFlag := fs.String("host", "", "address to listen on (default: settings.json, then 127.0.0.1)")
	port := fs.Int("port", -1, fmt.Sprintf("port to listen on, 0 for any free port (default: settings.json, then %d)", config.Defaults().Port))
	root := fs.String("root", "", "data directory (default: NEXUS_ROOT, then the platform data directory)")
	supervise := fs.Bool("supervise", false, "run serve as a child process and restart it 5 s after it exits")
	logDir := fs.String("log-dir", "", "directory of host.log for --supervise (default: the platform log directory)")
	var test testhooks.Options
	testhooks.RegisterFlags(fs, &test)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "serve: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *supervise {
		dir := *logDir
		if dir == "" {
			dir = config.LogDir()
		}
		return superviseServe(fs, dir)
	}
	logger := host.NewLogger(os.Stderr)
	dataDir := *root
	if dataDir == "" {
		dataDir = config.DataDir()
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		logger.Print(err)
		return 1
	}
	supervisor, _ := strconv.Atoi(os.Getenv(host.SupervisorEnv))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	if supervisor > 0 {
		service.WatchSupervisor(supervisor, func() { stop <- syscall.SIGTERM })
	}
	launchPath := executable()
	firstStart := true
	for {
		started := time.Now() // before the settings load: restart requests from now on are for this serve
		settings, err := config.LoadSettings(dataDir)
		if err != nil {
			logger.Print(err)
			return 1
		}
		// On an in-process restart triggered by settings.json (e.g. `control lan`),
		// reload the host from settings.json instead of re-applying the initial --host flag.
		if firstStart {
			settings.Override(*hostFlag, *port)
		} else {
			settings.Override("", *port)
		}
		h, err := host.Start(host.Options{Version: version, DataDir: dataDir, Settings: settings, Logger: logger, Test: test, SupervisorPID: supervisor})
		if err != nil {
			logger.Print(err)
			return 1
		}
		// The conformance harness reads the port from this line.
		logger.Print(host.ReadyLine(version, h))
		if firstStart {
			if dispatchServiceUpdate(supervisor) {
				launchUpdateWorker("service-start", dataDir, logger)
			} else {
				startHostUpdate(dataDir, logger)
			}
		}
		firstStart = false
		logger.Printf("data: %s", dataDir)
		restart := make(chan struct{})
		done := make(chan struct{})
		upgrade := make(chan struct{})
		h.WatchUpgrade(dataDir, done, func() { close(upgrade) })
		host.WatchRestart(dataDir, started, time.Second, done, func() { close(restart) })
		select {
		case <-stop:
			close(done)
			logger.Print("shutting down")
			h.Stop()
			return 0
		case <-testhooks.Shutdown():
			close(done)
			logger.Print("shutting down")
			h.Stop()
			return 0
		case <-upgrade:
			close(done)
			h.Stop()
			if supervisor == 0 {
				if err := service.Relaunch(launchPath); err != nil {
					logger.Print(err)
					return 1
				}
			}
			return 0
		case <-restart:
			close(done)
			logger.Print("restart requested")
			h.Stop()
			if supervisor > 0 {
				return 0
			}
			// Foreground serve reloads settings.json in-process.
		}
	}
}

// superviseServe runs `serve` with every flag given except --supervise, logging to logDir.
func superviseServe(fs *flag.FlagSet, logDir string) int {
	childArgs := []string{"serve"}
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "supervise" {
			childArgs = append(childArgs, "--"+f.Name+"="+f.Value.String())
		}
	})
	logs := host.LogWriter(logDir)
	defer logs.Close()
	logger := host.NewLogger(logs)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	exe := executable()
	logger.Printf("supervise: %s %v (PID %d)", exe, childArgs, os.Getpid())
	_ = service.Supervise(ctx, service.SuperviseOptions{Exe: exe, Args: childArgs, Out: logs, Logger: logger, Delay: service.RestartDelay})
	logger.Print("supervise: stopped")
	return 0
}

func serviceCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	action, args := args[0], args[1:]
	fs := flag.NewFlagSet("service "+action, flag.ContinueOnError)
	o := service.Options{Out: os.Stdout}
	fs.StringVar(&o.Host, "host", "", "address the service listens on (written to settings.json)")
	fs.IntVar(&o.Port, "port", -1, "port the service listens on (written to settings.json)")
	fs.StringVar(&o.Root, "root", "", "data directory (default: NEXUS_ROOT, then the platform data directory)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "service %s: unexpected argument %q\n", action, fs.Arg(0))
		return 2
	}
	o.Exe = executable()
	var err error
	switch action {
	case "install":
		err = service.Install(o)
	case "uninstall":
		err = service.Uninstall(o)
	case "status":
		err = service.Status(o)
	default:
		fmt.Fprintf(os.Stderr, "unknown service action %q\n%s", action, usage)
		return 2
	}
	if errors.Is(err, service.ErrNotElevated) {
		fmt.Fprintf(os.Stderr, "service %s %s: open a terminal as administrator (Windows) or use sudo (macOS, Linux) and run it again.\n", action, err)
		return 1
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "service %s failed: %v\n", action, err)
		return 1
	}
	return 0
}

// installAnswer is the one line that `install --if-absent` prints on standard output.
type installAnswer struct {
	OK         bool   `json:"ok"`
	Result     string `json:"result"` // installed or present
	Version    string `json:"version"`
	Executable string `json:"executable"`
}

// install installs or upgrades the programs next to this one.
func install(args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	dir := fs.String("dir", "", `where to install (default: %LOCALAPPDATA%\Programs\N2N Nexus on Windows, ~/Applications/N2N Nexus on macOS)`)
	ifAbsent := fs.Bool("if-absent", false, "do nothing when this computer has a host; print one line of JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "install: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	o := service.SelfInstallOptions{Exe: executable(), Dir: *dir, Out: os.Stdout, MigrateUpdateRoot: migrateUpdateRoot}
	if *ifAbsent {
		o.Out = os.Stderr
		found, installed, err := service.InstallIfAbsent(o)
		if err != nil {
			return writeControlErr(os.Stdout, err)
		}
		result := "present"
		if installed {
			result = "installed"
		}
		return writeControlJSON(os.Stdout, 0, installAnswer{true, result, found.Version, found.Executable})
	}
	if err := service.SelfInstall(o); err != nil {
		fmt.Fprintf(os.Stderr, "install: %v\n", err)
		return 1
	}
	return 0
}

func autostart(args []string) int {
	pos, root, err := extractRootFlag(args)
	if err == nil && (len(pos) != 1 || (pos[0] != "on" && pos[0] != "off")) {
		err = errors.New("expected on or off")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "autostart: %v\n", err)
		return 2
	}
	if root != "" {
		root, err = filepath.Abs(root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "autostart %s: %v\n", pos[0], err)
			return 1
		}
	}
	on := pos[0] == "on"
	where, err := service.SetAutostartChoice(trayExecutable(executable()), root, on)
	if err != nil {
		fmt.Fprintf(os.Stderr, "autostart %s: %v\n", pos[0], err)
		return 1
	}
	if on {
		fmt.Printf("The tray starts at login (%s).\n", where)
	} else {
		fmt.Printf("The tray no longer starts at login (%s).\n", where)
	}
	return 0
}
