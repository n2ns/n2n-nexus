package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nexus/host/internal/host"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func tarProgram(t *testing.T, script string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Name: "./n2n-nexus-host", Mode: 0755, Size: int64(len(script))}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, script); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func infoScript(t *testing.T, b Build) string {
	t.Helper()
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return "#!/bin/sh\n[ \"$1 $2\" = 'auto-update info' ] || exit 77\nprintf '%s\\n' '" + string(data) + "'\n"
}
func TestArchiveUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX executables")
	}
	old, err := LocalBuild("1.2.9")
	if err != nil {
		t.Fatal(err)
	}
	if old.Contract == 0 || len(old.Schema) != 64 {
		t.Fatal(old)
	}
	newer := old
	newer.Version = "1.2.10"
	for _, tc := range []struct {
		name      string
		wantError string
	}{
		{"install and verify", ""}, {"integrity", "SHA256SUMS"}, {"provenance", "build provenance"},
		{"database", "coordinated upgrade"}, {"contract", "coordinated upgrade"}, {"wrong binary", "disagrees"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bin := t.TempDir(), t.TempDir()
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			exe := filepath.Join(bin, "n2n-nexus-host")
			script := infoScript(t, old)
			if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			gh := "#!/bin/sh\n[ \"$1 $2\" = 'attestation verify' ] && [ \"$7\" = 'n2ns/n2n-nexus/.github/workflows/host-release.yml' ] && [ \"$9\" = 'refs/tags/host-v1.2.10' ]\n"
			if tc.name == "provenance" {
				gh = "#!/bin/sh\nexit 2\n"
			}
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0700); err != nil {
				t.Fatal(err)
			}
			target := newer
			switch tc.name {
			case "database":
				target.Schema = strings.Repeat("1", 64)
			case "contract":
				target.Contract++
			}
			payload := newer
			if tc.name == "wrong binary" {
				payload.Version = "1.2.11"
			}
			content := tarProgram(t, infoScript(t, payload))
			digest := fmt.Sprintf("%x", sha256.Sum256(content))
			if tc.name == "integrity" {
				digest = "bad"
			}
			data, err := json.Marshal(target)
			if err != nil {
				t.Fatal(err)
			}
			name := archiveName(target.Version)
			fixtures := map[string][]byte{
				"/repos/n2ns/n2n-nexus/releases":                             []byte(`[{"tag_name":"host-v1.2.9"},{"tag_name":"host-v1.2.10"},{"tag_name":"v10.0.0"},{"tag_name":"host-v11.0.0","prerelease":true},{"tag_name":"host-v12.0.0","draft":true}]`),
				"/n2ns/n2n-nexus/releases/download/host-v1.2.10/update.json": data,
				"/n2ns/n2n-nexus/releases/download/host-v1.2.10/SHA256SUMS":  []byte(digest + "  " + name + "\n"),
				"/n2ns/n2n-nexus/releases/download/host-v1.2.10/" + name:     content,
			}
			real := http.DefaultTransport
			http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
				b, ok := fixtures[r.URL.Path]
				if !ok {
					return nil, fmt.Errorf("unexpected download: %q", r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = real })
			var out bytes.Buffer
			if tc.wantError == "" {
				// Left of an earlier release that this one replaces.
				if err := noteManual(root, Manual{Version: "1.2.11"}); err != nil {
					t.Fatal(err)
				}
				if next, err := Available(t.Context(), old.Version); err != nil || next != newer.Version {
					t.Fatalf("check: %v %s", err, next)
				}
				if disk, err := Inspect(t.Context(), exe); err != nil || disk != old {
					t.Fatalf("check changed installation: %+v %v", disk, err)
				}
			}
			if tc.wantError == "" {
				// A release that did not start here is left to the user.
				if err := noteManual(root, Manual{Version: newer.Version, Failed: "no answer"}); err != nil {
					t.Fatal(err)
				}
				if err := run(t.Context(), exe, old.Version, root, true, &out); err != nil || !strings.Contains(out.String(), "no answer") {
					t.Fatalf("automatic update: %v %s", err, out.String())
				}
				if disk, err := Inspect(t.Context(), exe); err != nil || disk != old {
					t.Fatalf("the automatic update changed the installation: %+v %v", disk, err)
				}
			}
			err = run(t.Context(), exe, old.Version, root, false, &out)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("got %v, want %q", err, tc.wantError)
				}
				unchanged, _ := os.ReadFile(exe)
				if string(unchanged) != script {
					t.Fatal("changed original on failure")
				}
				byHand := ""
				if tc.wantError == "coordinated upgrade" {
					byHand = newer.Version
				}
				if got := ManualUpdate(root, old.Version).Version; got != byHand || ManualUpdate(root, newer.Version).Version != "" {
					t.Fatalf("release to upgrade to by hand: %q, want %q", got, byHand)
				}
				return
			}
			if err != nil || !strings.Contains(out.String(), "is stopped") {
				t.Fatalf("%v %s", err, out.String())
			}
			if disk, err := Inspect(t.Context(), exe); err != nil || disk != newer {
				t.Fatalf("on disk: %+v %v", disk, err)
			}
			if got := ManualUpdate(root, old.Version).Version; got != "" {
				t.Fatalf("release to upgrade to by hand: %q", got)
			}
			if left, _ := filepath.Glob(filepath.Join(root, "updates", "*")); len(left) != 0 {
				t.Fatalf("left %q", left)
			}
		})
	}
}

