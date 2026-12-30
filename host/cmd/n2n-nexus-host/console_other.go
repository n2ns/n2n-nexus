//go:build !windows

package main

import "log"

// attachConsole is needed only for the windowsgui build.
func attachConsole() {}

// trayExecutable: only Windows ships a separate tray build.
func trayExecutable(self string) string { return self }

// launchTray: only Windows ships a separate tray build.
func launchTray(string, []string) bool { return false }

func dispatchServiceUpdate(int) bool               { return false }
func trayServiceUpdateRecovery() func(*log.Logger) { return nil }
func serviceUpdateCommand([]string) int            { return 2 }
