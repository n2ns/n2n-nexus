package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
)

func TestRelayCommand(t *testing.T) {
	const secret = "the-secret-token"
	root := filepath.Join(t.TempDir(), "data")
	run := func(code int, input, want string, args ...string) {
		t.Helper()
		file := filepath.Join(t.TempDir(), "input")
		if err := os.WriteFile(file, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		var out, errOut bytes.Buffer
		got := relayCmd(append(args[:1:1], append([]string{"--root", root}, args[1:]...)...), in, &out, &errOut)
		text := out.String() + errOut.String()
		if got != code || !strings.Contains(text, want) {
			t.Fatalf("relay %v: exit %d, want %d with %q:\n%s", args, got, code, want, text)
		}
		if strings.Contains(text, secret) {
			t.Fatalf("relay %v prints the token:\n%s", args, text)
		}
	}
	code := "nexus://pair?url=ws%3A%2F%2F127.0.0.1%3A1&token=" + secret + "&name=home"
	run(0, "", "not paired", "status")
	run(1, "nexus://pair?url=ws%3A%2F%2Frelay.example&token="+secret, "wss://", "pair")
	run(1, "", "not a pairing code", "pair")
	run(2, "", "standard input", "pair", code)
	run(0, code+"\n", "ws://127.0.0.1:1", "pair")
	run(0, "", "not running", "status")

	settings := config.Defaults()
	settings.Port = 0
	h, err := host.Start(host.Options{Version: "test", DataDir: root, Settings: settings, Logger: host.NewLogger(io.Discard)})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var out bytes.Buffer
		if relayCmd([]string{"status", "--root", root}, nil, &out, io.Discard); strings.Contains(out.String(), "disconnected since") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("status: %s", out.String())
		}
	}
	run(0, strings.Replace(code, "A1&", "A2&", 1), "ws://127.0.0.1:2", "pair")
	run(0, "", "ws://127.0.0.1:2 as", "status")
	run(1, "", "not paired with a relay at", "off", "ws://127.0.0.1:3")
	run(0, "", "ws://127.0.0.1:1 is removed", "off", "ws://127.0.0.1:1")
	run(0, "", "not paired with any relay now", "off")
	run(0, "", "not paired", "off")
	run(0, "", "not paired", "status")
}
