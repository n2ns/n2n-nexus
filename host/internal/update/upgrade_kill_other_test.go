//go:build !linux && !windows

package update

import "time"

func killExeDir(string) {
	time.Sleep(100 * time.Millisecond)
}
