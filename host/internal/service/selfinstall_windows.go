package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DefaultInstallDir is where `install` puts the programs: %LOCALAPPDATA%\Programs\N2N Nexus.
func DefaultInstallDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "N2N Nexus")
}

func installPlaces() []string {
	scoop := os.Getenv("SCOOP")
	if scoop == "" {
		home, _ := os.UserHomeDir()
		scoop = filepath.Join(home, "scoop")
	}
	return []string{
		filepath.Join(DefaultInstallDir(), installedPrograms[0]),
		filepath.Join(scoop, "apps", "n2n-nexus-host", "current", installedPrograms[0]),
	}
}

// autostartProgram is the program that the Run value starts and its --root, "" when there is none.
func autostartProgram() (program, root string) { return splitRunValue(runValue()) }

// SelfInstall copies an extracted release and has the service, the tray and
// start at login run it.
func SelfInstall(o SelfInstallOptions) error {
	srcDir := filepath.Dir(o.Exe)
	dir, err := installDir(o.Dir)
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

	code, out, err := RunPowerShell(WindowsTaskActionScript())
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("read Windows host service: %s", strings.TrimSpace(out))
	}
	execute, args, _ := strings.Cut(strings.TrimSpace(out), "\n")
	execute = strings.TrimSpace(execute)
	service := strings.EqualFold(filepath.Clean(execute), program)
	serviceRoot := taskRoot(args)

	var trays []int
	if !same {
		trays = processesRunning(tray)
		// Tried from the extracted release first: that tray would keep running the host.
		trays = append(trays, processesRunning(filepath.Join(srcDir, installedPrograms[1]))...)
	}
	if !same {
		if err := ReplacePrograms(srcDir, dir, installedPrograms); err != nil {
			return err
		}
		fmt.Fprintf(o.Out, "Installed n2n-nexus-host into %s.\n", dir)
	} else {
		fmt.Fprintf(o.Out, "n2n-nexus-host is installed in %s.\n", dir)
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
	trayRoot, err := refreshAutostart(tray, o.Out, dir, srcDir)
	if err != nil {
		return err
	}
	if len(processesRunning(tray)) == 0 && !anyRunning(trays) {
		if err := startTray(tray, trayRoot, o.Out); err != nil {
			return err
		}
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
