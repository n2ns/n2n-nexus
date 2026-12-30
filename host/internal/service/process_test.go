package service

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortOwnerNamesTheListeningProcess(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if portOwner(port) == "" {
		t.Skip("nothing names the listener here")
	}
	if got := PortOwner(port); !strings.HasPrefix(got, fmt.Sprintf("PID %d: ", os.Getpid())) || !strings.Contains(got, filepath.Base(os.Args[0])) {
		t.Fatalf("owner %q", got)
	}
	_, err = net.Listen("tcp4", ln.Addr().String())
	if !PortInUse(err) {
		t.Fatalf("port in use: %v", err)
	}
}

func TestRunning(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if !Running(os.Getpid()) || Running(cmd.Process.Pid) {
		t.Fatalf("this process %v, an ended one %v", Running(os.Getpid()), Running(cmd.Process.Pid))
	}
}
