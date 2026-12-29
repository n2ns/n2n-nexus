//go:build darwin

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// startPlatformInstaller installs the .pkg for this user without a window, detached from this process: its scripts
// (packaging/macos/programs.sh) end the tray and the host, and start again what ran before.
func startPlatformInstaller(path string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	choices := filepath.Join(dir, "choices.xml")
	if err := os.WriteFile(choices, []byte(macChoices(filepath.Dir(exe))), 0o600); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(dir, "install.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command("/usr/sbin/installer", "-pkg", path, "-target", "CurrentUserHomeDirectory",
		"-applyChoiceChangesXML", choices)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
