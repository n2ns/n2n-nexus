package update

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// macChoices is the file for `installer -applyChoiceChangesXML` that keeps the optional programs as they are
// installed in dir. The names are those of packaging/macos/distribution.xml.
func macChoices(dir string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<array>
`)
	for _, choice := range [][2]string{{"host", "n2n-nexus-host"}, {"worker", "nexus-worker"}, {"client", "Sixer.app"}} {
		selected := 0
		if _, err := os.Stat(filepath.Join(dir, choice[1])); err == nil {
			selected = 1
		} else if _, err := os.Stat(filepath.Join(dir, "Mr Six.app")); err == nil && choice[0] == "client" {
			// The name of the client in earlier bundles. The update installs it under the new one.
			selected = 1
		}
		fmt.Fprintf(&b, `	<dict>
		<key>choiceIdentifier</key>
		<string>%s</string>
		<key>choiceAttribute</key>
		<string>selected</string>
		<key>attributeSetting</key>
		<integer>%d</integer>
	</dict>
`, choice[0], selected)
	}
	b.WriteString("</array>\n</plist>\n")
	return b.String()
}