func TestRunningHostMustConfirmVersion(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	build, err := LocalBuild("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ok":true,"service":"n2n-nexus","version":"1.0.0"}`)
	}))
	defer srv.Close()
	lock, err := host.AcquireLock(root, 123, 10, host.RoleSupervised)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := host.RecordListener(root, strings.TrimPrefix(srv.URL, "http://"), exe, build.Version, build.Contract, build.Schema); err != nil {
		t.Fatal(err)
	}
	before, err := active(root, exe)
	if err != nil {
		t.Fatal(err)
	}
	target := build
	target.Version = "1.0.1"
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	err = activate(ctx, root, exe, target, before, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "did not confirm") {
		t.Fatalf("old service accepted: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, host.UpdateRestartFile)); !os.IsNotExist(err) {
		t.Fatal("left an upgrade request after timeout")
	}
}

// The host of a tray ends while it still has unfinished tasks, so without taking
// the request. A tray that is open without a host then runs a release that does
// not start; without a tray its user quit it.
func TestTrayWithoutHostIsNotStopped(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	build, err := LocalBuild("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	target := build
	target.Version = "1.0.1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ok":true,"service":"n2n-nexus","version":"1.0.0"}`)
	}))
	defer srv.Close()
	for _, open := range []bool{true, false} {
		t.Run(fmt.Sprintf("tray open %v", open), func(t *testing.T) {
			root := t.TempDir()
			lock, err := host.AcquireLock(root, 123, 0, host.RoleTray)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			if err := host.RecordListener(root, strings.TrimPrefix(srv.URL, "http://"), exe, build.Version, build.Contract, build.Schema); err != nil {
				t.Fatal(err)
			}
			before, err := active(root, exe)
			if err != nil {
				t.Fatal(err)
			}
			if open {
				tray, err := host.AcquireTrayLock(root)
				if err != nil {
					t.Fatal(err)
				}
				defer tray.Release()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			go func() {
				for ctx.Err() == nil {
					if _, err := os.Stat(filepath.Join(root, host.UpdateRestartFile)); err == nil {
						lock.Release()
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			var out bytes.Buffer
			err = activate(ctx, root, exe, target, before, &out)
			if open && err == nil {
				t.Fatalf("a release that does not start was accepted: %s", out.String())
			}
			if !open && (err != nil || !strings.Contains(out.String(), "the host is stopped")) {
				t.Fatalf("a tray that its user quit: %v %s", err, out.String())
			}
		})
	}
}

// A busy host that answers late still runs: the new version did not fail.
func TestHostThatAnswersLateDidNotRestart(t *testing.T) {
	root := t.TempDir()
	record := func(pid int, v string) *host.Lock {
		t.Helper()
		lock, err := host.AcquireLock(root, pid, 0, host.RoleTray)
		if err != nil {
			t.Fatal(err)
		}
		if err := host.RecordListener(root, "127.0.0.1:1", "", v, 1, ""); err != nil { // nothing answers there
			t.Fatal(err)
		}
		return lock
	}
	lock := record(123, "1.0.0")
	before, err := host.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if !notRestarted(root, before) {
		t.Fatal("the host that still runs counts as restarted")
	}
	lock.Release()
	if notRestarted(root, before) {
		t.Fatal("a host that ended counts as running")
	}
	lock = record(123, "1.0.1") // a program replaced in place keeps its PID
	defer lock.Release()
	if notRestarted(root, before) {
		t.Fatal("the new version counts as the old host")
	}
}

// An updater for another root owns the installation lock and replaces the binary.
// This listener must activate that version even if the release server is now offline.
func TestStartupWaitsAndActivatesInstalledBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX executable")
	}
	old, err := LocalBuild("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	next := old
	next.Version = "1.0.1"
	root := t.TempDir()
	exe := filepath.Join(t.TempDir(), "n2n-nexus-host")
	writeBuild := func(b Build) {
		t.Helper()
		if err := os.WriteFile(exe, []byte(infoScript(t, b)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeBuild(old)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	first := installationLock(exe, "archive")
	if err := first.Lock(); err != nil {
		t.Fatal(err)
	}
	defer first.Unlock()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var restarted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := old.Version
		if restarted.Load() {
			v = next.Version
		}
		fmt.Fprintf(w, `{"ok":true,"service":"n2n-nexus","version":"%s"}`, v)
	}))
	defer srv.Close()
	holder, err := host.AcquireLock(root, 123, 10, host.RoleSupervised)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	listen := func(b Build) {
		t.Helper()
		if err := host.RecordListener(root, strings.TrimPrefix(srv.URL, "http://"), exe, b.Version, b.Contract, b.Schema); err != nil {
			t.Fatal(err)
		}
	}
	listen(old)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, exe, old.Version, root, true, io.Discard) }()
	select {
	case err := <-done:
		t.Fatalf("startup worker left while installation was locked: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	writeBuild(next)
	if err := first.Unlock(); err != nil {
		t.Fatal(err)
	}
	for {
		if data, err := os.ReadFile(filepath.Join(root, host.UpdateRestartFile)); err == nil && string(data) == "123" {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("worker ended before restarting its listener: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	holder.Release()
	replacement, err := host.AcquireLock(root, 124, 10, host.RoleSupervised)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Release()
	listen(next)
	restarted.Store(true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
