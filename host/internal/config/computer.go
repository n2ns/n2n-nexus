package config

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// ComputerName is the name of this computer as src/cli/machine.ts reports it for the
// conversations, so that a client can put both together. On macOS it is the one set in
// System Settings: the host name there changes with the network.
func ComputerName() string {
	host, _ := os.Hostname()
	return computerName(runtime.GOOS, host, func() (string, error) {
		ctx, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "ComputerName").Output()
		return string(out), err
	})
}

func computerName(system, host string, read func() (string, error)) string {
	if system == "darwin" {
		if name, err := read(); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	if i := len(host) - len(".local"); i >= 0 && strings.EqualFold(host[i:], ".local") {
		return host[:i]
	}
	return host
}
