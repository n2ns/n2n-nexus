package update

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestMacChoicesKeepWhatIsInstalled(t *testing.T) {
	dir := t.TempDir()
	selected := func() string {
		found := regexp.MustCompile(`<string>(host|worker|client)</string>[^/]*/key>\s*<string>selected</string>\s*<key>attributeSetting</key>\s*<integer>(\d)</integer>`).
			FindAllStringSubmatch(macChoices(dir), -1)
		text := ""
		for _, m := range found {
			text += m[1] + m[2] + " "
		}
		return text
	}
	if got := selected(); got != "host0 worker0 client0 " {
		t.Fatalf("nothing installed: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "n2n-nexus-host"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := selected(); got != "host1 worker0 client0 " {
		t.Fatalf("host installed: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "nexus-worker"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := selected(); got != "host1 worker1 client0 " {
		t.Fatalf("host and worker installed: %q", got)
	}
	if err := os.Mkdir(filepath.Join(dir, "Sixer.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := selected(); got != "host1 worker1 client1 " {
		t.Fatalf("both installed: %q", got)
	}
	for _, file := range []string{"nexus-worker", "n2n-nexus-host"} {
		if err := os.Remove(filepath.Join(dir, file)); err != nil {
			t.Fatal(err)
		}
	}
	if got := selected(); got != "host0 worker0 client1 " {
		t.Fatalf("only Sixer: %q", got)
	}
	if err := os.Rename(filepath.Join(dir, "Sixer.app"), filepath.Join(dir, "Mr Six.app")); err != nil {
		t.Fatal(err)
	}
	if got := selected(); got != "host0 worker0 client1 " {
		t.Fatalf("only Sixer under its earlier name: %q", got)
	}
}
