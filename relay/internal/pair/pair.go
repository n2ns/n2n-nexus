// Package pair makes the line of text with which a host learns the address of
// the relay and its token (Sixer's docs/design.md, section 10).
package pair

import (
	"errors"
	"net/url"
	"strings"
)

// Code is that line. Whoever has it can connect as the host.
func Code(address, token, name string) string {
	return "nexus://relay?url=" + escape(address) + "&token=" + escape(token) + "&name=" + escape(name)
}

// escape writes a space as %20, which every reader of a URL understands.
func escape(text string) string {
	return strings.ReplaceAll(url.QueryEscape(text), "+", "%20")
}

// Address checks the address of a relay, without a path: the devices accept only
// wss://, and ws:// on this computer. A slash at the end does not count.
func Address(text string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(text, "/"))
	good := err == nil && u.Hostname() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" &&
		(u.Scheme == "wss" || u.Scheme == "ws" && u.Hostname() == "127.0.0.1")
	if !good {
		return "", errors.New("the address of the relay must be wss://<host>, or ws://127.0.0.1:<port> on this computer")
	}
	return u.Scheme + "://" + u.Host, nil
}
