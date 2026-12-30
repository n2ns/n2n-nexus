// Command sixer-update verifies desktop updates without starting a Host.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"nexus/host/internal/update"
)

var version = "dev"

type result struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Error   string `json:"error"`
	update.Details
}

func run(action, root string, zh bool) (result, error) {
	if !update.Enabled() {
		return result{State: update.StateDisabled}, nil
	}
	s := update.LoadStatus(root, version, zh)
	if action == "status" && s.State != update.StateChecking {
		// Answers during an installation too, which holds the lock.
		return output(s, zh), nil
	}
	if err := os.MkdirAll(update.UpdatesDir(root), 0700); err != nil {
		return result{}, err
	}
	lock := flock.New(filepath.Join(update.UpdatesDir(root), "desktop.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return result{}, err
	}
	if !ok && action == "status" {
		return output(s, zh), nil
	}
	if !ok {
		return result{}, update.ErrInstallBusy
	}
	defer lock.Unlock()
	s = update.LoadStatus(root, version, zh)
	switch action {
	case "status":
		// We hold the process lock: a prior check cannot still be in progress.
		if s.State == update.StateChecking {
			s = update.Status{State: update.StateIdle, LastInstall: s.LastInstall}
		}
	case "check", "daily":
		if action == "daily" && s.CheckedAt > 0 && time.Since(time.Unix(s.CheckedAt, 0)) >= 0 && time.Since(time.Unix(s.CheckedAt, 0)) < 24*time.Hour {
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s, err = update.CheckAndSave(ctx, root, version, zh)
	case "install":
		s, err = update.Install(context.Background(), root, version, zh)
	default:
		return result{}, errors.New("unknown updater command")
	}
	if err != nil && !errors.Is(err, update.ErrUpToDate) {
		return result{}, err
	}
	if action == "daily" && s.State == update.StateAvailable {
		if s.NotifiedVersion == s.Version {
			return result{State: update.StateIdle}, nil
		}
		if err := update.MarkNotified(root, version, s.Version, zh); err != nil {
			return result{}, err
		}
	}
	return output(s, zh), nil
}

func output(s update.Status, zh bool) result {
	return result{s.State, s.Version, s.Notes(zh), s.Error, s.Details()}
}

func main() {
	if len(os.Args) != 4 || !filepath.IsAbs(os.Args[2]) || (os.Args[3] != "zh" && os.Args[3] != "en") {
		fmt.Fprintln(os.Stderr, "usage: sixer-update status|check|daily|install <absolute data directory> zh|en")
		os.Exit(2)
	}
	zh := os.Args[3] == "zh"
	response, err := run(os.Args[1], os.Args[2], zh)
	if err != nil {
		response = result{State: update.StateError, Error: update.LocalizeError(err, zh)}
	}
	if json.NewEncoder(os.Stdout).Encode(response) != nil || err != nil {
		os.Exit(1)
	}
}
