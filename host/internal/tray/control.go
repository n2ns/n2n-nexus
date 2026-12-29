package tray

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/discovery"
	"nexus/host/internal/service"
)

// Options configure the tray.
type Options struct {
	ServiceUpdateRequested func(*log.Logger)
	Version                string
	BundleVersion          string
	DataDir                string
	LogDir                 string
	Exe                    string
	AutostartRoot          string // explicit --root to preserve in start-at-login; "" for default
}

// IsLAN reports whether settings make the host reachable from the LAN.
func IsLAN(s config.Settings) bool { return discovery.AnswersDiscovery(s.Host) }

// SetLAN writes host 0.0.0.0 (on) or 127.0.0.1 (off) to settings.json, keeping the other fields.
func SetLAN(dataDir string, on bool) (config.Settings, error) {
	s, err := config.LoadSettings(dataDir)
	if err != nil {
		return s, err
	}
	s.Host = "127.0.0.1"
	if on {
		s.Host = "0.0.0.0"
	}
	return s, config.SaveSettings(dataDir, s)
}

// AllowLAN adds the inbound firewall rules on Windows when LAN is turned on; no-op elsewhere.
func AllowLAN(port, discoveryPort int) error { return allowLAN(port, discoveryPort) }

// LANNeedsNotice reports whether turning LAN on should tell the user which ports to open.
func LANNeedsNotice() bool { return lanNeedsNotice }

// settingsName is where the settings program is in the folder of the host. On macOS it is in an app.
func settingsName(goos string) string {
	switch goos {
	case "windows":
		return "nexus-settings.exe"
	case "darwin":
		return filepath.Join("Nexus Settings.app", "Contents", "MacOS", "nexus-settings")
	}
	return "nexus-settings"
}

// SettingsExe returns the path to nexus-settings next to hostExe, or "" when absent.
func SettingsExe(hostExe string) string {
	path := filepath.Join(filepath.Dir(hostExe), settingsName(runtime.GOOS))
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return ""
	}
	return path
}

// LaunchSettings starts the settings program at path without waiting for it to exit.
func LaunchSettings(path string) error {
	cmd := exec.Command(path)
	if runtime.GOOS == "darwin" {
		// The app that contains it. A second start brings its window to the front.
		cmd = exec.Command("open", filepath.Dir(filepath.Dir(filepath.Dir(path))))
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// probeAddrs are the addresses to look for a running host on: loopback, and
// the configured host when it is a specific address.
func probeAddrs(s config.Settings) []string {
	addrs := []string{service.HealthAddr("127.0.0.1", s.Port)}
	if a := service.HealthAddr(s.Host, s.Port); a != addrs[0] && s.Host != "localhost" {
		addrs = append(addrs, a)
	}
	return addrs
}

// findRunning returns the address of a host already answering, or "".
func findRunning(s config.Settings) string {
	if s.Port == 0 {
		return ""
	}
	for _, a := range probeAddrs(s) {
		if _, ok := service.Probe(a, time.Second); ok {
			return a
		}
	}
	return ""
}

// openFolder shows dir in the platform's file manager.
func openFolder(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
