//go:build !windows && !darwin

package update

func startPlatformInstaller(string) (int, error) {
	return 0, ErrUnsupportedOS
}

func platformInstallerRunning(int, string) bool { return false }
