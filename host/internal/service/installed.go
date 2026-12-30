package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/program"
)

// Installation is a host found on this computer or just installed.
type Installation struct {
	Executable string // "" when a host answers whose program is not known
	Version    string
}

// InstallIfAbsent installs and starts the host unless this computer has one,
// whatever put it there and whether or not it runs now; that one stays as it
// is. It reports whether it installed.
func InstallIfAbsent(o SelfInstallOptions) (Installation, bool, error) {
	found, ok, err := findInstallation(o.Exe)
	if ok || err != nil {
		return found, false, err
	}
	if err := SelfInstall(o); err != nil {
		return found, false, err
	}
	root := config.DataDir()
	s, err := config.LoadSettings(root)
	if err != nil {
		return found, false, err
	}
	addr := HealthAddr(s.Host, s.Port)
	awaitHost(root, addr, 150)
	version, ok := Probe(addr, time.Second)
	if !ok {
		return found, false, fmt.Errorf("installed, but the host does not answer on http://%s; see the logs in %s", addr, config.LogDir())
	}
	dir, err := installDir(o.Dir)
	return Installation{filepath.Join(dir, programName()), version}, true, err
}

// findInstallation looks for a host: one that runs, one that is registered to
// start, or one in a place where the installers put it. self, the program that
// an installer unpacked, is not an installation by lying somewhere.
func findInstallation(self string) (Installation, bool, error) {
	root := config.DataDir()
	s, err := config.LoadSettings(root)
	if err != nil {
		return Installation{}, false, err
	}
	info, err := host.ReadLock(root)
	if err != nil {
		return Installation{}, false, err
	}
	if info.Held {
		return Installation{program.Console(info.Executable), info.Version}, true, nil
	}
	if version, ok := Probe(HealthAddr(s.Host, s.Port), time.Second); ok {
		return Installation{Version: version}, true, nil
	}
	registered, err := registeredServe()
	if err != nil {
		return Installation{}, false, err
	}
	if len(registered) > 0 && isFile(registered[0]) {
		return installationAt(registered[0]), true, nil
	}
	if tray, _ := autostartProgram(); isFile(tray) {
		return installationAt(tray), true, nil
	}
	places := installPlaces()
	if path, err := exec.LookPath("n2n-nexus-host"); err == nil {
		places = append(places, path)
	}
	for _, path := range places {
		if isFile(path) && !program.Same(path, self) {
			return installationAt(path), true, nil
		}
	}
	return Installation{}, false, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return path != "" && err == nil && info.Mode().IsRegular()
}

// installationAt asks the program for its version, "" when it does not say.
func installationAt(path string) Installation {
	path = program.Console(path)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	HideWindow(cmd)
	out, _ := cmd.Output()
	return Installation{path, strings.TrimSpace(string(out))}
}

// installDir is the folder `install` uses: dir, or the default when it is "".
func installDir(dir string) (string, error) {
	if dir == "" {
		dir = DefaultInstallDir()
	}
	return filepath.Abs(dir)
}

func programName() string {
	if runtime.GOOS == "windows" {
		return installedPrograms[0]
	}
	return "n2n-nexus-host"
}
