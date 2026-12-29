//go:build !windows && !darwin

package update

func startPlatformInstaller(string) error {
	return ErrUnsupportedOS
}
