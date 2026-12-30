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

func runControl(t *testing.T, args []string) (int, map[string]any, string, string) {
	t.Helper()
	return runControlWith(t, "", args)
}

func runControlWith(t *testing.T, input string, args []string) (int, map[string]any, string, string) {
	t.Helper()
	in, err := os.Create(filepath.Join(t.TempDir(), "in"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := in.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, 0); err != nil {
		t.Fatal(err)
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
		"autostart", "computer", "lanAddresses", "sessions", "relays",
	}
	if _, started := obj["hostId"]; started {
		required = append(required, "hostId")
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
	if _, ok := obj["sessions"].([]any); !ok {
		t.Fatalf("sessions must be a JSON array, got %T", obj["sessions"])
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
		{"update-check", "extra"},
		{"update-install", "extra"},
		{"status", "--unknown"},
		{"status", "--root"},
	} {
		code, _, _, _ := runControl(t, args)
		if code != 2 {
			t.Errorf("control %v: exit %d, want 2", args, code)
		}
	}
}

func TestControlOfflineStatusAndAutostart(t *testing.T) {
	home := t.TempDir()
	if runtime.GOOS != "windows" {
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	}
	root := filepath.Join(t.TempDir(), "host-data")

	// Fresh directory: status works, not running, empty arrays.
	code, st, raw, _ := runControl(t, []string{"status", "--root", root})
	if code != 0 {
		t.Fatalf("status exit %d: %s", code, raw)
	}
	assertStatusShape(t, st)
	if st["running"] != false || st["runs"] != "none" || st["lan"] != false {
		t.Fatalf("unexpected fresh status: %v", st)
	}

	// Autostart on/off carries --root into desktop entry (Linux) or LaunchAgent plist (macOS).
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		code, st, raw, _ = runControl(t, []string{"autostart", "on", "--root", root})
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
		code, st, raw, _ = runControl(t, []string{"autostart", "off", "--root", root})
		if code != 0 || st["autostart"] != false {
			t.Fatalf("autostart off exit %d: %s", code, raw)
		}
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

	code, st, raw, _ := runControl(t, []string{"status", "--root", root})
	if code != 0 {
		t.Fatalf("status exit %d: %s", code, raw)
	}
	assertStatusShape(t, st)
	if st["running"] != true || st["runs"] != "serve" || st["lan"] != false {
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

	code, st, raw, _ = runControl(t, []string{"lan", "on", "--root", root})
	if code != 0 || st["lan"] != true || st["running"] != true {
		t.Fatalf("lan on exit %d: %s", code, raw)
	}
	lock, err := host.ReadLock(root)
	if err != nil || !lock.Held || !strings.HasPrefix(lock.Address, "0.0.0.0:") {
		t.Fatalf("lock after lan on = %+v, err=%v", lock, err)
	}

	// Toggle LAN off: running host reloads back onto 127.0.0.1.
	code, st, raw, _ = runControl(t, []string{"lan", "off", "--root", root})
	if code != 0 || st["lan"] != false || st["running"] != true || len(st["lanAddresses"].([]any)) != 0 {
		t.Fatalf("lan off exit %d: %s", code, raw)
	}
	lock, err = host.ReadLock(root)
	if err != nil || !lock.Held || !strings.HasPrefix(lock.Address, "127.0.0.1:") {
		t.Fatalf("lock after lan off = %+v, err=%v", lock, err)
	}
}

func TestControlRelays(t *testing.T) {
	saved := controlChinese
	controlChinese = func() bool { return true }
	defer func() { controlChinese = saved }()
	root := filepath.Join(t.TempDir(), "host-data")
	pair := func(code string) (int, map[string]any, string) {
		t.Helper()
		exit, st, raw, errOut := runControlWith(t, code+"\n", []string{"relay-pair", "--root", root})
		if strings.Contains(raw+errOut, "s3cret") {
			t.Fatalf("the token is shown: %s%s", raw, errOut)
		}
		return exit, st, raw
	}
	if code, _, raw := pair("nexus://pair?url=wss://relay.example&token=s3cret"); code != 1 || !strings.Contains(raw, "这不是中枢的配对码") {
		t.Fatalf("the code of a phone: exit %d: %s", code, raw)
	}
	for _, address := range []string{"wss://a.example", "wss://b.example"} {
		if code, st, raw := pair("nexus://relay?url=" + address + "&token=s3cret&name=pc"); code != 0 {
			t.Fatalf("relay-pair exit %d: %s", code, raw)
		} else {
			assertStatusShape(t, st)
		}
	}
	code, st, raw, _ := runControl(t, []string{"relay-off", "wss://a.example/", "--root", root})
	if code != 0 || len(st["relays"].([]any)) != 1 || st["relays"].([]any)[0].(map[string]any)["address"] != "wss://b.example" {
		t.Fatalf("relay-off exit %d: %s", code, raw)
	}
	if code, _, raw, _ = runControl(t, []string{"relay-off", "wss://a.example", "--root", root}); code != 1 {
		t.Fatalf("relay-off again exit %d: %s", code, raw)
	}
	if code, _, _, _ = runControl(t, []string{"relay-off", "--root", root}); code != 2 {
		t.Fatalf("relay-off without an address: exit %d", code)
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

// A build that is no release cannot look for one; the answer says so in the system language.
func TestControlUpdateErrors(t *testing.T) {
	saved := controlChinese
	t.Cleanup(func() { controlChinese = saved })
	for _, tc := range []struct{ command, en, zh string }{
		{"update-check", "could not look for a newer host: ", "没能检查 Host 的新版本："},
		{"update-install", "the host update did not complete: ", "Host 升级没有完成："},
	} {
		for zh, want := range map[bool]string{true: tc.zh, false: tc.en} {
			controlChinese = func() bool { return zh }
			code, answer, raw, _ := runControl(t, []string{tc.command, "--root", t.TempDir()})
			if text, _ := answer["error"].(string); code != 1 || answer["ok"] != false || !strings.HasPrefix(text, want) {
				t.Errorf("%s: exit %d: %s", tc.command, code, raw)
			}
		}
	}
}
