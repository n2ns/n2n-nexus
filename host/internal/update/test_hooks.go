package update

// ConfigureForTest temporarily overrides package-level update configuration for
// cross-package tests (tray, control) and returns a restore function.
func ConfigureForTest(baseURL, pubKeyBase64, platform string, installer func(string) error) func() {
	oldURL := releaseURL
	oldKey := publicKeyOverride
	oldPlatform := platformKey
	oldInstaller := runInstaller

	releaseURL = baseURL
	publicKeyOverride = pubKeyBase64
	if platform != "" {
		platformKey = platform
	}
	if installer != nil {
		runInstaller = installer
	}
	return func() {
		releaseURL = oldURL
		publicKeyOverride = oldKey
		platformKey = oldPlatform
		runInstaller = oldInstaller
	}
}
