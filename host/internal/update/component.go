package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"nexus/host/internal/host"
	"nexus/host/internal/program"
	"nexus/host/internal/protocol"
	"nexus/host/internal/service"
	"nexus/host/internal/store"
)

// ComponentBuild identifies a runnable Host, independently of the desktop bundle.
type ComponentBuild struct {
	Product  string
	Version  string
	Contract int
	Schema   string
}

func HostBuild(version string) (ComponentBuild, error) {
	c, err := protocol.Load()
	if err != nil {
		return ComponentBuild{}, err
	}
	schema, err := store.MigrationDigest()
	return ComponentBuild{"Nexus Next Host", version, c.Version, schema}, err
}

// BundleVersion is written by the installer. Replacing just the Host must not
// suppress a later bundle offer, even when the Host version is higher.
func BundleVersion(exe, fallback string) string {
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "bundle.version"))
	if v := strings.TrimSpace(string(raw)); err == nil {
		if _, ok := ParseVersion(v); ok {
			return v
		}
	}
	return fallback
}

func hostKey() string {
	if platformKey != "" {
		return "host-" + platformKey
	}
	if runtime.GOOS == "linux" {
		switch runtime.GOARCH {
		case "amd64":
			return "host-linux-x64"
		case "arm64":
			return "host-linux-arm64"
		}
	}
	return ""
}

func CheckHost(ctx context.Context, current ComponentBuild) (*Entry, error) {
	if hostKey() == "" {
		return nil, ErrUnsupportedOS
	}
	if _, ok := ParseVersion(current.Version); !ok {
		return nil, fmt.Errorf("not a release build: %s", current.Version)
	}
	e, err := checkEntry(ctx, current.Version, hostKey())
	if err != nil || e == nil {
		return nil, err
	}
	if e.ContractVersion != current.Contract {
		return nil, fmt.Errorf("Host %s needs a coordinated protocol update", e.Version)
	}
	if filepath.Base(e.File) != e.File || strings.ContainsAny(e.File, ":?#%") || (runtime.GOOS == "windows" && !strings.HasSuffix(e.File, ".exe")) {
		return nil, ErrInvalidManifest
	}
	return e, nil
}

func inspectComponent(ctx context.Context, path string, want ComponentBuild) error {
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, path, "auto-update", "info")
	service.HideWindow(cmd)
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("probe Host: %w", err)
	}
	var got ComponentBuild
	if json.Unmarshal(raw, &got) != nil || got != want {
		return errors.New("Host build, protocol or storage schema mismatch")
	}
	return nil
}

func healthyComponent(info host.LockInfo, target ComponentBuild) bool {
	if !info.Held || info.Version != target.Version || info.Contract != target.Contract || info.Schema != target.Schema {
		return false
	}
	bind, port, err := net.SplitHostPort(info.Address)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return false
	}
	v, ok := service.Probe(service.HealthAddr(bind, n), time.Second)
	return ok && v == target.Version
}

func waitHost(ctx context.Context, root, exe string, target ComponentBuild) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := host.ReadLock(root)
		if err == nil && program.Same(info.Executable, exe) && healthyComponent(info, target) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Host %s did not become healthy: %w", target.Version, ctx.Err())
		case <-ticker.C:
		}
	}
}

