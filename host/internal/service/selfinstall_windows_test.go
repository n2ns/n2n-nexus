package service

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Windows keeps the working directory of a running program from being deleted.
func TestTheTrayLeavesTheExtractedFolder(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(t.TempDir(), "extracted")
	if err := os.Mkdir(extracted, 0o700); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(t.TempDir(), "pid")
	t.Setenv(helperEnv, "sleep:"+started)
	t.Chdir(extracted)
	if err := startTray(exe, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	pid := 0
	for deadline := time.Now().Add(5 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		raw, _ := os.ReadFile(started)
		pid, _ = strconv.Atoi(string(raw))
		if pid == 0 && time.Now().After(deadline) {
			t.Fatal("the tray did not start")
		}
	}
	defer func() {
		_ = KillPID(pid)
		for deadline := time.Now().Add(5 * time.Second); anyRunning([]int{pid}) && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		}
	}()
	// Not t.Chdir, which keeps the folder open until the end of the test.
	if err := os.Chdir(filepath.Dir(extracted)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(extracted); err != nil {
		t.Errorf("the folder is still in use: %v", err)
	}
}
