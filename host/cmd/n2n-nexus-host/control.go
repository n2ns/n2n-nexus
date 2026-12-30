package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/discovery"
	"nexus/host/internal/host"
	"nexus/host/internal/program"
	"nexus/host/internal/service"
	"nexus/host/internal/tray"
	"nexus/host/internal/update"
)

// controlRestartWait bounds how long `control lan on|off` waits for a running host to reload.
var controlRestartWait = 20 * time.Second

// controlAllowLAN adds firewall rules on Windows when LAN is enabled; tests may replace it.
var controlAllowLAN = tray.AllowLAN

// controlChinese reports whether control messages should be in Chinese; tests may replace it.
var controlChinese = tray.SystemChinese

func restartTimeout(zh bool) error {
	format := "the running host did not restart with the new LAN setting within %d s"
	if zh {
		format = "运行中的 Host 在 %d 秒内没有按新的局域网设置重启"
	}
	return fmt.Errorf(format, int(controlRestartWait/time.Second))
}

// updateError says which update command failed, for the user.
func updateError(command string, err error, zh bool) error {
	texts := map[string][2]string{
		"update-check":   {"could not look for a newer host", "没能检查 Host 的新版本"},
		"update-install": {"the host update did not complete", "Host 升级没有完成"},
	}[command]
	if zh {
		return fmt.Errorf("%s：%w", texts[1], err)
	}
	return fmt.Errorf("%s: %w", texts[0], err)
}

type controlStatus struct {
	OK           bool             `json:"ok"`
	Version      string           `json:"version"`
	Running      bool             `json:"running"`
	Runs         string           `json:"runs"`
	Address      string           `json:"address"`
	LAN          bool             `json:"lan"`
	Autostart    bool             `json:"autostart"`
	Computer     string           `json:"computer"`
	LANAddresses []string         `json:"lanAddresses"`
	Sessions     []controlSession `json:"sessions"`
}

// controlUpdate answers update-check and update-install.
type controlUpdate struct {
	OK        bool   `json:"ok"`
	Version   string `json:"version"`
	Available string `json:"available"`
}

type controlSession struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Client string `json:"client"`
}

type controlError struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// extractRootFlag pulls --root <dir> or --root=<dir> out of args regardless of position,
// rejecting unknown flags or missing values.
func extractRootFlag(args []string) (pos []string, root string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--root" || a == "-root":
			if i+1 >= len(args) {
				return nil, "", errors.New("missing value for --root")
			}
			i++
			root = args[i]
		case strings.HasPrefix(a, "--root="):
			root = strings.TrimPrefix(a, "--root=")
		case strings.HasPrefix(a, "-root="):
			root = strings.TrimPrefix(a, "-root=")
		case strings.HasPrefix(a, "-"):
			return nil, "", errors.New("unknown flag")
		default:
			pos = append(pos, a)
		}
	}
	return pos, root, nil
}

// controlCmd implements `n2n-nexus-host control <command> [--root <dir>]` (contract/control.json).
func controlCmd(args []string, out, errOut io.Writer) int {
	pos, rootFlag, err := extractRootFlag(args)
	if err != nil || len(pos) == 0 {
		if err != nil {
			fmt.Fprintf(errOut, "control: %v\n", err)
		} else {
			fmt.Fprint(errOut, usage)
		}
		return 2
	}
	cmd, rest := pos[0], pos[1:]
	switch cmd {
	case "status", "update-check", "update-install":
		if len(rest) != 0 {
			fmt.Fprintf(errOut, "control %s: unexpected argument\n", cmd)
			return 2
		}
	case "lan", "autostart":
		if len(rest) != 1 || (rest[0] != "on" && rest[0] != "off") {
			fmt.Fprintf(errOut, "control %s: expected on or off\n", cmd)
			return 2
		}
	default:
		fmt.Fprintln(errOut, "control: unknown command")
		return 2
	}

	zh := controlChinese()
	root := rootFlag
	explicitRoot := ""
	if root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			return writeControlErr(out, err)
		}
		root = abs
		explicitRoot = abs
	} else {
		root, err = service.UpdateRoot(executable())
		if err != nil {
			return writeControlErr(out, err)
		}
	}

	switch cmd {
	case "status":
		// Read-only.
	case "lan":
		if err := controlSetLAN(root, rest[0] == "on", zh); err != nil {
			return writeControlErr(out, err)
		}
	case "autostart":
		on := rest[0] == "on"
		if _, err := service.SetAutostartChoice(trayExecutable(executable()), explicitRoot, on); err != nil {
			return writeControlErr(out, err)
		}
	case "update-check":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		next, err := update.Available(ctx, version)
		if err != nil {
			return writeControlErr(out, updateError(cmd, err, zh))
		}
		return writeControlJSON(out, 0, controlUpdate{OK: true, Version: version, Available: next})
	case "update-install":
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
		defer cancel()
		exe := program.Console(executable())
		// Progress and the package manager's output go to standard error.
		if err := runUpdate(ctx, explicitRoot, "", false, errOut); err != nil {
			return writeControlErr(out, updateError(cmd, err, zh))
		}
		installed, err := update.Inspect(ctx, exe)
		if err != nil {
			return writeControlErr(out, updateError(cmd, err, zh))
		}
		return writeControlJSON(out, 0, controlUpdate{OK: true, Version: installed.Version})
	}

	st, err := buildControlStatus(root)
	if err != nil {
		return writeControlErr(out, err)
	}
	return writeControlJSON(out, 0, st)
}

