//go:build darwin

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// startPlatformInstaller installs the .pkg for this user without a window, detached from this process: its scripts
// (packaging/macos/programs.sh) end the tray and the host, and start again what ran before.
func startPlatformInstaller(path string) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(path)
	choices := filepath.Join(dir, "choices.xml")
	if err := os.WriteFile(choices, []byte(macChoices(filepath.Dir(exe))), 0o600); err != nil {
		return 0, err
	}
	log, err := os.Create(filepath.Join(dir, installLogName))
	if err != nil {
		return 0, err
	}
	defer log.Close()
	cmd := exec.Command("/usr/sbin/installer", "-pkg", path, "-target", "CurrentUserHomeDirectory",
		"-applyChoiceChangesXML", choices)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	return pid, nil
}

// platformInstallerRunning also looks at the name: after a restart of the computer the PID may be another program's.
func platformInstallerRunning(pid int, _ string) bool {
	if pid <= 0 {
		return false
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	const zombie = 5 // SZOMB
	return err == nil && info.Proc.P_stat != zombie && unix.ByteSliceToString(info.Proc.P_comm[:]) == "installer"
}
