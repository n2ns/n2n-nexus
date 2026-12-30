package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
)

func pairingHost(t *testing.T, bind string) (string, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	settings := config.Defaults()
	settings.Host, settings.Port, settings.DiscoveryPort = bind, 0, 0
	var logs bytes.Buffer
	h, err := host.Start(host.Options{DataDir: root, Settings: settings, Logger: host.NewLogger(&logs), Role: host.RoleServe, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Stop)
	return root, &logs
}

func TestPairCommands(t *testing.T) {
	root, _ := pairingHost(t, "0.0.0.0")
	status, p, _, stderr := runControl(t, []string{"pair", "--root", root})
	if status != 0 || p["ok"] != true || p["away"] != false || stderr != "" {
		t.Fatal("control pair failed")
	}
	code, _ := p["code"].(string)
	u, err := url.Parse(code)
	if err != nil || u.Scheme != "nexus" || u.Host != "pair" {
		t.Fatal("expected a pairing link")
	}
	q := u.Query()
	if len(q) != 3 || q.Get("id") == "" || q.Get("name") != p["name"] || q.Get("address") == "" || len(q["address"]) != len(p["addresses"].([]any)) {
		t.Fatal("expected only Host identity and LAN addresses")
	}
	var out, errOut bytes.Buffer
	if pairCmd([]string{"--root", root}, &out, &errOut) != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), "█") || !strings.Contains(out.String(), code+"\n") {
		t.Fatal("pair must print a QR and the same link")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{}}
	addr := "http://" + q.Get("address")
	res, err := client.Get(addr + "/health")
	if err != nil {
		t.Fatal("advertised endpoint unavailable")
	}
	defer res.Body.Close()
	var health struct{ HostID string }
	if json.NewDecoder(res.Body).Decode(&health) != nil || health.HostID != q.Get("id") {
		t.Fatal("wrong Host identity")
	}
	conn, _, err := websocket.Dial(ctx, "ws://"+q.Get("address")+"/api/link", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal("cannot connect to advertised host")
	}
	defer conn.CloseNow()
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal("missing Host greeting")
	}
}

func TestPairWhenLANOff(t *testing.T) {
	root, _ := pairingHost(t, "127.0.0.1")
	status, p, _, _ := runControl(t, []string{"pair", "--root", root})
	if status != 0 || p["code"] != "" || p["short"] != "" || !strings.Contains(p["problem"].(string), "control lan on") {
		t.Fatal("expected LAN instructions without a code")
	}
	var out, errOut bytes.Buffer
	if pairCmd([]string{"--root", root}, &out, &errOut) != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "control lan on") {
		t.Fatal("expected LAN instructions")
	}
}
