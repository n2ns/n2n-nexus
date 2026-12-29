package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"nexus/host/internal/config"
)

// DefaultInstallDir is where `install` puts the programs: %LOCALAPPDATA%\Programs\N2N Nexus.
func DefaultInstallDir() string {
	if config.Bundled() {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Nexus Next")
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "N2N Nexus")
}

// Only the standard destination takes over registrations from the old default.
func legacyInstallDir(dir string) string {
	if config.Bundled() || !strings.EqualFold(filepath.Clean(dir), DefaultInstallDir()) {
		return ""
	}
	return filepath.Join(filepath.Dir(dir), "n2n-nexus-host")
}

func legacyProgram(path, legacy, name string) bool {
	return legacy != "" && strings.EqualFold(filepath.Clean(strings.Trim(path, `"`)), filepath.Join(legacy, name))
}

// SelfInstall copies an extracted release and switches registered service
// and tray paths. Only a default install takes over the previous default.
func SelfInstall(o SelfInstallOptions) error {
	srcDir := filepath.Dir(o.Exe)
	dir := o.Dir
	if dir == "" {
		dir = DefaultInstallDir()
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for _, name := range installedPrograms {
		if _, err := os.Stat(filepath.Join(srcDir, name)); err != nil {
			return fmt.Errorf("%s is not next to %s: run install from the folder of an extracted release", name, o.Exe)
		}
	}
	program, tray := filepath.Join(dir, installedPrograms[0]), filepath.Join(dir, installedPrograms[1])
	same := strings.EqualFold(filepath.Clean(srcDir), filepath.Clean(dir))

	legacy := legacyInstallDir(dir)
	code, out, err := RunPowerShell(WindowsTaskActionScript())
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("read Windows host service: %s", strings.TrimSpace(out))
	}
	execute, args, _ := strings.Cut(strings.TrimSpace(out), "\n")
	execute = strings.TrimSpace(execute)
	migrateService := legacyProgram(execute, legacy, installedPrograms[0])
	service := strings.EqualFold(filepath.Clean(execute), program)
	serviceRoot := taskRoot(args)
	if migrateService && !filepath.IsAbs(serviceRoot) {
		return errors.New("cannot migrate the scheduled task without its original --root")
	}

	var trays []int
	if legacy != "" {
		trays = processesRunning(filepath.Join(legacy, installedPrograms[1]))
	}
	if !same {
		trays = append(trays, processesRunning(tray)...)
	}
	migrationRoot := ""
	if migrateService {
		migrationRoot = serviceRoot
	}
	if err := installPrograms(o, dir, same, migrationRoot, restartServiceElevated); err != nil {
		return err
	}
	for _, pid := range trays {
		if err := KillPID(pid); err != nil {
			fmt.Fprintf(o.Out, "Could not end the previous n2n-nexus-host tray (PID %d): %v; quit it from its menu.\n", pid, err)
			continue
		}
		fmt.Fprintf(o.Out, "Ended the previous n2n-nexus-host tray (PID %d).\n", pid)
	}
	for i := 0; i < 50 && anyRunning(trays); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if service && !same {
		if err := restartServiceElevated(program, serviceRoot, o); err != nil {
			fmt.Fprintf(o.Out, "The background service still runs the previous version: %v. Run \"%s\" service install from an administrator terminal.\n", err, program)
		}
	}
	if legacy != "" {
		if err := runScript(migrateLoginTaskScript(filepath.Join(legacy, installedPrograms[1]), tray), o.Out); err != nil {
			return fmt.Errorf("migrate the login update task: %w", err)
		}
	}

	// Start at login: on for a first install, kept as the user left it, refreshed when it runs this folder's tray.
	current := runValue()
	state := autostartState(current, dir)
	if legacyProgram(current, legacy, installedPrograms[1]) {
		state = autostartHere
	}
	switch state {
	case autostartUnset:
		if err := EnsureAutostartDefault(tray); err != nil {
			return err
		}
		if runValue() != "" {
			fmt.Fprintln(o.Out, "The tray starts at login (tray menu: Start at login).")
		}
	case autostartHere:
		if _, err := SetAutostart(tray, true); err != nil {
			return err
		}
		fmt.Fprintln(o.Out, "The tray starts at login (tray menu: Start at login).")
	default:
		fmt.Fprintf(o.Out, "Start at login runs %s, not this installation; turn it off there and on in this tray's menu to switch.\n", strings.Trim(current, `"`))
	}

	if len(processesRunning(tray)) == 0 && !anyRunning(trays) {
		cmd := exec.Command(tray)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("start the tray: %w", err)
		}
		_ = cmd.Process.Release()
		fmt.Fprintln(o.Out, "Started the n2n-nexus-host tray.")
	}
	removeLeftovers(dir)
	fmt.Fprintf(o.Out, "Commands: \"%s\" (or add %s to PATH). To upgrade, run install again from a newer release.\n", program, dir)
	return nil
}

