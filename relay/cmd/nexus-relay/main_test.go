package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"nexus/link"
)

// The test program is the relay when this is set: every command is a process of its own.
const asRelay = "NEXUS_RELAY_TEST"

func TestMain(m *testing.M) {
	if os.Getenv(asRelay) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func command(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), asRelay+"=1")
	return cmd
}

func output(t *testing.T, args ...string) string {
	t.Helper()
	out, err := command(args...).Output()
	if err != nil {
		t.Fatalf("%v: %v", args[:2], err)
	}
	return strings.TrimSpace(string(out))
}

// addHost returns the token out of the pairing code.
func addHost(t *testing.T, db, name string) string {
	t.Helper()
	code, err := url.Parse(output(t, "device", "add", name, "--kind", "host", "--url", "wss://relay.example.com/", "--db", db))
	if err != nil {
		t.Fatal("no pairing code")
	}
	q := code.Query()
	if code.Scheme != "nexus" || code.Host != "relay" || q.Get("url") != "wss://relay.example.com" || q.Get("name") != name || len(q.Get("token")) != 64 {
		t.Fatal("not a good pairing code")
	}
	return q.Get("token")
}

func TestSecretsAreShownOnceAndNotStored(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	db := filepath.Join(dir, "relay.db")
	token := addHost(t, db, "我的 电脑")
	password := output(t, "admin", "password", "--db", db)
	if len(password) != 29 {
		t.Error("no password")
	}
	listed := output(t, "--db", db, "device", "list")
	if !strings.Contains(listed, "我的 电脑") || strings.Contains(listed, token) {
		t.Error("the list lacks the device or has its token")
	}
	if output(t, "device", "revoke", "1", "--db", db) != "" || output(t, "admin", "off", "--db", db) != "" {
		t.Error("these commands have nothing to say")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, []byte(token)) || bytes.Contains(content, []byte(password)) {
			t.Errorf("%s has a secret", filepath.Base(file))
		}
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700, db: 0o600} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v, %v", path, info.Mode(), err)
			}
		}
	}
}

func TestWrongCommandsRegisterNothing(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	for _, args := range []string{
		"", "other", "device", "device add", "device add x", "device add x --kind host",
		"device add x --kind phone --url wss://relay.example.com",
		"device add x --kind both --url wss://relay.example.com", "device add x --kind host --url ws://relay.example.com",
		"device add x y --kind host --url wss://relay.example.com", "device revoke x", "device revoke 1", "serve now", "device list --other",
	} {
		out, err := command(append(strings.Fields(args), "--db", db)...).Output()
		if err == nil || len(out) > 0 {
			t.Errorf("%q: %v", args, err)
		}
	}
	if listed := output(t, "device", "list", "--db", db); strings.Count(listed, "\n") != 0 {
		t.Error(listed)
	}
}

type running struct {
	cmd     *exec.Cmd
	address string
	log     *bytes.Buffer
	read    chan struct{}
}

func start(t *testing.T, db string) *running {
	t.Helper()
	r := &running{cmd: command("serve", "--listen", "127.0.0.1:0", "--db", db), log: &bytes.Buffer{}, read: make(chan struct{})}
	stderr, err := r.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.cmd.Process.Kill()
		_ = r.cmd.Wait()
	})
	lines := bufio.NewReader(stderr)
	first, err := lines.ReadString('\n')
	found := regexp.MustCompile(`address=(\S+)`).FindStringSubmatch(first)
	if err != nil || found == nil {
		t.Fatalf("no address in %q: %v", first, err)
	}
	r.address = found[1]
	go func() {
		defer close(r.read)
		_, _ = io.Copy(r.log, lines)
	}()
	return r
}

// stop returns the log, which is complete then.
func (r *running) stop(t *testing.T, with os.Signal) string {
	t.Helper()
	if err := r.cmd.Process.Signal(with); err != nil {
		t.Fatal(err)
	}
	<-r.read
	if err := r.cmd.Wait(); with != os.Kill && err != nil {
		t.Errorf("did not stop as it should: %v", err)
	}
	return r.log.String()
}

