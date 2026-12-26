package service

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsInstallLayout(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	dir := filepath.Join(local, "Programs", "N2N Nexus")
	if DefaultInstallDir() != dir {
		t.Fatalf("default = %q", DefaultInstallDir())
	}
}

func TestMigrateDefaultOnly(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	dir := DefaultInstallDir()
	legacy := legacyInstallDir(dir)
	old := filepath.Join(local, "Programs", "n2n-nexus-host")
	if legacy != old || legacyInstallDir(filepath.Join(local, "Custom")) != "" {
		t.Fatal("wrong migration scope")
	}
	for _, name := range installedPrograms {
		if !legacyProgram(WindowsRunValue(filepath.Join(old, name)), legacy, name) || legacyProgram(filepath.Join(old, name), "", name) || legacyProgram(filepath.Join(dir, name), legacy, name) || legacyProgram(filepath.Join(old, "other.exe"), legacy, name) {
			t.Fatal("wrong legacy registration match")
		}
	}
}

func TestMigrateLoginTask(t *testing.T) {
	const old = `C:\O'Brien\Programs\n2n-nexus-host\n2n-nexus-host-tray.exe`
	const next = `C:\O'Brien\Programs\N2N Nexus\n2n-nexus-host-tray.exe`
	fixture := strings.NewReplacer("Get-ScheduledTask ", "Get-FixtureTask ", "Set-ScheduledTask ", "Set-FixtureTask ").Replace(migrateLoginTaskScript(old, next))
	if strings.Contains(fixture, "-ScheduledTask ") {
		t.Fatal("live task operation")
	}
	script := `$PSModuleAutoLoadingPreference='None'
Import-Module Microsoft.PowerShell.Utility,ScheduledTasks -ErrorAction Stop
$global:count=0
function Get-FixtureTask {param($TaskName,$TaskPath,$ErrorAction)
 if ($TaskName -ne 'n2n-nexus-host-startup-update' -or $TaskPath -ne '\'){throw 'wrong lookup'}
 return $global:record
}
function Set-FixtureTask {param($TaskName,$TaskPath,$Action)
 if ($TaskName -ne 'n2n-nexus-host-startup-update' -or $TaskPath -ne '\' -or $Action.Execute -ne ` + psQuote(next) + ` -or $Action.Arguments -ne 'auto-update service-login'){throw 'wrong registration'}
 $global:count++
}
$global:record=$null
` + fixture + `
$global:record=[pscustomobject]@{Actions=@([pscustomobject]@{Execute='D:\custom.exe';Arguments='auto-update service-login'})}
` + fixture + `
if ($count -ne 0) {throw 'changed a custom registration'}
$global:record.Actions[0].Execute=` + psQuote(old) + "\n" + fixture + `
if ($count -ne 1){throw 'missing migration'}
Write-Output 'verified'
`
	if code, out, err := RunPowerShell(script); code != 0 || err != nil || !strings.Contains(out, "verified") {
		t.Fatalf("%v %d %s", err, code, out)
	}
}

func TestMigrateServiceRetry(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	dir := DefaultInstallDir()
	old := legacyInstallDir(dir)
	src := filepath.Join(local, "release")
	root := filepath.Join(local, "custom data")
	writeFiles(t, src, map[string]string{installedPrograms[0]: "new", installedPrograms[1]: "new tray"})
	writeFiles(t, old, map[string]string{installedPrograms[0]: "old", installedPrograms[1]: "old tray"})
	switched := false
	o := SelfInstallOptions{Exe: filepath.Join(src, installedPrograms[0]), Out: io.Discard, MigrateUpdateRoot: func(from, to string) error {
		if from != filepath.Join(old, installedPrograms[0]) || to != filepath.Join(dir, installedPrograms[0]) {
			t.Fatal("incorrect binding")
		}
		switched = true
		return nil
	}}
	pending := filepath.Join(dir, ".n2n-nexus-host-migration-pending")
	for _, deny := range []bool{true, false} {
		err := installPrograms(o, dir, false, root, func(program, data string, _ SelfInstallOptions) error {
			if data != root || readFile(t, program) != "new" {
				t.Fatal("unexpected task target")
			}
			if deny {
				return errors.New("declined")
			}
			return nil
		})
		_, stat := os.Stat(pending)
		if deny && (err == nil || stat != nil || switched) {
			t.Fatal("declined migration selected the new installation")
		}
		if !deny && (err != nil || !os.IsNotExist(stat) || !switched) {
			t.Fatal("retry did not switch installations")
		}
		if readFile(t, filepath.Join(old, installedPrograms[0])) != "old" {
			t.Fatal("lost prior installation")
		}
	}
}
