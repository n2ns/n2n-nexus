package service

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Running reports whether process pid exists.
func Running(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// A process of another logon session, such as the service's, cannot be opened.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

// PortOwner is "PID <pid>: <command line>" of the process listening on TCP port, "" when it is not known.
func PortOwner(port int) string { return portOwner(port) }

// PortInUse reports whether a failed listen says that the port is taken.
func PortInUse(err error) bool { return errors.Is(err, windows.WSAEADDRINUSE) }
