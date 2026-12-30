package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nexus/host/internal/clock"
	"nexus/host/internal/protocol"
)

func TestGuardAcceptsIPv6ZoneID(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, Logger: log.New(io.Discard, "", 0),
		Health: func() map[string]any { return nil }})
	for _, hostHeader := range []string{"[fe80::1%25eth0]:5688", "[fe80::1%25en0]", "[fe80::abcd%eth0]:5688"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/health", nil)
		req.Host = hostHeader
		req.RequestURI = "/health"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("Host %q: got %d (%s), want 200", hostHeader, rec.Code, rec.Body.String())
		}
	}
}

type failOnRead struct {
	read bool
}

func (f *failOnRead) Read([]byte) (int, error) {
	f.read = true
	return 0, io.EOF
}

func TestHookAddressRateLimitRunsBeforeReadingBody(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, RateLimit: 0.001, RateBurst: 1, Logger: log.New(io.Discard, "", 0)})
	for i := 0; i < AddressLimitFactor; i++ {
		body := fmt.Sprintf(`{"client":"codex","input":{"hook_event_name":"Stop","session_id":"s-%d"}}`, i)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hook", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:12345"
		req.RequestURI = "/api/hook"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d: got %d, want 200", i, rec.Code)
		}
	}
	probe := &failOnRead{}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hook", probe)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:12345"
	req.RequestURI = "/api/hook"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over address limit: got %d, want 429", rec.Code)
	}
	if probe.read {
		t.Fatal("serveHook read the request body after the client address was already rate limited")
	}
}

func TestRateLimiterSweepReclaimsRefilledBucketsAndCapsGrowth(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	lim := NewRateLimiter(1, 2, func() time.Time { return now })
	// Drain "k" at t=0 (2 tokens taken).
	if lim.Take("k") != 0 || lim.Take("k") != 0 {
		t.Fatal("initial burst failed")
	}
	// Rejected call at t=0.9s (< 1 token refilled).
	now = now.Add(900 * time.Millisecond)
	if lim.Take("k") == 0 {
		t.Fatal("expected 429 at 0.9s")
	}
	// By t=61s (> 1 minute sweep interval, and > 2s since last accepted token), "k" is completely full and must be swept.
	// Also check a second key "k2" drained at t=59.0s, rejected at t=59.9s, and swept at t=61.1s (2.1s after drain -> full!).
	now = time.Unix(1_700_000_000, 0).Add(59 * time.Second)
	if lim.Take("k2") != 0 || lim.Take("k2") != 0 {
		t.Fatal("k2 burst failed")
	}
	now = now.Add(900 * time.Millisecond) // 59.9s
	if lim.Take("k2") == 0 {
		t.Fatal("expected k2 429 at 59.9s")
	}
	now = time.Unix(1_700_000_000, 0).Add(61100 * time.Millisecond) // 61.1s: 2.1s since k2 drained -> k2 has 2.0 full tokens!
	lim.Take("trigger")
	lim.mu.Lock()
	_, k2Pinned := lim.buckets["k2"]
	lim.mu.Unlock()
	if k2Pinned {
		t.Fatal("completely refilled bucket k2 remained pinned in memory because a rejected call refreshed its timestamp")
	}

	// Flooding with distinct keys within one minute must remain bounded.
	for i := 0; i < 20_000; i++ {
		lim.Take(fmt.Sprintf("flood-%d", i))
	}
	lim.mu.Lock()
	n := len(lim.buckets)
	lim.mu.Unlock()
	if n > 16384 {
		t.Fatalf("buckets grew unbounded to %d entries", n)
	}
}

func TestSlowRequestBodyTimesOutWithoutAffectingLongHooks(t *testing.T) {
	prev := bodyReadTimeout
	bodyReadTimeout = 100 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = prev })

	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, Logger: log.New(io.Discard, "", 0)})
	srv.SetHook(func(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
		select {
		case <-time.After(250 * time.Millisecond):
			return map[string]any{"timeout": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1) A stalled request body must time out with 400 after bodyReadTimeout.
	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "POST /api/hook HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nContent-Length: 64\r\n\r\n{\"cl")
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	nRead, readErr := conn.Read(buf)
	if !bytes.Contains(buf[:nRead], []byte("400 Bad Request")) {
		t.Fatalf("slow body: n=%d err=%v reply=%q", nRead, readErr, string(buf[:nRead]))
	}

	// 2) Once the body is read, the deadline is cleared so a long-polling hook (> bodyReadTimeout) completes with 200.
	res, err := http.Post(ts.URL+"/api/hook", "application/json", bytes.NewBufferString(`{"client":"codex","input":{"hook_event_name":"BackgroundWait","session_id":"s"}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("long-polling hook got %d, want 200", res.StatusCode)
	}
}

func TestPreBodyRejectionsAnswerImmediatelyOnStalledBody(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", Contract: contract, Clock: clock.System{}, RateLimit: 0.001, RateBurst: 1, Logger: log.New(io.Discard, "", 0)})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Exhaust the per-address hook budget over HTTP first.
	for i := 0; i < AddressLimitFactor; i++ {
		body := fmt.Sprintf(`{"client":"codex","input":{"hook_event_name":"Stop","session_id":"s-%d"}}`, i)
		res, err := http.Post(ts.URL+"/api/hook", "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("call %d: got %d, want 200", i, res.StatusCode)
		}
	}

	assertImmediateReply := func(name, rawReq, wantStatus string) {
		t.Helper()
		conn, err := net.Dial("tcp", ts.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		// Close conn before ts.Close() so an unfixed blocked handler unblocks on test failure.
		defer conn.Close()
		if _, err := io.WriteString(conn, rawReq); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 512)
		nRead, readErr := conn.Read(buf)
		reply := string(buf[:nRead])
		if !bytes.Contains(buf[:nRead], []byte(wantStatus)) || !bytes.Contains(bytes.ToLower(buf[:nRead]), []byte("connection: close")) {
			t.Fatalf("%s: expected immediate %s with Connection: close before body arrived; n=%d err=%v reply=%q", name, wantStatus, nRead, readErr, reply)
		}
	}

	// 1) Over-limit POST /api/hook with Content-Length: 1024 and stalled body must answer 429 immediately without draining r.Body.
	assertImmediateReply(
		"hook address 429",
		"POST /api/hook HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nContent-Length: 1024\r\n\r\n{\"cl",
		"429 Too Many Requests",
	)

	// 2) Guard-rejected POST (browser Origin) with stalled chunked body must answer 403 immediately without draining r.Body.
	assertImmediateReply(
		"guard 403",
		"POST /api/tools/call HTTP/1.1\r\nHost: 127.0.0.1\r\nOrigin: https://evil.example\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n",
		"403 Forbidden",
	)
}