func writeControlErr(out io.Writer, err error) int {
	return writeControlJSON(out, 1, controlError{OK: false, Error: err.Error()})
}

func writeControlJSON(out io.Writer, code int, v any) int {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return code
}

func controlSetLAN(root string, on, zh bool) error {
	if on && !tray.LANNeedsNotice() {
		cur, err := config.LoadSettings(root)
		if err != nil {
			return err
		}
		if err := controlAllowLAN(cur.Port, cur.DiscoveryPort); err != nil {
			return err
		}
	}
	s, err := tray.SetLAN(root, on)
	if err != nil {
		return err
	}
	lock, err := host.ReadLock(root)
	if err != nil || !lock.Held {
		return err
	}
	if err := host.RequestRestart(root); err != nil {
		return err
	}
	if !awaitControlRestart(root, s, on, controlRestartWait) {
		return restartTimeout(zh)
	}
	return nil
}

// awaitControlRestart waits until restart-request has been consumed and the host
// for root answers on the expected LAN/loopback mode.
func awaitControlRestart(root string, s config.Settings, wantLAN bool, wait time.Duration) bool {
	reqPath := filepath.Join(root, host.RestartRequestFile)
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		if _, err := os.Stat(reqPath); err == nil {
			continue
		}
		lock, err := host.ReadLock(root)
		if err != nil || !lock.Held || lock.Address == "" {
			continue
		}
		bindHost, _, err := net.SplitHostPort(lock.Address)
		if err != nil {
			continue
		}
		if discovery.AnswersDiscovery(bindHost) != wantLAN {
			continue
		}
		probe := localAddressOf(lock.Address, s)
		if _, ok := service.Health(probe, time.Second); ok {
			return true
		}
	}
	return false
}

func buildControlStatus(root string) (controlStatus, error) {
	s, err := config.LoadSettings(root)
	if err != nil {
		return controlStatus{}, err
	}
	lock, err := host.ReadLock(root)
	if err != nil {
		return controlStatus{}, err
	}
	// Use the actual listener for CLI overrides and ignore an old lock record
	// once the host has stopped.
	if lock.Held {
		if bind, port, err := net.SplitHostPort(lock.Address); err == nil {
			if n, err := strconv.Atoi(port); err == nil {
				s.Override(bind, n)
			}
		}
	}
	addr := service.HealthAddr(s.Host, s.Port)

	running := false
	runs := "none"
	ver := version
	var sessions []controlSession

	if lock.Held {
		if info, ok := service.Health(addr, time.Second); ok {
			running = true
			runs = controlRuns(lock.Role)
			if info.Version != "" {
				ver = info.Version
			}
			if info.Online > 0 {
				sessions = fetchOnlineSessions(addr)
			}
		}
	}
	if sessions == nil {
		sessions = []controlSession{}
	}

	lan := tray.IsLAN(s)
	lanAddrs := []string{}
	if lan && s.Port > 0 {
		lanAddrs = localLANAddresses(s.Port)
	}

	computer, _ := os.Hostname()
	computer = strings.TrimSuffix(computer, ".local")

	return controlStatus{
		OK:           true,
		Version:      ver,
		Running:      running,
		Runs:         runs,
		Address:      addr,
		LAN:          lan,
		Autostart:    service.AutostartEnabled(trayExecutable(executable())),
		Computer:     computer,
		LANAddresses: lanAddrs,
		Sessions:     sessions,
	}, nil
}

func controlRuns(role string) string {
	switch role {
	case host.RoleTray:
		return "tray"
	case host.RoleSupervised:
		return "service"
	case host.RoleServe:
		return "serve"
	default:
		return "serve"
	}
}

func localAddressOf(lockAddr string, s config.Settings) string {
	if lockAddr != "" {
		if h, p, err := net.SplitHostPort(lockAddr); err == nil {
			if port, err := strconv.Atoi(p); err == nil {
				return service.HealthAddr(h, port)
			}
		}
	}
	return service.HealthAddr(s.Host, s.Port)
}

func localLANAddresses(port int) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	var out []string
	seen := map[string]bool{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
				continue
			}
			hp := net.JoinHostPort(ip.String(), strconv.Itoa(port))
			if !seen[hp] {
				seen[hp] = true
				out = append(out, hp)
			}
		}
	}
	sort.Strings(out)
	if out == nil {
		return []string{}
	}
	return out
}

// fetchOnlineSessions reads the running host's online sessions via the read-only
// GET /api/sessions endpoint without registering any session or mutating the database.
func fetchOnlineSessions(addr string) []controlSession {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/api/sessions")
	if err != nil {
		return []controlSession{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return []controlSession{}
	}
	var payload struct {
		Sessions []controlSession `json:"sessions"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload) != nil || payload.Sessions == nil {
		return []controlSession{}
	}
	return payload.Sessions
}
