package relay

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPairingCodes(t *testing.T) {
	for code, want := range map[string]Pairing{
		"nexus://relay?url=wss%3A%2F%2Frelay.example&token=s3cret-_&name=home%20pc\n":  {"wss://relay.example", "s3cret-_", "home pc", ""},
		"nexus://relay?url=wss://relay.example/n/&token=s3cret&name=家":                 {"wss://relay.example/n/", "s3cret", "家", ""},
		"  nexus://relay?url=ws%3A%2F%2F127.0.0.1%3A5801&token=s3cret&name=test  \r\n": {"ws://127.0.0.1:5801", "s3cret", "test", ""},
	} {
		if got, err := ParseCode(code); err != nil || got != want {
			t.Errorf("%q: %+v, %v", code, got, err)
		}
	}
	for _, code := range []string{
		"", "s3cret", "nexus://pair?url=wss://relay.example&token=s3cret", "nexus://other?url=wss://relay.example&token=s3cret",
		"nexus://relay?url=wss://relay.example", "nexus://relay?token=s3cret", "nexus://relay?url=wss://relay.example&token=s3cret%0Ax",
		"nexus://relay?url=ws://relay.example&token=s3cret", "nexus://relay?url=ws://localhost&token=s3cret",
		"nexus://relay?url=https://relay.example&token=s3cret", "nexus://relay?url=ws://127.0.0.1.example&token=s3cret",
		"nexus://relay?url=wss://a:s3cret@relay.example&token=s3cret", "nexus://relay?url=wss://relay.example?x=1&token=s3cret%",
	} {
		_, err := ParseCode(code)
		if err == nil {
			t.Errorf("%q is accepted", code)
		} else if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: the error quotes the token: %v", code, err)
		}
	}
	for address, want := range map[string]string{
		"wss://relay.example": "wss://relay.example/api/host", "wss://relay.example/": "wss://relay.example/api/host",
		"wss://relay.example/n/": "wss://relay.example/n/api/host",
	} {
		if got, err := (Pairing{URL: address}).hostURL(); err != nil || got != want {
			t.Errorf("%s: %s, %v", address, got, err)
		}
	}
}

func TestPairingFile(t *testing.T) {
	dir := t.TempDir()
	if p, err := Load(dir); p != nil || err != nil {
		t.Fatalf("without a pairing: %v, %v", p, err)
	}
	if had, err := Remove(dir, ""); had || err != nil {
		t.Fatalf("removed %v, %v", had, err)
	}
	path := filepath.Join(dir, pairingFile)
	// A file that others can read does not pass its access on, nor does one left behind by a crash.
	for _, name := range []string{path, path + ".tmp"} {
		if err := os.WriteFile(name, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, token := range []string{"first", "second"} {
		want := Pairing{URL: "wss://relay.example", Token: token, Name: "home"}
		if err := Save(dir, want); err != nil {
			t.Fatal(err)
		}
		all, err := Load(dir)
		if err != nil || len(all) != 1 || all[0].At == "" {
			t.Fatalf("%+v, %v", all, err)
		}
		if all[0].At = ""; all[0] != want {
			t.Fatalf("%+v", all)
		}
		if runtime.GOOS != "windows" { // private_windows_test.go
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("mode %v, %v", info.Mode(), err)
			}
		}
	}
	if err := Save(dir, Pairing{URL: "ws://relay.example", Token: "x"}); err == nil {
		t.Fatal("an address without TLS is stored")
	}
	if had, err := Remove(dir, ""); !had || err != nil {
		t.Fatalf("removed %v, %v", had, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestSeveralPairings(t *testing.T) {
	dir := t.TempDir()
	// As a host that knew only one relay has stored it.
	if err := os.WriteFile(filepath.Join(dir, pairingFile), []byte(`{"url":"wss://a.example","token":"old","name":"home"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"wss://b.example", "wss://c.example", "wss://A.example/"} {
		if err := Save(dir, Pairing{URL: address, Token: "new"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(Addresses(dir), " "); got != "wss://A.example/ wss://b.example wss://c.example" {
		t.Fatal(got)
	}
	if all, _ := Load(dir); all[0].Token != "new" {
		t.Fatal("the old token of the first relay is still there")
	}
	if had, err := Remove(dir, "wss://b.example/"); !had || err != nil {
		t.Fatal(had, err)
	}
	if had, err := Remove(dir, "wss://b.example"); had || err != nil {
		t.Fatal(had, err)
	}
	if got := strings.Join(Addresses(dir), " "); got != "wss://A.example/ wss://c.example" {
		t.Fatal(got)
	}
}
