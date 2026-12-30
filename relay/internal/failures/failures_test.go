package failures

import (
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func source(t *testing.T, text string) netip.Addr {
	t.Helper()
	address, ok := Source(&http.Request{Header: http.Header{"X-Real-Ip": {text}}})
	if !ok {
		t.Fatalf("no source in %q", text)
	}
	return address
}

func TestBlocksOnlyTheSourceThatKeepsFailing(t *testing.T) {
	var f Failures
	bad, good, start := source(t, "2001:db8::1"), source(t, "192.0.2.1"), time.Now()
	expect := func(want bool, from netip.Addr, at time.Time) {
		t.Helper()
		if f.Blocks(from, at) != want {
			t.Errorf("blocked: %v, want %v", !want, want)
		}
	}
	for range free {
		expect(false, bad, start)
		f.Add(bad, start)
	}
	expect(true, source(t, "2001:db8::ffff"), start)
	expect(false, good, start)

	later := start.Add(firstBlock)
	expect(false, bad, later)
	f.Add(bad, later)
	expect(true, bad, later.Add(firstBlock))
	expect(false, bad, later.Add(2*firstBlock))
	for range 100 {
		f.Add(bad, later)
	}
	expect(true, bad, later.Add(longestBlock-1))
	expect(false, bad, later.Add(longestBlock))
	f.Forget(bad)
	expect(false, bad, later)

	if source(t, "::ffff:192.0.2.1") != good {
		t.Error("the same IPv4 address in the form of IPv6 is another source")
	}
	if _, ok := Source(&http.Request{Header: http.Header{}}); ok {
		t.Error("a source without the header")
	}
}
