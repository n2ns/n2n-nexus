package update

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
)

// fakeGitHub serves releases to host processes that reach it through HTTPS_PROXY and trust its certificate.
type fakeGitHub struct {
	proxy, cert string
	mu          sync.Mutex
	latest      string
	checks      int
	downloads   map[string]int
}

func (g *fakeGitHub) counts(v string) (checks, downloads int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checks, g.downloads[v]
}

func newFakeGitHub(t *testing.T, latest string, archives map[string][]byte) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{latest: latest, downloads: map[string]int{}}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"api.github.com", "github.com"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	g.cert = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(g.cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/releases") {
			g.checks++
			fmt.Fprintf(w, `[{"tag_name":"host-v%s"}]`, g.latest)
			return
		}
		for v, content := range archives {
			switch r.URL.Path {
			case "/n2ns/n2n-nexus/releases/download/host-v" + v + "/update.json":
				b, _ := LocalBuild(v)
				_ = json.NewEncoder(w).Encode(b)
				return
			case "/n2ns/n2n-nexus/releases/download/host-v" + v + "/SHA256SUMS":
				fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(content), archiveName(v))
				return
			case "/n2ns/n2n-nexus/releases/download/host-v" + v + "/" + archiveName(v):
				g.downloads[v]++
				_, _ = w.Write(content)
				return
			}
		}
		http.NotFound(w, r)
	}))
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	site.StartTLS()
	t.Cleanup(site.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, err := net.Dial("tcp", site.Listener.Addr().String())
		if r.Method != http.MethodConnect || err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		down, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			up.Close()
			return
		}
		_, _ = io.WriteString(down, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(up, down); up.Close() }()
		go func() { _, _ = io.Copy(down, up); down.Close() }()
	}))
	t.Cleanup(proxy.Close)
	g.proxy = proxy.URL
	return g
}

