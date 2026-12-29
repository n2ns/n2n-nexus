package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/service"
)

func runControl(t *testing.T, args []string, stdinText string) (int, map[string]any, string, string) {
	t.Helper()
	var in *os.File
	if stdinText != "" {
		f, err := os.CreateTemp(t.TempDir(), "stdin-*")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(stdinText); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		in = f
	} else {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		in = f
	}
	var out, errOut bytes.Buffer
	code := controlCmd(args, in, &out, &errOut)
	var decoded map[string]any
	if strings.TrimSpace(out.String()) != "" {
		_ = json.Unmarshal(out.Bytes(), &decoded)
	}
	return code, decoded, out.String(), errOut.String()
}

func assertStatusShape(t *testing.T, obj map[string]any) {
	t.Helper()
	required := []string{
		"ok", "version", "running", "runs", "address", "lan",
		"autostart", "hostId", "computer", "lanAddresses", "relays", "sessions", "update",
	}
	if len(obj) != len(required) {
		t.Fatalf("unexpected keys in status: %v", obj)
	}
	for _, k := range required {
		if _, ok := obj[k]; !ok {
			t.Fatalf("missing key %q in %v", k, obj)
		}
	}
	if obj["ok"] != true {
		t.Fatalf("ok = %v, want true", obj["ok"])
	}
	if _, ok := obj["lanAddresses"].([]any); !ok {
		t.Fatalf("lanAddresses must be a JSON array, got %T", obj["lanAddresses"])
	}
	if _, ok := obj["relays"].([]any); !ok {
		t.Fatalf("relays must be a JSON array, got %T", obj["relays"])
	}
	if _, ok := obj["sessions"].([]any); !ok {
		t.Fatalf("sessions must be a JSON array, got %T", obj["sessions"])
	}
	upd, ok := obj["update"].(map[string]any)
	if !ok {
		t.Fatalf("update must be a JSON object, got %T", obj["update"])
	}
	for _, k := range []string{"state", "version", "notes", "error"} {
		if _, ok := upd[k].(string); !ok {
			t.Fatalf("update.%s must be a string, got %T", k, upd[k])
		}
	}
}

func TestControlCLIExitCodes(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"bogus"},
		{"status", "extra"},
		{"lan"},
		{"lan", "maybe"},
		{"autostart", "yes"},
		{"relay-off"},
		{"update-check", "extra"},
		{"update-install", "extra"},
		{"status", "--unknown"},
		{"status", "--root"},
	} {
		code, _, _, _ := runControl(t, args, "")
		if code != 2 {
			t.Errorf("control %v: exit %d, want 2", args, code)
		}
	}
}

func TestControlOfflineStatusAndAutostartAndRelay(t *testing.T) {
	home := t.TempDir()
	if runtime.GOOS != "windows" {
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	}
	root := filepath.Join(t.TempDir(), "host-data")

	// Fresh directory: status works, not running, empty arrays.
	code, st, raw, _ := runControl(t, []string{"status", "--root", root}, "")
	if code != 0 {
		t.Fatalf("status exit %d: %s", code, raw)
	}
	assertStatusShape(t, st)
	if st["running"] != false || st["runs"] != "none" || st["hostId"] != "" || st["lan"] != false {
		t.Fatalf("unexpected fresh status: %v", st)
	}

	// Autostart on/off carries --root into desktop entry (Linux) or LaunchAgent plist (macOS).
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		code, st, raw, _ = runControl(t, []string{"autostart", "on", "--root", root}, "")
		if code != 0 || st["autostart"] != true {
			t.Fatalf("autostart on exit %d: %s", code, raw)
		}
		var entryPath string
		if runtime.GOOS == "darwin" {
			entryPath = filepath.Join(home, "Library", "LaunchAgents", service.TrayLabel+".plist")
		} else {
			entryPath = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "autostart", service.DesktopEntryName)
		}
		body, err := os.ReadFile(entryPath)
		if err != nil || !strings.Contains(string(body), "--root") || !strings.Contains(string(body), root) {
			t.Fatalf("autostart entry %s missing --root %s: %v\n%s", entryPath, root, err, string(body))
		}
		code, st, raw, _ = runControl(t, []string{"autostart", "off", "--root", root}, "")
		if code != 0 || st["autostart"] != false {
			t.Fatalf("autostart off exit %d: %s", code, raw)
		}
	}

	// Relay pair via stdin: token must never appear in stdout.
	const secretToken = "super-secret-relay-token-999"
	code, st, raw, _ = runControl(t, []string{"relay-pair", "--root", root}, "nexus://pair?url=wss://relay.example&token="+secretToken+"&name=desk\n")
	if code != 0 {
		t.Fatalf("relay-pair exit %d: %s", code, raw)
	}
	if strings.Contains(raw, secretToken) {
		t.Fatalf("token leaked into control output: %s", raw)
	}
	relays := st["relays"].([]any)
	if len(relays) != 1 || relays[0].(map[string]any)["address"] != "wss://relay.example" {
		t.Fatalf("relays = %v", relays)
	}

	// Relay off removes it; removing again returns exit 1 with error JSON.
	code, st, raw, _ = runControl(t, []string{"relay-off", "wss://relay.example", "--root", root}, "")
	if code != 0 || len(st["relays"].([]any)) != 0 {
		t.Fatalf("relay-off exit %d: %s", code, raw)
	}
	code, errObj, raw, _ := runControl(t, []string{"relay-off", "wss://relay.example", "--root", root}, "")
	if code != 1 || errObj["ok"] != false || errObj["error"] == "" {
		t.Fatalf("relay-off missing exit %d: %s", code, raw)
	}
}

