// Package config resolves the host's data and log directories and loads
// settings.json, the one place the tray, the service and the command line
// read the daemon settings from.
package config

import (
	"os"
	"path/filepath"
	"runtime"
)

// BundleVersion is set by the desktop and component builds. A standalone
// release keeps its existing registration names, data root and update source.
var BundleVersion string

func Bundled() bool { return BundleVersion != "" }

var AppDir = func() string {
	if Bundled() {
		return "nexus-next"
	}
	return "n2n-nexus"
}()

// DataDir is NEXUS_ROOT when set, else the platform's per-user data directory.
func DataDir() string {
	if root := os.Getenv("NEXUS_ROOT"); root != "" {
		return root
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		if Bundled() && os.Getenv("APPDATA") != "" {
			return filepath.Join(os.Getenv("APPDATA"), "nexus", "host")
		}
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, AppDir)
		}
	case "darwin":
	default:
		if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
			return filepath.Join(dir, AppDir)
		}
	}
	return DataDirIn(home)
}

// DataDirIn is the default data directory of the user whose home is home,
// without environment overrides (`sudo service install` uses it for the
// invoking user).
func DataDirIn(home string) string {
	switch runtime.GOOS {
	case "windows":
		if Bundled() {
			return filepath.Join(home, "AppData", "Roaming", "nexus", "host")
		}
		return filepath.Join(home, "AppData", "Local", AppDir)
	case "darwin":
		if Bundled() {
			return filepath.Join(home, "Library", "Application Support", "nexus", "host")
		}
		return filepath.Join(home, "Library", "Application Support", AppDir)
	default:
		return filepath.Join(home, ".local", "share", AppDir)
	}
}

// LogDir is the platform's per-user log directory.
func LogDir() string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, AppDir, "logs")
		}
	case "darwin":
	default:
		if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
			return filepath.Join(dir, AppDir)
		}
	}
	return LogDirIn(home)
}

// LogDirIn is the default log directory of the user whose home is home,
// without environment overrides.
func LogDirIn(home string) string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(home, "AppData", "Local", AppDir, "logs")
	case "darwin":
		return filepath.Join(home, "Library", "Logs", AppDir)
	default:
		return filepath.Join(home, ".local", "state", AppDir)
	}
}
