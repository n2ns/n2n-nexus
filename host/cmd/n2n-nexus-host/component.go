package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/program"
	"nexus/host/internal/service"
	"nexus/host/internal/update"
)

func installedBundle() string {
	v := config.BundleVersion
	if v == "" {
		v = version
	}
	return update.BundleVersion(executable(), v)
}

func componentRoot(exe, root string) (string, error) {
	if root != "" {
		return filepath.Abs(root)
	}
	return service.UpdateRoot(exe)
}

func componentUpdate(args []string, out io.Writer) error {
	pos, root, err := extractRootFlag(args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("expected auto-update check|run|on|off|status [--root <dir>]")
	}
	build, err := update.HostBuild(version)
	if err != nil {
		return err
	}
	if pos[0] == "info" {
		return json.NewEncoder(out).Encode(build)
	}
	exe := program.Console(executable())
	root, err = componentRoot(exe, root)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	defer cancel()
	switch pos[0] {
	case "on", "off":
		if pos[0] == "on" && !update.Enabled() {
			return update.ErrDisabled
		}
		if err := update.SetHostAuto(root, pos[0] == "on"); err != nil {
			return err
		}
	case "status":
	case "check":
		e, err := update.CheckHost(ctx, build)
		if err != nil {
			return err
		}
		if e != nil {
			fmt.Fprintf(out, "Host %s available (installed %s).\n", e.Version, version)
		} else {
			fmt.Fprintf(out, "Host %s: no newer release.\n", version)
		}
		return nil
	case "startup", "run":
		if pos[0] == "startup" && !update.HostAuto(root) {
			return nil
		}
		if !update.Enabled() {
			return update.ErrDisabled
		}
		return update.InstallHost(ctx, exe, root, build, out)
	default:
		return errors.New("unknown auto-update action")
	}
	fmt.Fprintf(out, "N2N Nexus Host %s; automatic updates: %t; channel configured: %t\n", version, update.HostAuto(root), update.Enabled())
	return nil
}
