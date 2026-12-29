package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"nexus/host/internal/update"
)

func TestControlUpdateCommands(t *testing.T) {
	origVersion := version
	origChinese := controlChinese
	version = "1.0.0"
	controlChinese = func() bool { return true }
	defer func() {
		version = origVersion
		controlChinese = origChinese
	}()

	// 1. Disabled when releaseURL is empty.
	restoreDisabled := update.ConfigureForTest("", "", "windows-x64", nil)
	root := t.TempDir()
	var out, errOut bytes.Buffer
	code := controlCmd([]string{"status", "--root", root}, os.Stdin, &out, &errOut)
	restoreDisabled()
	if code != 0 {
		t.Fatalf("status disabled code=%d err=%s", code, errOut.String())
	}
	var st controlStatus
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if st.Update.State != update.StateDisabled {
		t.Fatalf("update.state = %q, want disabled", st.Update.State)
	}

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

	// update-check
	out.Reset()
	errOut.Reset()
	code = controlCmd([]string{"update-check", "--root", root}, os.Stdin, &out, &errOut)
	if code != 0 {
		t.Fatalf("update-check code=%d out=%s err=%s", code, out.String(), errOut.String())
	}
	st = controlStatus{}
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal update-check: %v", err)
	}
	if st.Update.State != update.StateAvailable || st.Update.Version != "1.3.0" || st.Update.Notes != "支持自动检查更新" || st.Update.Error != "" {
		t.Fatalf("unexpected update-check status: %+v", st.Update)
	}

	// update-install
	out.Reset()
	errOut.Reset()
	code = controlCmd([]string{"update-install", "--root", root}, os.Stdin, &out, &errOut)
	if code != 0 {
		t.Fatalf("update-install code=%d out=%s err=%s", code, out.String(), errOut.String())
	}
	st = controlStatus{}
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal update-install: %v", err)
	}
	if st.Update.State != update.StateInstalling || st.Update.Version != "1.3.0" {
		t.Fatalf("unexpected update-install status: %+v", st.Update)
	}
	wantInstaller := filepath.Join(root, "updates", "nexus-next-setup.exe")
	if launched != wantInstaller {
		t.Fatalf("launched = %q, want %q", launched, wantInstaller)
	}
}
