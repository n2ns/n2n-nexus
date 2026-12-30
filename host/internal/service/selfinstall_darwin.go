package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nexus/host/internal/host"
	"nexus/host/internal/program"
)

// DefaultInstallDir is where `install` puts the program: ~/Applications/N2N Nexus.
func DefaultInstallDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Applications", "N2N Nexus")
}

func installPlaces() []string {
	return []string{
		filepath.Join(DefaultInstallDir(), programName()),
		"/opt/homebrew/opt/n2n-nexus-host/bin/n2n-nexus-host",
		"/usr/local/opt/n2n-nexus-host/bin/n2n-nexus-host",
	}
}

// autostartProgram is the program that the tray's LaunchAgent starts and its --root, "" when there is none.
func autostartProgram() (program, root string) {
	path, _, err := autostartFile("", "")
	if err != nil {
		return "", ""
	}
	args, err := plistArguments(path)
	if err != nil || len(args) == 0 {
		return "", ""
	}
	if len(args) == 3 && args[1] == "--root" {
		root = args[2]
	}
	return args[0], root
}

// SelfInstall copies the program of an extracted release, replacing an
// installed one, and has the tray and the background service run it.
func SelfInstall(o SelfInstallOptions) error {
	if _, method := program.Stable(o.Exe); method == "brew" {
		return errors.New("Homebrew manages this host; upgrade it with brew or auto-update run")
	}
	dir, err := installDir(o.Dir)
	if err != nil {
		return err
	}
	target, srcDir := filepath.Join(dir, programName()), filepath.Dir(o.Exe)
	trays := traysRunning(target)
	if !program.Same(o.Exe, target) {
		trays = append(trays, traysRunning(o.Exe)...)
		if err := ReplacePrograms(srcDir, dir, []string{programName()}); err != nil {
			return err
		}
		_ = os.Remove(target + ".old")
	}
	fmt.Fprintf(o.Out, "Installed n2n-nexus-host into %s.\n", dir)
	for _, pid := range trays {
		if err := endProcess(pid); err != nil {
			return fmt.Errorf("end the previous tray (PID %d): %w; quit it from its menu and run install again", pid, err)
		}
		fmt.Fprintf(o.Out, "Ended the previous n2n-nexus-host tray (PID %d).\n", pid)
	}
	serviceRoot, err := RegisteredServiceRoot(target)
	if err != nil {
		return err
	}
	if serviceRoot != "" {
		// Its supervisor starts the host again from the new program.
		if err := host.RequestRestart(serviceRoot); err != nil {
			return fmt.Errorf("the background service still runs the previous version: %w", err)
		}
		fmt.Fprintln(o.Out, "Restarting the background service on this version.")
	}
	root, err := refreshAutostart(target, o.Out, dir, srcDir)
	if err != nil {
		return err
	}
	return startTray(target, root, o.Out)
}

// traysRunning lists the trays that run exe, not the serve processes of the service.
func traysRunning(exe string) []int {
	out, _ := run("ps", "-axww", "-o", "pid=,command=")
	var pids []int
	for _, line := range strings.Split(out, "\n") {
		id, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		pid, err := strconv.Atoi(id)
		args, ok := strings.CutPrefix(strings.TrimSpace(command), exe)
		if err == nil && ok && pid != os.Getpid() && (args == "" || strings.HasPrefix(args, " --root")) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// endProcess ends pid and waits until it is gone.
func endProcess(pid int) error {
	if err := StopPID(pid); err != nil {
		return err
	}
	for i := 0; i < 100; i++ {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return nil
		}
		if i == 50 {
			_ = KillPID(pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("it still runs")
}
