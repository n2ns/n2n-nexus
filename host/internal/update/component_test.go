package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSignedComponentSelection(t *testing.T) {
	s := newTestReleaseServer(t, "1.2.0", "host-test.exe", []byte("host"))
	defer ConfigureForTest(s.server.URL, s.pub, "windows-x64", nil)()
	current, err := HostBuild("1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	install := func(contract int) {
		entries := map[string]Entry{
			"windows-x64":        {Version: "1.10.0", File: "installer.exe", Size: 1, SHA256: sha256Hex(nil)},
			"worker-windows-x64": {Version: "1.10.0", File: "worker.exe", Size: 1, SHA256: sha256Hex(nil)},
			"host-windows-x64":   {Version: "1.3.0", File: s.fileName, Size: int64(len(s.installer)), SHA256: sha256Hex(s.installer), ContractVersion: contract},
		}
		s.manifest, err = json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		s.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, s.manifest))
	}
	ctx := context.Background()
	install(current.Contract + 1)
	if _, err := CheckHost(ctx, current); err == nil {
		t.Fatal("accepted incompatible component")
	}
	install(current.Contract)
	e, err := CheckHost(ctx, current)
	if err != nil || e == nil || e.File != s.fileName {
		t.Fatalf("unexpected Host selection: %v %v", e, err)
	}
	bundle, err := Check(ctx, current.Version)
	if err != nil || bundle == nil || bundle.File != "installer.exe" {
		t.Fatal("bundle selection changed")
	}
	current.Version = e.Version
	if e, err := CheckHost(ctx, current); e != nil || err != nil {
		t.Fatal("reinstalling current release")
	}
	s.manifest = append(s.manifest, ' ')
	if _, err := CheckHost(ctx, current); !errors.Is(err, ErrInvalidSignature) {
		t.Fatal("accepted changed manifest")
	}
}

func TestReplaceRollbackAndBundle(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "host")
	candidate := filepath.Join(dir, "new")
	write := func(name, value string) {
		if err := os.WriteFile(name, []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	content := func() string {
		b, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write(filepath.Join(dir, "bundle.version"), "1.2.0\n")
	write(exe, "old")
	write(candidate, "new")
	failure := errors.New("unhealthy")
	err := swapHost(exe, candidate, func() error {
		if content() != "new" {
			t.Fatal("probe never saw replacement")
		}
		return failure
	})
	if !errors.Is(err, failure) || content() != "old" {
		t.Fatalf("rollback failed: %v", err)
	}
	write(candidate, "new")
	if err := swapHost(exe, candidate, func() error { return nil }); err != nil || content() != "new" {
		t.Fatalf("replace failed: %v", err)
	}
	if BundleVersion(exe, "1.3.0") != "1.2.0" {
		t.Fatal("Host replaced bundle version")
	}
}

func TestHostAutoIsPerRootAndOptIn(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if HostAuto(a) {
		t.Fatal("updates enabled by default")
	}
	if SetHostAuto(a, true) != nil || !HostAuto(a) || HostAuto(b) {
		t.Fatal("automatic update setting leaked")
	}
	if SetHostAuto(a, false) != nil || HostAuto(a) {
		t.Fatal("cannot turn off automatic updates")
	}
}
