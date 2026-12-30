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
	"nexus/host/internal/update"
	"testing"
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
