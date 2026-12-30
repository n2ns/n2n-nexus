package host

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

const trayLockHelper = "N2N_TRAY_LOCK_HELPER"

// A tray that is killed leaves no lock behind.
func TestTrayLockEndsWithItsProcess(t *testing.T) {
	if dir := os.Getenv(trayLockHelper); dir != "" {
		lock, err := AcquireTrayLock(dir)
		if err != nil {
			os.Exit(3)
		}
		_, _ = os.Stdout.WriteString("held\n")
		time.Sleep(time.Minute)
		lock.Release()
		return
	}
	dir := t.TempDir()
	if pid, err := TrayPID(dir); err != nil || pid != 0 {
		t.Fatalf("before any tray: %d %v", pid, err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTrayLockEndsWithItsProcess$")
	cmd.Env = append(os.Environ(), trayLockHelper+"="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, len("held\n"))); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireTrayLock(dir); !errors.Is(err, ErrTrayRunning) {
		t.Fatalf("second tray: %v", err)
	}
	if pid, err := TrayPID(dir); err != nil || pid != cmd.Process.Pid {
		t.Fatalf("recorded PID %d %v, want %d", pid, err, cmd.Process.Pid)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if pid, err := TrayPID(dir); err != nil || pid != 0 {
		t.Fatalf("after the kill: %d %v", pid, err)
	}
	lock, err := AcquireTrayLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.Release()
}