func TestControlLiveSessionsAndLANRestart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "host-data")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	// Pick a free port and save it in settings.json so foreground serve binds a deterministic port across restart.
	s := config.Defaults()
	s.Host = "127.0.0.1"
	s.Port = 0
	if err := config.SaveSettings(root, s); err != nil {
		t.Fatal(err)
	}

	// Use the same restart watcher as foreground serve without installing signal handlers.
	logger := host.NewLogger(&bytes.Buffer{})
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	readyAddr := make(chan string, 1)
	go func() {
		defer close(doneCh)
		first := true
		for {
			started := time.Now()
			cur, err := config.LoadSettings(root)
			if err != nil {
				return
			}
			h, err := host.Start(host.Options{Version: "test-ver", DataDir: root, Settings: cur, Logger: logger, Role: host.RoleServe})
			if err != nil {
				return
			}
			if first {
				// Persist the chosen port into settings.json so reload uses the same port.
				cur.Port = h.Addr.Port
				_ = config.SaveSettings(root, cur)
				readyAddr <- h.Addr.String()
				first = false
			}
			restart := make(chan struct{})
			watchDone := make(chan struct{})
			host.WatchRestart(root, started, 50*time.Millisecond, watchDone, func() { close(restart) })
			select {
			case <-stopCh:
				close(watchDone)
				h.Stop()
				return
			case <-restart:
				close(watchDone)
				h.Stop()
			}
		}
	}()
	defer func() {
		close(stopCh)
		<-doneCh
	}()

	addr := <-readyAddr

	// With --host and --port, the listener can differ from settings.json.
	s.Host = "0.0.0.0"
	if err := config.SaveSettings(root, s); err != nil {
		t.Fatal(err)
	}
	// Register one live session and confirm `control status` reports it without inflating online count.
	hookBody := `{"client":"codex","input":{"hook_event_name":"SessionStart","session_id":"s1","cwd":"/tmp","machine":{"hostname":"box","platform":"linux","environment":"","utcOffset":0}}}`
	resp, err := http.Post("http://"+addr+"/api/hook", "application/json", strings.NewReader(hookBody))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("hook start: %v", err)
	}
	resp.Body.Close()

	code, st, raw, _ := runControl(t, []string{"status", "--root", root}, "")
	if code != 0 {
		t.Fatalf("status exit %d: %s", code, raw)
	}
	assertStatusShape(t, st)
	if st["running"] != true || st["runs"] != "serve" || st["hostId"] == "" || st["lan"] != false {
		t.Fatalf("live status = %v", st)
	}
	sessions := st["sessions"].([]any)
	if len(sessions) != 1 || sessions[0].(map[string]any)["id"] != "codex:s1" {
		t.Fatalf("sessions = %v", sessions)
	}

	// Toggle LAN on: running host reloads onto 0.0.0.0.
	savedAllow := controlAllowLAN
	controlAllowLAN = func(int, int) error { return nil }
	defer func() { controlAllowLAN = savedAllow }()

	code, st, raw, _ = runControl(t, []string{"lan", "on", "--root", root}, "")
	if code != 0 || st["lan"] != true || st["running"] != true {
		t.Fatalf("lan on exit %d: %s", code, raw)
	}
	lock, err := host.ReadLock(root)
	if err != nil || !lock.Held || !strings.HasPrefix(lock.Address, "0.0.0.0:") {
		t.Fatalf("lock after lan on = %+v, err=%v", lock, err)
	}

	// Toggle LAN off: running host reloads back onto 127.0.0.1.
	code, st, raw, _ = runControl(t, []string{"lan", "off", "--root", root}, "")
	if code != 0 || st["lan"] != false || st["running"] != true || len(st["lanAddresses"].([]any)) != 0 {
		t.Fatalf("lan off exit %d: %s", code, raw)
	}
	lock, err = host.ReadLock(root)
	if err != nil || !lock.Held || !strings.HasPrefix(lock.Address, "127.0.0.1:") {
		t.Fatalf("lock after lan off = %+v, err=%v", lock, err)
	}
}