func activateComponent(root, exe string, before host.LockInfo, target ComponentBuild) error {
	if !before.Held {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	file := filepath.Join(root, host.UpdateRestartFile)
	if err := os.WriteFile(file, []byte(strconv.Itoa(before.PID)), 0600); err != nil {
		return err
	}
	defer os.Remove(file)
	return waitHost(ctx, root, exe, target)
}

// A supervised service respawns its child itself. For an unsupervised Host
// that failed during launch, restore the previous listening address and root.
func recoverHost(root, exe string, prior host.LockInfo, current ComponentBuild) error {
	if !prior.Held {
		return nil
	}
	now, err := host.ReadLock(root)
	if err != nil {
		return err
	}
	if now.Held {
		if !program.Same(now.Executable, exe) {
			return errors.New("another installation has taken over")
		}
		if healthyComponent(now, current) {
			return nil
		}
		return activateComponent(root, exe, now, current)
	}
	if prior.Role != host.RoleSupervised {
		args := []string{"--root", root}
		if prior.Role == host.RoleServe {
			bind, port, err := net.SplitHostPort(prior.Address)
			if err != nil {
				return err
			}
			args = append([]string{"serve", "--host", bind, "--port", port}, args...)
		}
		cmd := exec.Command(exe, args...)
		service.HideWindow(cmd)
		if err = cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return waitHost(ctx, root, exe, current)
}

// InstallHost holds the installation lock across the version check, swap,
// readiness check and rollback. Only the selected binary is ever downloaded.
func InstallHost(ctx context.Context, exe, root string, current ComponentBuild, out io.Writer) error {
	exe, method := program.Stable(exe)
	if method != "archive" {
		return errors.New("this installation must be upgraded by its package manager")
	}
	dir := filepath.Dir(exe)
	lock := flock.New(filepath.Join(dir, ".nexus-component.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return ErrInstallBusy
	}
	defer lock.Unlock()
	if _, err = os.Stat(filepath.Join(dir, ".nexus-installing")); !os.IsNotExist(err) {
		return ErrInstallBusy
	}
	if err = inspectComponent(ctx, exe, current); err != nil {
		return err
	}
	e, err := CheckHost(ctx, current)
	if err != nil {
		return err
	}
	if e == nil {
		fmt.Fprintf(out, "Host %s: no newer release.\n", current.Version)
		return nil
	}
	stage, err := os.MkdirTemp(dir, ".nexus-host-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next, err := Download(ctx, stage, *e, nil)
	if err != nil {
		return err
	}
	st, err := os.Stat(exe)
	if err != nil {
		return err
	}
	if err = os.Chmod(next, st.Mode().Perm()); err != nil {
		return err
	}
	target := current
	target.Version = e.Version
	if err = inspectComponent(ctx, next, target); err != nil {
		return err
	}
	before, err := host.ReadLock(root)
	if err != nil {
		return err
	}
	if before.Held && (!program.Same(before.Executable, exe) || !healthyComponent(before, current)) {
		return errors.New("running Host does not match this installation or is not ready")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = swapHost(exe, next, func() error {
		if err := inspectComponent(ctx, exe, target); err != nil {
			return err
		}
		return activateComponent(root, exe, before, target)
	}); err != nil {
		if restoreErr := recoverHost(root, exe, before, current); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("verify rollback: %w", restoreErr))
		}
		return err
	}
	fmt.Fprintf(out, "Host upgraded to %s.\n", target.Version)
	return nil
}

// On Windows a running executable can be renamed but not overwritten.
// On Unix use a hard link so readers see an atomic replacement.
func swapHost(exe, next string, validate func() error) error {
	backup := exe + ".nexus-previous"
	if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
		// A long-lived Windows service supervisor still maps the first image.
		// Park it once, leaving the rollback slot free for later child upgrades.
		if runtime.GOOS != "windows" {
			return err
		}
		old := exe + ".nexus-supervisor"
		if err := os.Rename(backup, old); err != nil {
			return err
		}
	}
	move := os.Link
	if runtime.GOOS == "windows" {
		move = os.Rename
	}
	if err := move(exe, backup); err != nil {
		return err
	}
	err := os.Rename(next, exe)
	if err == nil {
		err = validate()
		if err == nil {
			_ = os.Remove(backup)
			return nil
		}
		if runtime.GOOS == "windows" {
			if undo := os.Rename(exe, next); undo != nil {
				return errors.Join(err, fmt.Errorf("move failed build aside: %w", undo))
			}
		}
	} else if runtime.GOOS != "windows" {
		_ = os.Remove(backup)
		return err
	}
	if undo := os.Rename(backup, exe); undo != nil {
		return errors.Join(err, fmt.Errorf("restore %s: %w", backup, undo))
	}
	return fmt.Errorf("Host upgrade rolled back: %w", err)
}
