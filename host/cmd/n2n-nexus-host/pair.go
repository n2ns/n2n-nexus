package main

import (
	"fmt"
	"io"
)

func pairCmd(args []string, out, errOut io.Writer) int {
	fmt.Fprintln(errOut, "Device pairing is not available yet.")
	return 1
}
