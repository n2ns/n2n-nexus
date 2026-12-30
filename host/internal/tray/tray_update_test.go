//go:build !darwin || cgo

package tray

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"nexus/host/internal/update"
)

func TestTrayUpdateNotifiesOncePerVersion(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	makeManifest := func(ver string) ([]byte, string) {
		data := []byte("pkg")
		sum := sha256.Sum256(data)
		raw, err := json.Marshal(map[string]update.Entry{
			"windows-x64": {
				Version: ver,
				File:    "nexus-next-setup.exe",
				Size:    int64(len(data)),
				SHA256:  hex.EncodeToString(sum[:]),
				Notes:   update.Notes{ZH: "新版本", EN: "New release"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw, base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	}

	var mu sync.Mutex
	manifest, sig := makeManifest("1.2.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		m, s := manifest, sig
		mu.Unlock()
		switch r.URL.Path {
		case "/release.json":
			_, _ = w.Write(m)
		case "/release.json.sig":
			_, _ = w.Write([]byte(s))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := update.ConfigureForTest(srv.URL, base64.StdEncoding.EncodeToString(pub), "windows-x64", nil)
	defer restore()

	var notes []string
	var nmu sync.Mutex
	notified := make(chan string, 10)
	oldNotify := notify
	notify = func(_, msg string) {
		nmu.Lock()
		notes = append(notes, msg)
		nmu.Unlock()
		notified <- msg
	}
	defer func() { notify = oldNotify }()

	a, logs := newApp(Options{Version: "1.0.0", DataDir: t.TempDir(), LogDir: t.TempDir()})
	defer logs.Close()

	// First background check notifies once.
	a.checkForUpdate(false)
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("expected notification on first discovery of 1.2.0")
	}

	// Second background check for the same version does not notify again.
	a.checkForUpdate(false)
	select {
	case msg := <-notified:
		t.Fatalf("unexpected duplicate notification: %s", msg)
	case <-time.After(150 * time.Millisecond):
	}

	// Higher version notifies once again.
	mu.Lock()
	manifest, sig = makeManifest("1.3.0")
	mu.Unlock()
	a.checkForUpdate(false)
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("expected notification for newer version 1.3.0")
	}
}

func TestTrayTellsOnceThatAnInstallFailed(t *testing.T) {
	defer update.ConfigureForTest("http://127.0.0.1:1", "", "windows-x64", nil)()
	notified := make(chan string, 2)
	oldNotify := notify
	notify = func(_, msg string) { notified <- msg }
	defer func() { notify = oldNotify }()
	a, logs := newApp(Options{Version: "1.0.0", DataDir: t.TempDir(), LogDir: t.TempDir()})
	defer logs.Close()
	if err := update.SaveStatus(a.o.DataDir, update.Status{State: update.StateInstalling, Version: "1.3.0"}); err != nil {
		t.Fatal(err)
	}
	a.loadUpdateStatus()
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("no notification")
	}
	a.loadUpdateStatus()
	select {
	case msg := <-notified:
		t.Fatalf("notified again: %s", msg)
	case <-time.After(150 * time.Millisecond):
	}
}
