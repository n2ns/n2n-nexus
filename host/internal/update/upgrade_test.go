//go:build !windows

package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"nexus/host/internal/host"
)

// buildHost is the host program as release v, built with the given extra flags.
func buildHost(t *testing.T, v string, flags ...string) []byte {
	t.Helper()
	file := filepath.Join(t.TempDir(), "host")
	args := append([]string{"build", "-ldflags", "-X main.version=" + v, "-o", file}, flags...)
	if out, err := exec.Command("go", append(args, "nexus/host/cmd/n2n-nexus-host")...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A real host serves while its installation is upgraded: to a release that
// works, to one that identifies itself correctly but does not start, and to
// one that works while the user stops the host during the download.
func TestUpgradeRunningHostAndRollBack(t *testing.T) {
	old, next := buildHost(t, "1.2.9"), buildHost(t, "1.2.10")
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(k, home)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	target, err := LocalBuild("1.2.10")
	if err != nil {
		t.Fatal(err)
	}
	broken := []byte(infoScript(t, target))

	for _, tc := range []struct {
		name    string
		release []byte
		want    string // the version installed afterwards, which serves unless stop is set
		stop    bool   // the user stops the host during the download
		service bool   // the host runs under a supervisor
	}{
		{name: "works", release: next, want: "1.2.10"},
		{name: "does not start", release: broken, want: "1.2.9"},
		{name: "stopped during the download", release: next, want: "1.2.10", stop: true},
		{name: "service stopped during the download", release: next, want: "1.2.10", stop: true, service: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, tmp := t.TempDir(), t.TempDir()
			t.Setenv("TMPDIR", tmp)
			exe := filepath.Join(t.TempDir(), "n2n-nexus-host")
			if err := os.WriteFile(exe, old, 0700); err != nil {
				t.Fatal(err)
			}
			// The started host must not look for updates by itself.
			if out, err := exec.Command(exe, "auto-update", "off").CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			args := []string{"serve", "--port", "0", "--root", root}
			if tc.service {
				args = append(args, "--supervise", "--log-dir", t.TempDir())
			}
			cmd := exec.Command(exe, args...)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() { _ = cmd.Wait(); close(ended) }()
			t.Cleanup(func() {
				// Kill supervisor before its child so it cannot respawn, then wait for every process using exe to exit.
				if info, err := host.ReadLock(root); err == nil && info.Supervisor > 0 {
					_ = syscall.Kill(info.Supervisor, syscall.SIGKILL)
				}
				_ = cmd.Process.Kill()
				if info, err := host.ReadLock(root); err == nil && info.Held && info.PID > 0 {
					_ = syscall.Kill(info.PID, syscall.SIGKILL)
				}
				killExeDir(exe)
				select {
				case <-ended:
				case <-time.After(2 * time.Second):
				}
			})
			var before host.LockInfo
			for end := time.Now().Add(20 * time.Second); !healthy(before, "1.2.9"); time.Sleep(50 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("the old host does not answer")
				}
				if before, err = host.ReadLock(root); err != nil {
					t.Fatal(err)
				}
			}

			content := tarProgram(t, string(tc.release))
			data, err := json.Marshal(target)
			if err != nil {
				t.Fatal(err)
			}
			name := archiveName("1.2.10")
			fixtures := map[string][]byte{
				"/repos/n2ns/n2n-nexus/releases":                             []byte(`[{"tag_name":"host-v1.2.10"}]`),
				"/n2ns/n2n-nexus/releases/download/host-v1.2.10/update.json": data,
				"/n2ns/n2n-nexus/releases/download/host-v1.2.10/SHA256SUMS":  []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(content), name)),
				"/n2ns/n2n-nexus/releases/download/host-v1.2.10/" + name:     content,
			}
			real := http.DefaultTransport
			http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Hostname() == "127.0.0.1" {
					return real.RoundTrip(r)
				}
				b, ok := fixtures[r.URL.Path]
				if !ok {
					return nil, fmt.Errorf("unexpected download: %q", r.URL)
				}
				if tc.stop && strings.HasSuffix(r.URL.Path, name) {
					if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
						return nil, err
					}
					for info, _ := host.ReadLock(root); info.Held; info, _ = host.ReadLock(root) {
						time.Sleep(50 * time.Millisecond)
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = real })

			var out bytes.Buffer
			err = run(t.Context(), exe, "1.2.9", root, false, &out)
			if left, _ := filepath.Glob(filepath.Join(tmp, "n2n-nexus-host-update-*")); len(left) > 0 {
				t.Fatalf("run left stage directory behind: %v", left)
			}
			if works := tc.want == "1.2.10"; (err == nil) != works || (!works && !strings.Contains(err.Error(), "host 1.2.9 was restored")) {
				t.Fatalf("run: %v", err)
			}
			if disk, err := Inspect(t.Context(), exe); err != nil || disk.Version != tc.want {
				t.Fatalf("on disk: %+v %v", disk, err)
			}
			after, err := host.ReadLock(root)
			if tc.stop {
				if err != nil || after.Held || !strings.Contains(out.String(), "the host is stopped") {
					t.Fatalf("the stopped host: %+v %v, reported %q", after, err, out.String())
				}
				return
			}
			if err != nil || !healthy(after, tc.want) {
				t.Fatalf("serving: %+v %v", after, err)
			}
			if after.Role != host.RoleServe || (tc.want == "1.2.9" && after.Address != before.Address) {
				t.Fatalf("serving differently: %+v, before %+v", after, before)
			}
		})
	}
}
