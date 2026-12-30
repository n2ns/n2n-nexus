package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/program"
	"nexus/host/internal/service"
	"nexus/host/internal/update"
)

func autoUpdate(args []string) int {
	if len(args) > 0 && (args[0] == "status" || args[0] == "check") {
		if len(args) != 1 {
			fmt.Fprintf(os.Stderr, "auto-update %s: unexpected argument %q\n", args[0], args[1])
			return 2
		}
		if err := updateQuery(args[0], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "auto-update:", err)
			return 1
		}
		return 0
	}
	if len(args) > 0 && (args[0] == "service-start" || args[0] == "service-login") {
		return serviceUpdateCommand(args)
	}
	if len(args) > 0 && (args[0] == "on" || args[0] == "off") {
		if err := setHostStartupUpdates(args[0], args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "auto-update %s: %v\n", args[0], err)
			return 1
		}
		fmt.Printf("Automatic updates at the start of the host are %s.\n", args[0])
		return 0
	}
	if len(args) == 1 && args[0] == "info" {
		build, err := update.LocalBuild(version)
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(build)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) == 0 || (args[0] != "run" && args[0] != "startup") {
		if len(args) > 0 {
			fmt.Fprintf(os.Stderr, "auto-update: unknown action %q\n", args[0])
		}
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	// Without --root: NEXUS_ROOT, the installed service's root or the platform default.
	pos, root, err := extractRootFlag(args[1:])
	if err == nil && len(pos) != 0 {
		err = fmt.Errorf("unexpected argument %q", pos[0])
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "auto-update %s: %v\n", args[0], err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	var out, errOut io.Writer = os.Stdout, os.Stderr
	if args[0] == "startup" {
		log := host.UpdateLogWriter(config.LogDir())
		defer log.Close()
		out, errOut = log, log
		if root == "" {
			return 2
		}
		enabled, err := prepareHostUpdate(ctx, "startup", root)
		if err != nil {
			fmt.Fprintln(errOut, "startup update:", err)
			return 1
		}
		if !enabled {
			return 0
		}
	}
	if err := runUpdate(ctx, root, args[0] == "startup", out); err != nil {
		fmt.Fprintln(errOut, "auto-update:", err)
		return 1
	}
	return 0
}

func updateQuery(action string, out io.Writer) error {
	if action == "status" {
		file, err := updateRootFile()
		if err != nil {
			return err
		}
		_, err = os.Stat(filepath.Join(filepath.Dir(file), "host-updates-disabled"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		stable := update.StableVersion(version)
		fmt.Fprintf(out, "N2N Nexus Host %s; automatic updates: %t; channel configured: %t\n", version, stable && os.IsNotExist(err), stable)
		root, err := updateRoot()
		if err != nil {
			return err
		}
		if m := update.ManualUpdate(root, version); m.Failed != "" {
			fmt.Fprintf(out, "Host %s did not start and the previous version was restored: %s\nIt is not installed automatically again. To try it once more: n2n-nexus-host auto-update run\n", m.Version, m.Failed)
		} else if m.Version != "" {
			fmt.Fprintf(out, "Host %s needs a manual upgrade; see its release notes.\n", m.Version)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	next, err := update.Available(ctx, version)
	if err != nil {
		return err
	}
	if next == "" {
		fmt.Fprintf(out, "Host %s: no newer release.\n", version)
	} else {
		fmt.Fprintf(out, "Host %s available (installed %s).\n", next, version)
	}
	return nil
}

// runUpdate upgrades this installation. Without a data directory from the
// command line or NEXUS_ROOT it uses the one recorded for this installation.
func runUpdate(ctx context.Context, root string, startup bool, out io.Writer) error {
	if root == "" {
		var err error
		if root, err = updateRoot(); err != nil {
			return err
		}
	}
	return update.Run(ctx, version, root, startup, out)
}

// updateRoot is the data directory of this installation's host: NEXUS_ROOT,
// the recorded one, the installed service's or the platform default.
func updateRoot() (string, error) {
	if os.Getenv("NEXUS_ROOT") == "" {
		if saved, err := savedUpdateRoot(); err != nil || saved != "" {
			return saved, err
		}
	}
	exe, _ := program.Stable(program.Console(executable()))
	return service.UpdateRoot(exe)
}
