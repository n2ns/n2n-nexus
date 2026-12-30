package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"nexus/host/internal/config"
	"nexus/host/internal/tray"
)

// output runs f and returns its exit code and what it printed.
func output(t *testing.T, f func() int) (int, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	code := f()
	os.Stdout, os.Stderr = stdout, stderr
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return code, string(out)
}

func TestCommandsSayWhatIsWrong(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	for _, tc := range []struct {
		run  func([]string) int
		args string
		code int
		want string
	}{
		{autostart, "enable", 2, "on or off"},
		{autostart, "on --rot x", 2, "-rot"},
		{autoUpdate, "off", 0, "are off"},
		{autoUpdate, "off --root x", 1, "--root"},
		{autoUpdate, "on --method brew", 1, "-method"},
		{autoUpdate, "run --method brew", 2, "-method"},
		{autoUpdate, "run now", 2, `"now"`},
		{autoUpdate, "status --root x", 2, `"--root"`},
		{autoUpdate, "check x", 2, `"x"`},
		{autoUpdate, "enable", 2, `"enable"`},
	} {
		code, out := output(t, func() int { return tc.run(strings.Fields(tc.args)) })
		if code != tc.code || !strings.Contains(out, tc.want) {
			t.Errorf("%s: exit %d, %q", tc.args, code, out)
		}
	}
}

// Turning LAN off removes the firewall rules, also while no host runs.
func TestControlLANOffRemovesTheFirewallRules(t *testing.T) {
	saved := controlRemoveLAN
	t.Cleanup(func() { controlRemoveLAN = saved })
	var ports []int
	controlRemoveLAN = func(tcp, udp int) error { ports = append(ports, tcp, udp); return nil }
	root := t.TempDir()
	s := config.Defaults()
	s.Port, s.DiscoveryPort, s.Host = 5799, 5800, "0.0.0.0"
	if err := config.SaveSettings(root, s); err != nil {
		t.Fatal(err)
	}
	if err := controlSetLAN(root, false, controlTextsFor(false)); err != nil {
		t.Fatal(err)
	}
	if s, err := config.LoadSettings(root); err != nil || tray.IsLAN(s) || len(ports) != 2 || ports[0] != 5799 || ports[1] != 5800 {
		t.Fatalf("settings %+v %v, rules removed %v", s, err, ports)
	}
}
