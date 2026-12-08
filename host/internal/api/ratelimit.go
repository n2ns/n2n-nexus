package api

import (
	"math"
	"sync"
	"time"
)

// RateLimiter is a token bucket per key: `burst` calls at once, refilled at
// `perSecond`. perSecond 0 disables it; burst is at least 1.
type RateLimiter struct {
	mu        sync.Mutex
	perSecond float64
	burst     float64
	now       func() time.Time
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens  float64
	updated time.Time
}

// NewRateLimiter returns a limiter reading the time from now.
func NewRateLimiter(perSecond, burst float64, now func() time.Time) *RateLimiter {
	return &RateLimiter{perSecond: perSecond, burst: math.Max(1, burst), now: now, buckets: map[string]*bucket{}}
}

const maxRateBuckets = 16384

// Take takes one token for key: 0 when allowed, else whole seconds until a token is available.
func (l *RateLimiter) Take(key string) int {
	if l.perSecond <= 0 {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.now()
	l.sweep(t, false)
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= maxRateBuckets {
			l.sweep(t, true)
			if len(l.buckets) >= maxRateBuckets {
				l.evictFullest(t)
			}
		}
		b = &bucket{tokens: l.burst, updated: t}
		l.buckets[key] = b
	}
	avail := math.Min(l.burst, b.tokens+t.Sub(b.updated).Seconds()*l.perSecond)
	if avail >= 1 {
		b.tokens = avail - 1
		b.updated = t
		return 0
	}
	return int(math.Max(1, math.Ceil((1-avail)/l.perSecond)))
}

// sweep drops buckets that have refilled completely, so keys that stop calling do not accumulate.
func (l *RateLimiter) sweep(t time.Time, force bool) {
	if !force && t.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = t
	for k, b := range l.buckets {
		if b.tokens+t.Sub(b.updated).Seconds()*l.perSecond >= l.burst {
			delete(l.buckets, k)
		}
	}
}

func (l *RateLimiter) evictFullest(t time.Time) {
	bestKey := ""
	bestAvail := -1.0
	for k, b := range l.buckets {
		avail := b.tokens + t.Sub(b.updated).Seconds()*l.perSecond
		if bestKey == "" || avail > bestAvail {
			bestKey, bestAvail = k, avail
		}
	}
	if bestKey != "" {
		delete(l.buckets, bestKey)
	}
}
