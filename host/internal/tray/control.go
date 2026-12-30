package tray

import (
	"fmt"
	"log"
	"os/exec"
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

// RemoveLAN removes the inbound firewall rules of AllowLAN on Windows when LAN
// is turned off; no-op elsewhere. Its error says that LAN is off all the same.
func RemoveLAN(port, discoveryPort int) error {
	if err := removeLAN(port, discoveryPort); err != nil {
		return fmt.Errorf(textsFor(systemChinese()).FirewallKept, port, discoveryPort, err)
	}
	return nil
}

// LANNeedsNotice reports whether turning LAN on should tell the user which ports to open.
func LANNeedsNotice() bool { return lanNeedsNotice }

// probeAddrs are the addresses to look for a running host on: loopback, and
// the configured host when it is a specific address.
func probeAddrs(s config.Settings) []string {
	addrs := []string{service.HealthAddr("127.0.0.1", s.Port)}
	if a := service.HealthAddr(s.Host, s.Port); a != addrs[0] && s.Host != "localhost" {
		addrs = append(addrs, a)
	}
	return addrs
}

// findRunning returns the address and version of a host already answering, or "".
func findRunning(s config.Settings) (addr, version string) {
	if s.Port == 0 {
		return "", ""
	}
	for _, a := range probeAddrs(s) {
		if v, ok := service.Probe(a, time.Second); ok {
			return a, v
		}
	}
	return "", ""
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
