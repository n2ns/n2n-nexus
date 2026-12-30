package config

import (
	"errors"
	"testing"
)

func TestComputerNameIsTheOneOfTheConversations(t *testing.T) {
	set := func() (string, error) { return "Ann的Mac mini\n", nil }
	none := func() (string, error) { return "", errors.New("no scutil") }
	for _, c := range []struct {
		system, host string
		read         func() (string, error)
		want         string
	}{
		{"darwin", "AnndeMac-mini.local", set, "Ann的Mac mini"},
		{"darwin", "AnndeMac-mini.local", none, "AnndeMac-mini"},
		{"linux", "box", set, "box"},
	} {
		if got := computerName(c.system, c.host, c.read); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.system, c.host, got, c.want)
		}
	}
}
