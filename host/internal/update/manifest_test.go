package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testReleaseServer struct {
	server *httptest.Server
	pub    string
	priv   ed25519.PrivateKey

	manifest    []byte
	sig         string
	installer   []byte
	fileName    string
	truncateAt  int // > 0 hijacks and closes the connection mid-download
	statusCode  int
	requestHits int
}

func newTestReleaseServer(t *testing.T, ver, fileName string, installer []byte) *testReleaseServer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := &testReleaseServer{
		pub:       base64.StdEncoding.EncodeToString(pub),
		priv:      priv,
		installer: installer,
		fileName:  fileName,
	}
	s.setManifest(t, ver, fileName, int64(len(installer)), sha256Hex(installer))
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requestHits++
		if s.statusCode != 0 {
			w.WriteHeader(s.statusCode)
			return
		}
		switch r.URL.Path {
		case "/release.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(s.manifest)
		case "/release.json.sig":
			_, _ = w.Write([]byte(s.sig))
		case "/" + s.fileName:
			if s.truncateAt > 0 {
				hj, ok := w.(http.Hijacker)
				if !ok {
					http.Error(w, "no hijack", http.StatusInternalServerError)
					return
				}
				conn, rw, err := hj.Hijack()
				if err != nil {
					return
				}
				_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\n\r\n")
				_, _ = rw.Write(s.installer[:s.truncateAt])
				_ = rw.Flush()
				_ = conn.Close()
				return
			}
			_, _ = w.Write(s.installer)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *testReleaseServer) setManifest(t *testing.T, ver, fileName string, size int64, digest string) {
	t.Helper()
	payload := map[string]Entry{
		"windows-x64": {
			Version: ver,
			File:    fileName,
			Size:    size,
			SHA256:  digest,
			Notes: Notes{
				ZH: "修复若干问题",
				EN: "Bug fixes",
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	s.manifest = raw
	s.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, raw))
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestDisabledWithoutReleaseURL(t *testing.T) {
	restore := ConfigureForTest("", "", "windows-x64", nil)
	defer restore()

	if Enabled() {
		t.Fatal("expected Enabled() == false when releaseURL is empty")
	}
	root := t.TempDir()
	st := LoadStatus(root, "1.0.0")
	if st.State != StateDisabled {
		t.Fatalf("LoadStatus = %q, want %q", st.State, StateDisabled)
	}
	st, err := CheckAndSave(context.Background(), root, "1.0.0", true)
	if err != nil || st.State != StateDisabled {
		t.Fatalf("CheckAndSave = (%+v, %v), want disabled", st, err)
	}
	if _, err := Install(context.Background(), root, "1.0.0", true); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Install err = %v, want ErrDisabled", err)
	}
}

func TestContractPublicKeyLoads(t *testing.T) {
	restore := ConfigureForTest("", "", "windows-x64", nil)
	defer restore()
	pub, err := loadPublicKey()
	if err != nil {
		t.Fatalf("loadPublicKey from contract/release.json failed: %v", err)
	}
	if len(pub) != ed25519.PublicKeySize {
		t.Fatalf("public key len = %d, want %d", len(pub), ed25519.PublicKeySize)
	}
}

func TestInvalidSignatureRejected(t *testing.T) {
	srv := newTestReleaseServer(t, "1.2.0", "nexus-next-setup.exe", []byte("installer-bytes"))
	// Tamper with manifest bytes after signing.
	srv.manifest = append(srv.manifest, ' ')

	restore := ConfigureForTest(srv.server.URL, srv.pub, "windows-x64", nil)
	defer restore()

	root := t.TempDir()
	st, err := CheckAndSave(context.Background(), root, "1.0.0", true)
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("CheckAndSave err = %v, want ErrInvalidSignature", err)
	}
	if st.State != StateError || !strings.Contains(st.Error, "签名") {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestNoNewVersion(t *testing.T) {
	srv := newTestReleaseServer(t, "1.2.0", "nexus-next-setup.exe", []byte("installer-bytes"))
	restore := ConfigureForTest(srv.server.URL, srv.pub, "windows-x64", nil)
	defer restore()

	root := t.TempDir()
	for _, cur := range []string{"1.2.0", "1.2.1", "2.0.0", "1.10.0", "dev"} {
		st, err := CheckAndSave(context.Background(), root, cur, false)
		if err != nil {
			t.Fatalf("current=%s err=%v", cur, err)
		}
		if st.State != StateIdle || st.Version != "" {
			t.Fatalf("current=%s got %+v, want idle", cur, st)
		}
	}
	if _, err := Install(context.Background(), root, "1.2.0", false); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("Install on same version err = %v, want ErrUpToDate", err)
	}
}

func TestOfflineNetworkFailure(t *testing.T) {
	srv := newTestReleaseServer(t, "1.2.0", "nexus-next-setup.exe", []byte("installer-bytes"))
	url := srv.server.URL
	srv.server.Close() // Simulate offline / unreachable server.

	restore := ConfigureForTest(url, srv.pub, "windows-x64", nil)
	defer restore()

	root := t.TempDir()
	st, err := CheckAndSave(context.Background(), root, "1.0.0", false)
	if err == nil {
		t.Fatal("expected error when server is closed")
	}
	if st.State != StateError || st.Error == "" {
		t.Fatalf("unexpected status on network error: %+v", st)
	}
}

func TestDownloadSizeAndHashMismatchDeleted(t *testing.T) {
	payload := []byte("0123456789abcdef")
	srv := newTestReleaseServer(t, "1.2.0", "nexus-next-setup.exe", payload)
	restore := ConfigureForTest(srv.server.URL, srv.pub, "windows-x64", func(string) error {
		t.Fatal("installer must not be launched on mismatch")
		return nil
	})
	defer restore()

	root := t.TempDir()

	// 1. Size mismatch (manifest expects more bytes than served).
	srv.setManifest(t, "1.2.0", "nexus-next-setup.exe", int64(len(payload)+10), sha256Hex(payload))
	st, err := Install(context.Background(), root, "1.0.0", true)
	if !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("size mismatch err = %v, want ErrSizeMismatch", err)
	}
	if st.State != StateError || !strings.Contains(st.Error, "大小") {
		t.Fatalf("unexpected status: %+v", st)
	}
	assertNoDownloadedFiles(t, root)

	// 2. SHA-256 mismatch (same size, wrong digest).
	wrongHash := strings.Repeat("0", 64)
	srv.setManifest(t, "1.2.0", "nexus-next-setup.exe", int64(len(payload)), wrongHash)
	st, err = Install(context.Background(), root, "1.0.0", true)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("hash mismatch err = %v, want ErrHashMismatch", err)
	}
	if st.State != StateError || !strings.Contains(st.Error, "SHA-256") {
		t.Fatalf("unexpected status: %+v", st)
	}
	assertNoDownloadedFiles(t, root)
}

