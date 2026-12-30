// Package discovery answers LAN discovery queries ("n2n-nexus/discover" on the
// discovery UDP port) when the host listens on a non-loopback address, on an
// IPv4 socket on all interfaces with SO_REUSEADDR. It answers each query with
// {"service":"n2n-nexus","version","host","port","hostId","name"}, where host is the HTTP bind
// address and port the HTTP port.
package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"unicode/utf8"
)

// Options configure the responder.
type Options struct {
	Host          string // the address the HTTP server listens on
	Query         string // the datagram a client broadcasts (discoveryQuery padded to discoveryQueryBytes in contract/hook.json)
	HTTPPort      int
	DiscoveryPort int
	Version       string
	HostID        string
	Name          string
	Logger        *log.Logger
}

// Reply is the answer to a query.
type Reply struct {
	Service string `json:"service"`
	Version string `json:"version"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	HostID  string `json:"hostId"`
	Name    string `json:"name"`
}

// AnswersDiscovery reports whether a host bound to host is reachable from the
// LAN and so answers discovery.
func AnswersDiscovery(host string) bool {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return false
	}
	return !strings.HasPrefix(host, "127.")
}

// Start binds the discovery port and answers queries until ctx ends or the
// returned stop is called; stop closes the socket before it returns. For a
// loopback host it binds nothing and returns a no-op stop.
func Start(ctx context.Context, o Options) (stop func(), err error) {
	if !AnswersDiscovery(o.Host) {
		return func() {}, nil
	}
	// Measure the encoded reply: escaped characters can take more space than
	// the name itself. Shorten only the display name, never the identity.
	answer := Reply{Service: "n2n-nexus", Version: o.Version, Host: o.Host, Port: o.HTTPPort, HostID: o.HostID, Name: o.Name}
	reply, err := json.Marshal(answer)
	for err == nil && len(reply) > len(o.Query) && answer.Name != "" {
		_, size := utf8.DecodeLastRuneInString(answer.Name)
		answer.Name = answer.Name[:len(answer.Name)-size]
		reply, err = json.Marshal(answer)
	}
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: reuseAddr}
	pc, err := lc.ListenPacket(ctx, "udp4", fmt.Sprintf(":%d", o.DiscoveryPort))
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, len(o.Query)+1)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				// A failed send can surface here (ICMP port unreachable on Windows); keep answering.
				if o.Logger != nil {
					o.Logger.Printf("discovery: %v", err)
				}
				continue
			}
			// Never a reply longer than the query: the source address is not
			// verified, and a longer reply would amplify a forged one.
			if string(buf[:n]) == o.Query && len(reply) <= n {
				_, _ = pc.WriteTo(reply, addr)
			}
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			_ = pc.Close()
			<-done
		})
	}
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		}
	}()
	return stop, nil
}
