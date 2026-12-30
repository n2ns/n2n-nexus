package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"
	"nexus/host/internal/update"
)

func TestStandaloneDesktopUpdates(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "1.0.0"
	root := t.TempDir()
	// 2. Signed release server with newer version.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	installer := []byte("setup-exe-bytes")
	sum := sha256.Sum256(installer)
	manifest, err := json.Marshal(map[string]update.Entry{
		"windows-x64": {
			Version: "1.3.0",
			File:    "nexus-next-setup.exe",
			Size:    int64(len(installer)),
			SHA256:  hex.EncodeToString(sum[:]),
			Notes:   update.Notes{ZH: "支持自动检查更新", EN: "Adds update checks"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifest))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release.json":
			_, _ = w.Write(manifest)
		case "/release.json.sig":
			_, _ = w.Write([]byte(sig))
		case "/nexus-next-setup.exe":
			_, _ = w.Write(installer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var launched string
	restore := update.ConfigureForTest(srv.URL, base64.StdEncoding.EncodeToString(pub), "windows-x64", func(path string) error {
		launched = path
		return nil
	})
	defer restore()

	for _, step := range []struct{ command, state string }{
		{"daily", "available"}, {"daily", "idle"}, {"status", "available"}, {"check", "available"}, {"install", "installing"},
	} {
		got, err := run(step.command, root, true)
		if err != nil || got.State != step.state || (step.command == "install") != (launched != "") {
			t.Fatalf("%s: %v, state %v, launched %t", step.command, err, got.State, launched != "")
		}
	}
}

func TestStatusAfterRestart(t *testing.T) {
	old := version
	defer func() { version = old }()
	defer update.ConfigureForTest("http://127.0.0.1:1", "", "windows-x64", nil)()
	for _, tc := range []struct {
		running, state string
		ok             bool
	}{{"1.0.0", "error", false}, {"1.3.0", "idle", true}} {
		version = tc.running
		root := t.TempDir()
		if err := update.SaveStatus(root, update.Status{State: update.StateInstalling, Version: "1.3.0", File: "nexus-next-setup.exe"}); err != nil {
			t.Fatal(err)
		}
		got, err := run("status", root, false)
		if err != nil || got.State != tc.state || got.LastInstall == nil || got.LastInstall.OK != tc.ok || (got.Error == "") != tc.ok {
			t.Fatalf("running %s: %+v, %v", tc.running, got, err)
		}
	}
}

// The window asks for the progress while another process downloads.
func TestStatusDuringDownload(t *testing.T) {
	defer update.ConfigureForTest("http://127.0.0.1:1", "", "windows-x64", nil)()
	root := t.TempDir()
	if err := update.SaveStatus(root, update.Status{State: update.StateDownloading, Version: "1.3.0", Size: 100, Downloaded: 40}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"desktop.lock", "install.lock"} {
		lock := flock.New(filepath.Join(update.UpdatesDir(root), name))
		if ok, err := lock.TryLock(); err != nil || !ok {
			t.Fatal(ok, err)
		}
		defer lock.Unlock()
	}
	got, err := run("status", root, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if want := `{"state":"downloading","version":"1.3.0","notes":"","error":"","downloaded":40,"total":100}`; err != nil || string(raw) != want {
		t.Fatalf("%s, %v, want %s", raw, err, want)
	}
}
