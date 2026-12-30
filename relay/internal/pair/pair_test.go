package pair

import (
	"net/url"
	"testing"
)

func TestTheCodeCanBeReadBack(t *testing.T) {
	code := Code("wss://relay.example.com", "abc", "我的 电脑+&=")
	u, err := url.Parse(code)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "nexus" || u.Host != "relay" || q.Get("url") != "wss://relay.example.com" || q.Get("token") != "abc" || q.Get("name") != "我的 电脑+&=" {
		t.Fatal("incorrect host pairing code")
	}
}

func TestOnlyASafeAddress(t *testing.T) {
	for text, want := range map[string]string{
		"wss://relay.example.com":      "wss://relay.example.com",
		"wss://relay.example.com:444/": "wss://relay.example.com:444",
		"ws://127.0.0.1:27608":         "ws://127.0.0.1:27608",
		"ws://relay.example.com":       "",
		"ws://127.0.0.1.example.com":   "",
		"https://relay.example.com":    "",
		"wss://relay.example.com/api":  "",
		"wss://":                       "",
	} {
		if got, err := Address(text); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v", text, got, err)
		}
	}
}
