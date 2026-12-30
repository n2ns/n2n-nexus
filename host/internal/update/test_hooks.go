package update

// ConfigureForTest temporarily overrides package-level update configuration for
// cross-package tests (tray, control) and returns a restore function.
func ConfigureForTest(baseURL, pubKeyBase64, platform string, installer func(string) error) func() {
	oldURL := releaseURL
	oldKey := publicKeyOverride
	oldPlatform := platformKey
	oldInstaller := runInstaller
	oldRunning := installerRunning

	releaseURL = baseURL
	publicKeyOverride = pubKeyBase64
	if platform != "" {
		platformKey = platform
	}
	if installer != nil {
		// It counts as running until the test is over.
		runInstaller = func(path string) (int, error) { return 1, installer(path) }
		installerRunning = func(pid int, _ string) bool { return pid != 0 }
	}
	return func() {
		releaseURL = oldURL
		publicKeyOverride = oldKey
		platformKey = oldPlatform
		runInstaller = oldInstaller
		installerRunning = oldRunning
	}
}