func TestParseTrayArgs(t *testing.T) {
	if root, code := parseTrayArgs(nil); code != 0 || root != "" {
		t.Fatalf("empty: %q %d", root, code)
	}
	if root, code := parseTrayArgs([]string{"--root", "/tmp/h"}); code != 0 || root != "/tmp/h" {
		t.Fatalf("--root: %q %d", root, code)
	}
	if root, code := parseTrayArgs([]string{"--root=/tmp/h2"}); code != 0 || root != "/tmp/h2" {
		t.Fatalf("--root=: %q %d", root, code)
	}
	if _, code := parseTrayArgs([]string{"--bad"}); code != 2 {
		t.Fatalf("unknown flag: %d", code)
	}
}

func TestControlLocalization(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "host-data")
	saved := controlChinese
	t.Cleanup(func() { controlChinese = saved })

	// Pair a relay so status includes its offline problem text.
	code, _, raw, _ := runControl(t, []string{"relay-pair", "--root", root}, "nexus://pair?url=wss://r.example&token=tok123&name=r\n")
	if code != 0 {
		t.Fatalf("relay-pair: %s", raw)
	}

	// Chinese locale: relay problem and errors are Chinese.
	controlChinese = func() bool { return true }
	code, st, raw, _ := runControl(t, []string{"status", "--root", root}, "")
	if code != 0 {
		t.Fatalf("zh status: %s", raw)
	}
	if p := st["relays"].([]any)[0].(map[string]any)["problem"]; p != "Host 未运行" {
		t.Fatalf("zh relay problem = %q", p)
	}
	code, errObj, _, _ := runControl(t, []string{"relay-pair", "--root", root}, "not-a-code\n")
	if code != 1 || !strings.Contains(errObj["error"].(string), "配对码格式不正确") {
		t.Fatalf("zh bad pairing = %d %v", code, errObj)
	}
	code, errObj, _, _ = runControl(t, []string{"relay-off", "wss://missing.example", "--root", root}, "")
	if code != 1 || !strings.Contains(errObj["error"].(string), "尚未与该地址的中枢配对") {
		t.Fatalf("zh relay-off missing = %d %v", code, errObj)
	}

	// English locale: relay problem and errors are English.
	controlChinese = func() bool { return false }
	code, st, raw, _ = runControl(t, []string{"status", "--root", root}, "")
	if code != 0 {
		t.Fatalf("en status: %s", raw)
	}
	if p := st["relays"].([]any)[0].(map[string]any)["problem"]; p != "the host is not running" {
		t.Fatalf("en relay problem = %q", p)
	}
	code, errObj, _, _ = runControl(t, []string{"relay-pair", "--root", root}, "not-a-code\n")
	if code != 1 || !strings.Contains(errObj["error"].(string), "this is not a pairing code") {
		t.Fatalf("en bad pairing = %d %v", code, errObj)
	}
}
