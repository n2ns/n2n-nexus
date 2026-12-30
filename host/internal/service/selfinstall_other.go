//go:build !windows && !darwin

package service

import "errors"

// DefaultInstallDir: `install` is for Windows and macOS.
func DefaultInstallDir() string { return "" }

func installPlaces() []string { return nil }

func autostartProgram() (program, root string) { return "", "" }

// SelfInstall: on Linux the release archive installs the host.
func SelfInstall(SelfInstallOptions) error {
	return errors.New("install is for Windows and macOS; on Linux put the release's n2n-nexus-host on your PATH")
}