// restartServiceElevated re-registers the service on program (`service
// install` with the data directory root it ran for, "" for the default, which
// keeps that directory's settings.json) as administrator and prints its output.
func restartServiceElevated(program, root string, o SelfInstallOptions) error {
	out, err := os.CreateTemp("", "n2n-nexus-host-install-*.log")
	if err != nil {
		return err
	}
	out.Close()
	defer os.Remove(out.Name())
	fmt.Fprintln(o.Out, "Restarting the background service on the new version (confirm the administrator prompt).")
	args := []string{"service", "install"}
	if root != "" {
		args = append(args, "--root", rootArg(root))
	}
	code, output, err := RunPowerShell(WindowsElevatedScript(program, args, out.Name()))
	if text, readErr := os.ReadFile(out.Name()); readErr == nil {
		// Out-File writes UTF-8 with a byte order mark.
		if s := strings.TrimSpace(strings.TrimPrefix(string(text), "\uFEFF")); s != "" {
			fmt.Fprintln(o.Out, s)
		}
	}
	if err != nil {
		return err
	}
	if code != 0 {
		if s := strings.TrimSpace(output); s != "" {
			return errors.New(s)
		}
		return fmt.Errorf("service install exited with %d", code)
	}
	return nil
}

// anyRunning reports whether any of pids still runs.
func anyRunning(pids []int) bool {
	for _, pid := range pids {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			continue
		}
		var code uint32
		err = windows.GetExitCodeProcess(h, &code)
		windows.CloseHandle(h)
		if err == nil && code == 259 { // STILL_ACTIVE
			return true
		}
	}
	return false
}

// processesRunning lists the processes whose program is exe (other than this one).
func processesRunning(exe string) []int {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	var pids []int
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	self := uint32(os.Getpid())
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID == self || !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(exe)) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		size := uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
		windows.CloseHandle(h)
		if err == nil && strings.EqualFold(filepath.Clean(windows.UTF16ToString(buf[:size])), filepath.Clean(exe)) {
			pids = append(pids, int(entry.ProcessID))
		}
	}
	return pids
}

// Update only the companion task created by WindowsInteractiveUpdateScript.
// It may still exist when startup updates have since been turned off.
func migrateLoginTaskScript(oldTray, tray string) string {
	return psPreamble + fmt.Sprintf(`$name = %s
$task = Get-ScheduledTask -TaskPath '\' -TaskName $name -ErrorAction SilentlyContinue
if ($task -and @($task.Actions).Count -eq 1 -and $task.Actions[0].Execute -eq %s -and $task.Actions[0].Arguments -eq 'auto-update service-login') {
    $action = New-ScheduledTaskAction -Execute %s -Argument $task.Actions[0].Arguments
    Set-ScheduledTask -TaskPath '\' -TaskName $name -Action $action | Out-Null
}
`, psQuote(TaskName+"-startup-update"), psQuote(oldTray), psQuote(tray))
}

// Copy first. A failed copy or declined administrator prompt must leave the
// old tray running and CLI updates targeted at the registered service.
func installPrograms(o SelfInstallOptions, dir string, same bool, migrationRoot string, restart func(string, string, SelfInstallOptions) error) error {
	srcDir := filepath.Dir(o.Exe)
	program := filepath.Join(dir, installedPrograms[0])
	pending := filepath.Join(dir, ".n2n-nexus-host-migration-pending")
	if migrationRoot != "" {
		// Until the task switches, CLI updates must still target the old service.
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := os.WriteFile(pending, nil, 0600); err != nil {
			return err
		}
	}
	if !same {
		if err := ReplacePrograms(srcDir, dir, installedPrograms); err != nil {
			return err
		}
		fmt.Fprintf(o.Out, "Installed n2n-nexus-host into %s.\n", dir)
	} else {
		fmt.Fprintf(o.Out, "n2n-nexus-host is installed in %s.\n", dir)
	}
	if migrationRoot != "" {
		// Keep the controlling tray available if the user declines the prompt.
		if err := restart(program, migrationRoot, o); err != nil {
			return fmt.Errorf("migrate the background service: %w; run install again", err)
		}
	}
	if legacy := legacyInstallDir(dir); legacy != "" {
		if err := os.Remove(pending); err != nil && !os.IsNotExist(err) {
			return err
		}
		if o.MigrateUpdateRoot != nil {
			if err := o.MigrateUpdateRoot(filepath.Join(legacy, installedPrograms[0]), program); err != nil {
				return fmt.Errorf("migrate the host update settings: %w", err)
			}
		}
	}
	return nil
}