func TestDownloadInterruptedMidwayDeleted(t *testing.T) {
	payload := []byte(strings.Repeat("installer-chunk-", 1024))
	srv := newTestReleaseServer(t, "1.2.0", "nexus-next-setup.exe", payload)
	srv.truncateAt = len(payload) / 2

	restore := ConfigureForTest(srv.server.URL, srv.pub, "windows-x64", func(string) error {
		t.Fatal("installer must not be launched after truncated download")
		return nil
	})
	defer restore()

	root := t.TempDir()
	st, err := Install(context.Background(), root, "1.0.0", false)
	if err == nil {
		t.Fatal("expected error for truncated download")
	}
	if st.State != StateError || st.Error == "" {
		t.Fatalf("unexpected status: %+v", st)
	}
	assertNoDownloadedFiles(t, root)
}

func TestInstallSuccessAndPostUpgradeCleanup(t *testing.T) {
	payload := []byte("verified-installer-content")
	srv := newTestReleaseServer(t, "1.10.0", "nexus-next-setup.exe", payload)
	var launched string
	restore := ConfigureForTest(srv.server.URL, srv.pub, "windows-x64", func(path string) error {
		launched = path
		return nil
	})
	defer restore()

	root := t.TempDir()
	st, err := CheckAndSave(context.Background(), root, "1.9.9", true)
	if err != nil {
		t.Fatalf("CheckAndSave failed: %v", err)
	}
	if st.State != StateAvailable || st.Version != "1.10.0" || st.Notes(true) != "修复若干问题" || st.Notes(false) != "Bug fixes" {
		t.Fatalf("unexpected available status: %+v", st)
	}

	st, err = Install(context.Background(), root, "1.9.9", true)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if st.State != StateInstalling || st.Version != "1.10.0" {
		t.Fatalf("unexpected installing status: %+v", st)
	}
	wantPath := filepath.Join(root, "updates", "nexus-next-setup.exe")
	if launched != wantPath {
		t.Fatalf("launched = %q, want %q", launched, wantPath)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected downloaded installer at %s: %v", wantPath, err)
	}

	// Once the new version starts, LoadStatus cleans up old installers and resets state to idle.
	setting := filepath.Join(UpdatesDir(root), "host-root.json")
	if err := os.WriteFile(setting, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	after := LoadStatus(root, "1.10.0")
	if _, err := os.Stat(setting); err != nil {
		t.Fatalf("lost existing update preferences: %v", err)
	}
	if err := os.Remove(setting); err != nil {
		t.Fatal(err)
	}
	if after.State != StateIdle || after.Version != "" {
		t.Fatalf("post-upgrade status = %+v, want idle", after)
	}
	assertNoDownloadedFiles(t, root)
}

func assertNoDownloadedFiles(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(UpdatesDir(root))
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() == stateFileName || e.Name() == lockFileName {
			continue
		}
		t.Fatalf("unexpected leftover file in updates dir: %s", e.Name())
	}
}
