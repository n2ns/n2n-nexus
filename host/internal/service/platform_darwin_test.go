package service

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// launchctl bootout returns before launchd has dropped the job; bootstrap
// fails while it is still there.
func TestStopServiceWaitsUntilTheJobIsGone(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"left": "...", "launchctl": `#!/bin/sh
cd "` + dir + `"
case "$1" in
 bootout) touch asked;;
 print)
  [ -e asked ] || exit 0
  left=$(cat left)
  [ -n "$left" ] || exit 113
  printf %s "${left#.}" > left;;
esac
`})
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := stopService(target{}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if left := readFile(t, filepath.Join(dir, "left")); left != "" {
		t.Fatal("returned while launchd still had the job")
	}
}
