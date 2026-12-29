package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	"nexus/host/internal/relay"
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

type controlTexts struct {
	HostNotRunning     string
	NotConnectedYet    string
	RelayNotPaired     string
	RestartTimeout     string // %d: seconds waited
	InvalidPairingCode string
	InvalidRelayAddr   string
	StateConnecting    string
	StateReconnecting  string
	StateDisconnected  string
	StateRejected      string
}

var controlEnglish = controlTexts{
	HostNotRunning:     "the host is not running",
	NotConnectedYet:    "not connected yet",
	RelayNotPaired:     "this host is not paired with a relay at that address",
	RestartTimeout:     "the running host did not restart with the new LAN setting within %d s",
	InvalidPairingCode: "this is not a pairing code: expected nexus://pair?url=...&token=...&name=...",
	InvalidRelayAddr:   "the relay's address must begin with wss:// (or ws://127.0.0.1 for a test on this computer)",
	StateConnecting:    "connecting",
	StateReconnecting:  "reconnecting",
	StateDisconnected:  "disconnected",
	StateRejected:      "rejected by relay",
}

var controlChineseTexts = controlTexts{
	HostNotRunning:     "Host 未运行",
	NotConnectedYet:    "尚未连接",
	RelayNotPaired:     "尚未与该地址的中枢配对",
	RestartTimeout:     "运行中的 Host 在 %d 秒内没有按新的局域网设置重启",
	InvalidPairingCode: "配对码格式不正确，应为 nexus://pair?url=...&token=...&name=...",
	InvalidRelayAddr:   "中枢地址必须以 wss:// 开头（本机测试可用 ws://127.0.0.1）",
	StateConnecting:    "正在连接",
	StateReconnecting:  "正在重连",
	StateDisconnected:  "已断开",
	StateRejected:      "中枢拒绝了连接",
}

func controlTextsFor(zh bool) controlTexts {
	if zh {
		return controlChineseTexts
	}
	return controlEnglish
}

func localizeControlError(err error, t controlTexts) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "this is not a pairing code"):
		return t.InvalidPairingCode
	case strings.Contains(msg, "the relay's address must begin with wss://"):
		return t.InvalidRelayAddr
	default:
		return msg
	}
}

func localizeRelayState(state string, t controlTexts) string {
	switch state {
	case "connecting":
		return t.StateConnecting
	case "reconnecting":
		return t.StateReconnecting
	case "disconnected":
		return t.StateDisconnected
	case "rejected":
		return t.StateRejected
	default:
		return state
	}
}

type controlStatus struct {
	OK           bool             `json:"ok"`
	Version      string           `json:"version"`
	Running      bool             `json:"running"`
	Runs         string           `json:"runs"`
	Address      string           `json:"address"`
	LAN          bool             `json:"lan"`
	Autostart    bool             `json:"autostart"`
	HostID       string           `json:"hostId"`
	Computer     string           `json:"computer"`
	LANAddresses []string         `json:"lanAddresses"`
	Relays       []controlRelay   `json:"relays"`
	Sessions     []controlSession `json:"sessions"`
	Update       controlUpdate    `json:"update"`
}

type controlUpdate struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Error   string `json:"error"`
}

