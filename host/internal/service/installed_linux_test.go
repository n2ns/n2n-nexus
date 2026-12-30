package service

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"nexus/host/internal/config"
)

// Nothing here installs: a host that is found stays as it is.
func TestInstallIfAbsentLeavesAHostAlone(t *testing.T) {
	dir := t.TempDir()
	saved := unitPath
	unitPath = filepath.Join(dir, "host.service")
	t.Cleanup(func() { unitPath = saved })
	t.Setenv("PATH", dir)
	root := filepath.Join(dir, "data")
	t.Setenv("NEXUS_ROOT", root)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"service":"n2n-nexus","version":"1.0.0"}`))
	}))
	defer srv.Close()
	s := config.Defaults()
	s.Port = srv.Listener.Addr().(*net.TCPAddr).Port
	if err := config.SaveSettings(root, s); err != nil {
		t.Fatal(err)
	}
	unpacked := filepath.Join(dir, "unpacked", "n2n-nexus-host")
	other := filepath.Join(dir, "n2n-nexus-host")
	writeFiles(t, filepath.Dir(unpacked), map[string]string{"n2n-nexus-host": "#!/bin/sh\necho 1.0.1\n"})

	find := func() (Installation, bool) {
		t.Helper()
		found, ok, err := findInstallation(unpacked)
		if err != nil {
			t.Fatal(err)
		}
		return found, ok
	}
	if found, ok := find(); ok {
		t.Fatalf("found %+v", found)
	}
	// On PATH.
	writeFiles(t, dir, map[string]string{"n2n-nexus-host": "#!/bin/sh\necho 0.9.0\n"})
	if found, ok := find(); !ok || found != (Installation{other, "0.9.0"}) {
		t.Fatalf("on PATH: %+v %v", found, ok)
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	// Registered as a service, unless its program is gone.
	service := filepath.Join(dir, "elsewhere", "n2n-nexus-host")
	if err := os.WriteFile(unitPath, []byte(SystemdUnitFile(service, root, dir, "ann")), 0o600); err != nil {
		t.Fatal(err)
	}
	if found, ok := find(); ok {
		t.Fatalf("stale registration: %+v", found)
	}
	writeFiles(t, filepath.Dir(service), map[string]string{"n2n-nexus-host": "#!/bin/sh\necho 0.8.0\n"})
	if found, ok := find(); !ok || found != (Installation{service, "0.8.0"}) {
		t.Fatalf("service: %+v %v", found, ok)
	}
	// Answering on the port, whatever runs it.
	srv.Start()
	found, installed, err := InstallIfAbsent(SelfInstallOptions{Exe: unpacked})
	if err != nil || installed || found != (Installation{Version: "1.0.0"}) {
		t.Fatalf("answering: %+v %v %v", found, installed, err)
	}
}
