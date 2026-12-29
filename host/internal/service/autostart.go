package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"nexus/host/internal/config"
)

// autostartFile is the per-user file that starts the tray at login, with its
// content; "" on Windows, where it is a registry value.
func autostartFile(exe, root string) (path, content string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	return autostartFileIn(goos, home, exe, root)
}

func autostartFileIn(goos, home, exe, root string) (path, content string, err error) {
	switch goos {
	case "windows":
		return "", "", nil
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", TrayLabel+".plist"), TrayLaunchAgentPlistWithRoot(exe, root), nil
	default:
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".config")
		}
		return filepath.Join(dir, "autostart", DesktopEntryName), DesktopEntryWithRoot(exe, root), nil
	}
}

// SetAutostart registers (on) or removes the tray's start at login; it returns where.
func SetAutostart(exe string, on bool) (string, error) {
	return SetAutostartWithRoot(exe, "", on)
}

// SetAutostartWithRoot registers (on) or removes the tray's start at login,
// passing --root when root is non-empty; it returns where.
func SetAutostartWithRoot(exe, root string, on bool) (string, error) {
	if goos == "windows" {
		return setRunValue(exe, root, on)
	}
	path, content, err := autostartFile(exe, root)
	if err != nil {
		return "", err
	}
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return path, err
		}
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return path, err
	}
	return path, os.WriteFile(path, []byte(content), 0o644)
}

// AutostartEnabled reports whether the tray starts at login.
func AutostartEnabled(exe string) bool {
	if goos == "windows" {
		return runValueSet()
	}
	path, _, err := autostartFile(exe, "")
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// autostartMarker records, per user (start at login is per user, whatever
// data directory NEXUS_ROOT names), that the default was applied or the user
// chose, so a user who turns start at login off keeps it off.
func autostartMarker() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, config.AppDir, "tray-autostart-default"), nil
}

func writeAutostartMarker(note string) error {
	marker, err := autostartMarker()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte(note+"\n"), 0o600)
}

// EnsureAutostartDefault turns the tray's start at login on the first time the
// tray runs for this user; later runs leave the setting as the user left it.
func EnsureAutostartDefault(exe string) error {
	return EnsureAutostartDefaultWithRoot(exe, "")
}

// EnsureAutostartDefaultWithRoot turns the tray's start at login on the first
// time the tray runs for this user, carrying --root when root is non-empty.
func EnsureAutostartDefaultWithRoot(exe, root string) error {
	marker, err := autostartMarker()
	if err != nil {
		return err
	}
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	if _, err := SetAutostartWithRoot(exe, root, true); err != nil {
		return err
	}
	return writeAutostartMarker("start at login turned on by the first tray run")
}

// SetAutostartChoice is an explicit `autostart on|off`: it sets the tray's
// start at login and records the choice, so a later first tray run keeps it.
func SetAutostartChoice(exe string, on bool) (string, error) {
	return SetAutostartChoiceWithRoot(exe, "", on)
}

// SetAutostartChoiceWithRoot is an explicit `autostart on|off [--root <dir>]`:
// it sets the tray's start at login and records the choice.
func SetAutostartChoiceWithRoot(exe, root string, on bool) (string, error) {
	where, err := SetAutostartWithRoot(exe, root, on)
	if err != nil {
		return where, err
	}
	return where, writeAutostartMarker("start at login set by autostart on|off")
}
