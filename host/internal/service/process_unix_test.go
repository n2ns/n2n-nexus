//go:build !windows

package service

import "testing"

// The columns of lsof, which macOS uses.
func TestListenerPIDInLsof(t *testing.T) {
	out := "COMMAND     PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME\nn2n-nexus 4711 user    8u  IPv4 0x1      0t0  TCP 127.0.0.1:5688 (LISTEN)"
	if m := listenerPID.FindStringSubmatch(out); m == nil || m[2] != "4711" {
		t.Fatalf("%q", m)
	}
}