// With automatic updates on, a release that does not start is installed once,
// not again at each start of the restored host. The next release is.
func TestReleaseThatDoesNotStartIsNotInstalledAgain(t *testing.T) {
	old, fixed := buildHost(t, "1.2.9"), buildHost(t, "1.2.11")
	// This release is complete, but its host never starts; its tray stays open.
	source, err := filepath.Abs("../host/host.go")
	if err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	const start = "func Start(o Options) (*Host, error) {\n"
	if !bytes.Contains(code, []byte(start)) {
		t.Fatal("host.Start not found")
	}
	dir := t.TempDir()
	replaced, overlay := filepath.Join(dir, "host.go"), filepath.Join(dir, "overlay.json")
	code = bytes.Replace(code, []byte(start), []byte(start+"\tif o.Version != \"\" {\n\t\treturn nil, errors.New(\"this release is broken\")\n\t}\n"), 1)
	if err := os.WriteFile(replaced, code, 0o600); err != nil {
		t.Fatal(err)
	}
	mapping, _ := json.Marshal(map[string]map[string]string{"Replace": {source: replaced}})
	if err := os.WriteFile(overlay, mapping, 0o600); err != nil {
		t.Fatal(err)
	}
	broken := buildHost(t, "1.2.10", "-overlay", overlay)

	for _, role := range []string{host.RoleSupervised, host.RoleTray} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			home, root, bin, tmp := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			g := newFakeGitHub(t, "1.2.10", map[string][]byte{"1.2.10": tarProgram(t, string(broken)), "1.2.11": tarProgram(t, string(fixed))})
			env := append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+home, "XDG_STATE_HOME="+home, "XDG_CONFIG_HOME="+home, "TMPDIR="+tmp, "NEXUS_ROOT=",
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "SSL_CERT_FILE="+g.cert,
				"HTTPS_PROXY="+g.proxy, "https_proxy="+g.proxy, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
			for _, name := range []string{"gh", "notify-send"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			s := config.Defaults()
			s.Host, s.Port = "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
			ln.Close()
			if err := config.SaveSettings(root, s); err != nil {
				t.Fatal(err)
			}
			args := []string{"--root", root}
			if role == host.RoleSupervised {
				args = []string{"serve", "--supervise", "--root", root, "--log-dir", filepath.Join(home, "logs")}
			} else {
				env = append(env, "DBUS_SESSION_BUS_ADDRESS="+sessionBus(t))
			}
			exe := filepath.Join(t.TempDir(), "n2n-nexus-host")
			if err := os.WriteFile(exe, old, 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(exe, args...)
			cmd.Env = env
			var said bytes.Buffer
			cmd.Stderr = &said
			// The updater and a restored tray are in groups of their own; all of them have exe in common.
			t.Cleanup(func() { killAll(exe) })
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() { _ = cmd.Wait(); close(ended) }()

			serves := func(v string) bool {
				info, err := host.ReadLock(root)
				return err == nil && info.Held && info.Role == role && healthy(info, v)
			}
			await := func(what string, limit time.Duration, ok func() bool) {
				t.Helper()
				for end := time.Now().Add(limit); !ok(); time.Sleep(100 * time.Millisecond) {
					if time.Now().After(end) {
						logs, _ := filepath.Glob(filepath.Join(home, "*", "*.log"))
						for _, f := range logs {
							b, _ := os.ReadFile(f)
							t.Logf("%s:\n%s", f, b)
						}
						killAll(exe)
						<-ended
						t.Fatalf("%s\n%s", what, said.String())
					}
				}
			}
			await("the broken release was not tried", 60*time.Second, func() bool { _, n := g.counts("1.2.10"); return n == 1 })
			await("the restored host did not check for updates", 150*time.Second, func() bool { n, _ := g.counts(""); return n >= 2 && serves("1.2.9") })
			time.Sleep(5 * time.Second)
			if _, n := g.counts("1.2.10"); n != 1 {
				t.Fatalf("the release that does not start was downloaded %d times", n)
			}
			if !serves("1.2.9") {
				t.Fatal("the restored host does not run")
			}
			status := exec.Command(exe, "auto-update", "status")
			status.Env = append(env, "NEXUS_ROOT="+root)
			if out, err := status.CombinedOutput(); err != nil || !strings.Contains(string(out), "1.2.10") {
				t.Fatalf("status: %v %s", err, out)
			}

			g.mu.Lock()
			g.latest = "1.2.11"
			g.mu.Unlock()
			info, err := host.ReadLock(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := syscall.Kill(info.PID, syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if role == host.RoleTray {
				await("the tray did not quit", 20*time.Second, func() bool { info, _ := host.ReadLock(root); return !info.Held })
				again := exec.Command(exe, args...)
				again.Env = env
				if err := again.Start(); err != nil {
					t.Fatal(err)
				}
				go func() { _ = again.Wait() }()
			}
			await("the next release was not installed", 60*time.Second, func() bool { return serves("1.2.11") })
			// Let the detached updater finish run() and execute defer os.RemoveAll(stage) before SIGKILL.
			lock := installationLock(exe, "archive")
			await("the updater did not release its installation lock", 20*time.Second, func() bool {
				ok, err := lock.TryLock()
				if err == nil && ok {
					_ = lock.Unlock()
					return true
				}
				return false
			})
			if left, _ := filepath.Glob(filepath.Join(tmp, "n2n-nexus-host-update-*")); len(left) > 0 {
				t.Fatalf("updater left stage directory behind: %v", left)
			}
		})
	}
}

// sessionBus starts a D-Bus daemon for a tray and returns its address.
func sessionBus(t *testing.T) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "bus")
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--address=unix:path="+sock, "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("the tray needs a D-Bus daemon: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		_ = os.Remove(sock)
	})
	buf := make([]byte, 512)
	n, err := out.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(buf[:n]))
}

// killAll ends every process that runs exe (including replaced binaries) and waits until none remain.
func killAll(exe string) {
	dir := filepath.Dir(exe)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		links, _ := filepath.Glob("/proc/[0-9]*/exe")
		alive := false
		for _, link := range links {
			target, err := os.Readlink(link)
			if err != nil {
				continue
			}
			clean := strings.TrimSuffix(target, " (deleted)")
			if filepath.Dir(clean) != dir {
				continue
			}
			var pid int
			if _, err := fmt.Sscanf(link, "/proc/%d/exe", &pid); err == nil {
				alive = true
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		if !alive {
			return
		}
	}
}

func killExeDir(exe string) {
	killAll(exe)
}