type controlRelay struct {
	Address   string `json:"address"`
	Connected bool   `json:"connected"`
	Problem   string `json:"problem"`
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
func controlCmd(args []string, in *os.File, out, errOut io.Writer) int {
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
	case "status", "relay-pair", "update-check", "update-install":
		if len(rest) != 0 {
			fmt.Fprintf(errOut, "control %s: unexpected argument\n", cmd)
			return 2
		}
	case "lan", "autostart":
		if len(rest) != 1 || (rest[0] != "on" && rest[0] != "off") {
			fmt.Fprintf(errOut, "control %s: expected on or off\n", cmd)
			return 2
		}
	case "relay-off":
		if len(rest) != 1 || rest[0] == "" {
			fmt.Fprintln(errOut, "control relay-off: expected <address>")
			return 2
		}
	default:
		fmt.Fprintln(errOut, "control: unknown command")
		return 2
	}

	zh := controlChinese()
	t := controlTextsFor(zh)
	root := rootFlag
	explicitRoot := ""
	if root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			return writeControlErr(out, err, t)
		}
		root = abs
		explicitRoot = abs
	} else {
		root, err = service.UpdateRoot(executable())
		if err != nil {
			return writeControlErr(out, err, t)
		}
	}

	switch cmd {
	case "status":
		// Read-only.
	case "lan":
		if err := controlSetLAN(root, rest[0] == "on", t); err != nil {
			return writeControlErr(out, err, t)
		}
	case "autostart":
		on := rest[0] == "on"
		if _, err := service.SetAutostartChoiceWithRoot(trayExecutable(executable()), explicitRoot, on); err != nil {
			return writeControlErr(out, err, t)
		}
	case "relay-pair":
		if _, err := pairRelay(root, in, nil, false); err != nil {
			return writeControlErr(out, err, t)
		}
	case "relay-off":
		had, err := removeRelay(root, rest[0])
		if err != nil {
			return writeControlErr(out, err, t)
		}
		if !had {
			return writeControlErr(out, errors.New(t.RelayNotPaired), t)
		}
	case "update-check":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = update.CheckAndSave(ctx, root, installedBundle(), zh)
	case "update-install":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		if _, err := update.Install(ctx, root, installedBundle(), zh); err != nil {
			return writeControlJSON(out, 1, controlError{OK: false, Error: update.LocalizeError(err, zh)})
		}
	}

	st, err := buildControlStatus(root, t, zh)
	if err != nil {
		return writeControlErr(out, err, t)
	}
	return writeControlJSON(out, 0, st)
}

func writeControlErr(out io.Writer, err error, t controlTexts) int {
	return writeControlJSON(out, 1, controlError{OK: false, Error: localizeControlError(err, t)})
}

func writeControlJSON(out io.Writer, code int, v any) int {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return code
}

func controlSetLAN(root string, on bool, t controlTexts) error {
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
		return fmt.Errorf(t.RestartTimeout, int(controlRestartWait/time.Second))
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

func buildControlStatus(root string, t controlTexts, zh bool) (controlStatus, error) {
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
	hostID := readHostID(root)
	var sessions []controlSession

	if lock.Held {
		if info, ok := service.Health(addr, time.Second); ok {
			running = true
			runs = controlRuns(lock.Role)
			if info.Version != "" {
				ver = info.Version
			}
			if info.HostID != "" {
				hostID = info.HostID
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

	relays, err := controlRelays(root, lock.Held, t)
	if err != nil {
		return controlStatus{}, err
	}

	computer, _ := os.Hostname()
	computer = strings.TrimSuffix(computer, ".local")

	upd := update.LoadStatus(root, installedBundle())

	return controlStatus{
		OK:           true,
		Version:      ver,
		Running:      running,
		Runs:         runs,
		Address:      addr,
		LAN:          lan,
		Autostart:    service.AutostartEnabled(trayExecutable(executable())),
		HostID:       hostID,
		Computer:     computer,
		LANAddresses: lanAddrs,
		Relays:       relays,
		Sessions:     sessions,
		Update: controlUpdate{
			State:   upd.State,
			Version: upd.Version,
			Notes:   upd.Notes(zh),
			Error:   upd.Error,
		},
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

func readHostID(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, "host-id"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return strings.TrimSpace(string(raw))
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

func controlRelays(root string, hostRunning bool, t controlTexts) ([]controlRelay, error) {
	all, err := relay.Load(root)
	if err != nil {
		return nil, err
	}
	out := make([]controlRelay, 0, len(all))
	for _, p := range all {
		item := controlRelay{Address: p.URL}
		if !hostRunning {
			item.Problem = t.HostNotRunning
			out = append(out, item)
			continue
		}
		state, err := relay.LoadState(root, p)
		if err != nil {
			return nil, err
		}
		switch {
		case state == nil:
			item.Problem = t.NotConnectedYet
		case state.State == "connected":
			item.Connected = true
		case state.Detail != "":
			item.Problem = state.Detail
		default:
			item.Problem = localizeRelayState(state.State, t)
		}
		out = append(out, item)
	}
	return out, nil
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
