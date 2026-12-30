//go:build windows || darwin

package service

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
)

// refreshAutostart has the tray start at login: on for a first install, left
// off when the user turned it off, and moved to tray when it runs a copy in
// dirs or one that is gone. It returns the data directory given with --root
// there, for the tray to start with now, "" for the default.
func refreshAutostart(tray string, out io.Writer, dirs ...string) (string, error) {
	current, root := autostartProgram()
	state := autostartState(current, dirs...)
	if current != "" && !isFile(current) {
		state = autostartHere
	}
	switch state {
	case autostartElsewhere:
		fmt.Fprintf(out, "Start at login runs %s, not this installation; turn it off there and on in this tray's menu to switch.\n", current)
		return "", nil
	case autostartHere:
		if _, err := SetAutostart(tray, root, true); err != nil {
			return "", err
		}
	default:
		if err := EnsureAutostartDefault(tray, ""); err != nil {
			return "", err
		}
	}
	if AutostartEnabled(tray) {
		fmt.Fprintln(out, "The tray starts at login (tray menu: Start at login).")
	}
	return root, nil
}

// startTray starts the installed tray for the data directory root, "" for the default.
func startTray(tray, root string, out io.Writer) error {
	var args []string
	if root != "" {
		args = []string{"--root", root}
	}
	cmd := exec.Command(tray, args...)
	// Not the extracted release: Windows would refuse to delete that folder while the tray runs.
	cmd.Dir = filepath.Dir(tray)
	Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the tray: %w", err)
	}
	_ = cmd.Process.Release()
	fmt.Fprintln(out, "Started the n2n-nexus-host tray.")
	return nil
}
