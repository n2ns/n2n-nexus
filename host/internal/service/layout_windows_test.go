package service

import (
	"path/filepath"
	"testing"
)

func TestWindowsInstallLayout(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	dir := filepath.Join(local, "Programs", "N2N Nexus")
	if DefaultInstallDir() != dir {
		t.Fatalf("default = %q", DefaultInstallDir())
	}
}