func dial(t *testing.T, r *running, path, token string) (*websocket.Conn, context.Context) {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(done)
	ws, _, err := websocket.Dial(ctx, "ws://"+r.address+path, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return ws, ctx
}

func want(t *testing.T, ctx context.Context, ws *websocket.Conn, text string) {
	t.Helper()
	if raw, err := next(ctx, ws); err != nil || raw != text {
		t.Fatalf("got %s, %v, want %s", raw, err, text)
	}
}

// next leaves out the lists of the phones, which come beside everything else.
func next(ctx context.Context, ws *websocket.Conn) (string, error) {
	for {
		_, raw, err := ws.Read(ctx)
		if err != nil || !strings.HasPrefix(string(raw), `{"devices":`) {
			return string(raw), err
		}
	}
}

func TestTheRunningRelay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no signal that stops a program in good order")
	}
	db := filepath.Join(t.TempDir(), "relay.db")
	host := addHost(t, db, "PC")
	r := start(t, db)
	answer, err := http.Get("http://" + r.address + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := io.ReadAll(answer.Body); answer.StatusCode != 200 || string(text) != "ok dev\n" {
		t.Errorf("healthz: %d %s", answer.StatusCode, text)
	}
	answer.Body.Close()

	// Only a host can register a phone. It waits for the relay to confirm the registration.
	const hello = `{"host":{"id":"id","name":"PC"}}`
	pc, ctx := dial(t, r, "/api/host", host)
	if err := pc.Write(ctx, websocket.MessageText, []byte(hello)); err != nil {
		t.Fatal(err)
	}
	phone := rand.Text()
	hash := sha256.Sum256([]byte(phone))
	device := link.Device{Token: hex.EncodeToString(hash[:]), Name: "phone", CreatedAt: time.Now().Unix()}
	if err := wsjson.Write(ctx, pc, link.Message{Devices: []link.Device{device}}); err != nil {
		t.Fatal(err)
	}
	for {
		var reply link.Message
		if err := wsjson.Read(ctx, pc, &reply); err != nil {
			t.Fatal(err)
		}
		if len(reply.Devices) == 1 && reply.Devices[0] == device {
			break
		}
	}
	ws, ctx := dial(t, r, "/api/link?host=id", phone)
	want(t, ctx, ws, `{"hosts":[{"id":"id","name":"PC","online":true}]}`)
	pc.CloseNow()
	want(t, ctx, ws, `{"hosts":[{"id":"id","name":"PC","online":false}]}`)

	// What it has answered with 202 is there even if it is killed at once.
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"id":1,"later":{"requestId":"r","call":{"text":"private words"}}}`)); err != nil {
		t.Fatal(err)
	}
	want(t, ctx, ws, `{"id":1,"status":202,"body":{"ok":true}}`)
	log := r.stop(t, os.Kill)

	r = start(t, db)
	ws, ctx = dial(t, r, "/api/host", host)
	if err := ws.Write(ctx, websocket.MessageText, []byte(hello)); err != nil {
		t.Fatal(err)
	}
	want(t, ctx, ws, `{"later":{"device":"phone","requestId":"r","call":{"text":"private words"}}}`)

	// The command is another process, and the page of the running relay opens at once too.
	output(t, "admin", "password", "--db", db)
	if answer, err = http.Get("http://" + r.address + "/admin"); err != nil || answer.StatusCode != 200 {
		t.Errorf("the page: %v", err)
	}
	answer.Body.Close()
	begin := time.Now()
	output(t, "device", "revoke", "1", "--db", db)
	if _, err := next(ctx, ws); err == nil || time.Since(begin) > 5*time.Second {
		t.Errorf("after %v: %v", time.Since(begin), err)
	}

	ws, ctx = dial(t, r, "/api/link?host=id", phone)
	want(t, ctx, ws, `{"hosts":[]}`)
	log += r.stop(t, syscall.SIGTERM)
	for _, secret := range []string{phone, host, "private words"} {
		if strings.Contains(log, secret) {
			t.Error("the log has a token or a content")
		}
	}
	if !strings.Contains(log, "disconnected") || !strings.Contains(log, "bytes=") {
		t.Error("the log lacks the connections")
	}
}
