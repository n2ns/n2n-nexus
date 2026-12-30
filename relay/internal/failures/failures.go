// Package failures slows down whoever tries out tokens or passwords. The relay
// itself sees only connections from the web server in front of it, which tells the
// real address in X-Real-IP.
package failures

import (
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	// free is how many wrong ones in a row have no consequence.
	free       = 5
	firstBlock = 30 * time.Second
	// longestBlock is short, because the good devices of the same household have to
	// wait too. Nobody can guess a token of 256 bits anyway.
	longestBlock = 2 * time.Minute
	// memory is how long a source has to be quiet to be forgotten.
	memory      = 2 * time.Hour
	mostSources = 10_000
)

type tries struct {
	wrong int
	last  time.Time
}

// blockedFor is 30 seconds after the fifth, then twice as long each time, at most
// two minutes.
func (t tries) blockedFor() time.Duration {
	if t.wrong < free {
		return 0
	}
	return min(firstBlock<<min(t.wrong-free, 10), longestBlock)
}

// Failures counts the wrong tries of each source. The zero value is ready.
type Failures struct {
	mu      sync.Mutex
	sources map[netip.Addr]tries
}

// Blocks reports whether the source has to wait.
func (f *Failures) Blocks(source netip.Addr, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, known := f.sources[source]
	return known && now.Before(t.last.Add(t.blockedFor()))
}

// Add counts a wrong try.
func (f *Failures) Add(source netip.Addr, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sources == nil {
		f.sources = map[netip.Addr]tries{}
	}
	if len(f.sources) >= mostSources {
		for a, t := range f.sources {
			if !now.Before(t.last.Add(memory)) {
				delete(f.sources, a)
			}
		}
	}
	t, known := f.sources[source]
	if !known && len(f.sources) >= mostSources {
		return
	}
	if !now.Before(t.last.Add(memory)) {
		t.wrong = 0
	}
	f.sources[source] = tries{t.wrong + 1, now}
}

// Forget is for a source where somebody has a good one.
func (f *Failures) Forget(source netip.Addr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sources, source)
}

// Source is where a request comes from, if the web server in front tells it. One
// household has a whole /64 of IPv6 addresses.
func Source(r *http.Request) (netip.Addr, bool) {
	address, err := netip.ParseAddr(r.Header.Get("X-Real-IP"))
	if err != nil {
		return netip.Addr{}, false
	}
	address = address.Unmap().WithZone("")
	if address.Is6() {
		prefix, _ := address.Prefix(64)
		address = prefix.Addr()
	}
	return address, true
}
