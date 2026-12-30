package discovery

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/protocol"
)

// Query is the contract's discovery datagram, as clients send it.
var Query = func() string {
	c, err := protocol.Load()
	if err != nil {
		panic(err)
	}
	return c.Hook.DiscoveryDatagram()
}()

// freeUDPPort returns a UDP port nothing is bound to right now.
func freeUDPPort(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

// query sends payload to the discovery port on loopback and returns the reply, or nil after a timeout.
func query(t *testing.T, port int, payload string) []byte {
	t.Helper()
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return nil
	}
	return buf[:n]
}

func TestAnswersQuery(t *testing.T) {
	port := freeUDPPort(t)
	stop, err := Start(context.Background(), Options{Query: Query, Host: "0.0.0.0", HTTPPort: 5799, DiscoveryPort: port, Version: "1.2.3", HostID: "abc", Name: "工作站"})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	raw := query(t, port, Query)
	if raw == nil {
		t.Fatal("no reply")
	}
	// Keep the original endpoint fields alongside the computer identity.
	if string(raw) != `{"service":"n2n-nexus","version":"1.2.3","host":"0.0.0.0","port":5799,"hostId":"abc","name":"工作站"}` {
		t.Fatalf("reply %s", raw)
	}
	var r Reply
	if err := json.Unmarshal(raw, &r); err != nil || r.Port != 5799 {
		t.Fatalf("reply %s: %v", raw, err)
	}
	for _, other := range []string{"something else", strings.TrimRight(Query, " "), Query + " "} {
		if got := query(t, port, other); got != nil {
			t.Fatalf("answered %q: %s", other, got)
		}
	}
}

func TestStopReleasesPort(t *testing.T) {
	port := freeUDPPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	stop, err := Start(ctx, Options{Query: Query, Host: "192.168.1.5", HTTPPort: 1, DiscoveryPort: port, Version: "v"})
	if err != nil {
		t.Fatal(err)
	}
	if string(query(t, port, Query)) != `{"service":"n2n-nexus","version":"v","host":"192.168.1.5","port":1,"hostId":"","name":""}` {
		t.Fatal("no reply with the bind address")
	}
	cancel()
	stop()
	if got := query(t, port, Query); got != nil {
		t.Fatalf("still answering after stop: %s", got)
	}
	// A restarted host binds the port again.
	stop2, err := Start(context.Background(), Options{Query: Query, Host: "0.0.0.0", HTTPPort: 2, DiscoveryPort: port})
	if err != nil {
		t.Fatal(err)
	}
	stop2()
}

func TestLoopbackDoesNotAnswer(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "localhost", "::1", "127.0.0.2"} {
		port := freeUDPPort(t)
		stop, err := Start(context.Background(), Options{Query: Query, Host: h, HTTPPort: 1, DiscoveryPort: port})
		if err != nil {
			t.Fatal(err)
		}
		if got := query(t, port, Query); got != nil {
			t.Fatalf("%s: answered %s", h, got)
		}
		stop()
	}
	if !AnswersDiscovery("0.0.0.0") || !AnswersDiscovery("10.0.0.1") {
		t.Fatal("LAN addresses must answer")
	}
}

// A reply longer than the query would make the responder an amplifier for a
// forged source address: a query shorter than its reply gets none.
func TestNoReplyLongerThanTheQuery(t *testing.T) {
	port := freeUDPPort(t)
	short := "n2n-nexus/discover"
	stop, err := Start(context.Background(), Options{Query: short, Host: "0.0.0.0", HTTPPort: 5799, DiscoveryPort: port, Version: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if got := query(t, port, short); got != nil {
		t.Fatalf("answered %d bytes with %d: %s", len(short), len(got), got)
	}
}

func TestDiscoveryShortensOnlyName(t *testing.T) {
	port := freeUDPPort(t)
	name := strings.Repeat("站&", 100)
	stop, err := Start(context.Background(), Options{Query: Query, Host: "0.0.0.0", DiscoveryPort: port, HTTPPort: 5799, HostID: "abc", Name: name})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	raw := query(t, port, Query)
	var got Reply
	if err := json.Unmarshal(raw, &got); err != nil || len(raw) > 512 || got.HostID != "abc" || got.Name == "" || !strings.HasPrefix(name, got.Name) || got.Name == name {
		t.Fatalf("discovery response %q: %v", raw, err)
	}
}
