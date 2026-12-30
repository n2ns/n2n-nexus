//go:build !windows

package service

import (
	"errors"
	"regexp"
	"syscall"
)

// Running reports whether process pid exists.
func Running(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// listenerPID finds the PID in a line of ss (users:(("name",pid=1,fd=3))) or lsof (name 1 user ...).
var listenerPID = regexp.MustCompile(`pid=(\d+)|(?m:^\S+\s+(\d+)\s+[^\d\s])`)

// PortOwner is "PID <pid>: <command line>" of the process listening on TCP port, "" when it is not known.
func PortOwner(port int) string {
	m := listenerPID.FindStringSubmatch(portOwner(port))
	if m == nil {
		return ""
	}
	pid := m[1] + m[2]
	command, err := run("ps", "-o", "args=", "-p", pid)
	if err != nil {
		return "PID " + pid
	}
	return "PID " + pid + ": " + command
}

// PortInUse reports whether a failed listen says that the port is taken.
func PortInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
