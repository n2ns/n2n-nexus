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
	"testing"
	"time"

	"nexus/host/internal/host"
)

// A real host serves while its installation is upgraded: to a release that
// works, and to one that identifies itself correctly but does not start.
func TestUpgradeRunningHostAndRollBack(t *testing.T) {
	build := func(v string) []byte {
		t.Helper()
		file := filepath.Join(t.TempDir(), "host")
		if out, err := exec.Command("go", "build", "-ldflags", "-X main.version="+v, "-o", file, "nexus/host/cmd/n2n-nexus-host").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	old, next := build("1.2.9"), build("1.2.10")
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
		want    string // the version that serves afterwards
	}{{"works", next, "1.2.10"}, {"does not start", broken, "1.2.9"}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			exe := filepath.Join(t.TempDir(), "n2n-nexus-host")
			if err := os.WriteFile(exe, old, 0700); err != nil {
				t.Fatal(err)
			}
			// The started host must not look for updates by itself.
			if out, err := exec.Command(exe, "auto-update", "off").CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			cmd := exec.Command(exe, "serve", "--port", "0", "--root", root)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			go func() { _ = cmd.Wait() }()
			t.Cleanup(func() {
				if info, err := host.ReadLock(root); err == nil && info.Held {
					if p, err := os.FindProcess(info.PID); err == nil {
						_ = p.Kill()
					}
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
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = real })

			err = run(t.Context(), exe, "1.2.9", root, "", false, io.Discard)
			if works := tc.want == "1.2.10"; (err == nil) != works || (!works && !strings.Contains(err.Error(), "host 1.2.9 was restored")) {
				t.Fatalf("run: %v", err)
			}
			if disk, err := Inspect(t.Context(), exe); err != nil || disk.Version != tc.want {
				t.Fatalf("on disk: %+v %v", disk, err)
			}
			after, err := host.ReadLock(root)
			if err != nil || !healthy(after, tc.want) {
				t.Fatalf("serving: %+v %v", after, err)
			}
			if after.Role != host.RoleServe || (tc.want == "1.2.9" && after.Address != before.Address) {
				t.Fatalf("serving differently: %+v, before %+v", after, before)
			}
		})
	}
}
