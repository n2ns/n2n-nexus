package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nexus/host/internal/clock"
	"nexus/host/internal/protocol"
)

func TestPairingRoutes(t *testing.T) {
	c, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	var issued, redeemed int
	opts := Options{Contract: c, Clock: clock.System{}, RateLimit: 100, RateBurst: 100,
		Pairing: func(context.Context) (int, any) {
			issued++
			return 200, map[string]bool{"ok": true}
		},
		Redeem: func(code string) (int, any) {
			redeemed++
			if code != "012345" {
				return 404, errorBody("Unknown code")
			}
			return 200, map[string]string{"link": "test"}
		},
	}
	for _, tc := range []struct {
		path, addr, body string
		lan              bool
		status           int
	}{
		{"/api/pairing", "127.0.0.1:1", "", false, 200},
		{"/api/pairing", "192.0.2.1:1", "{}", true, 403},
		{"/api/pair", "192.0.2.1:1", `{"code":"012345"}`, false, 403},
		{"/api/pair", "192.0.2.1:1", `{"code":"012345"}`, true, 200},
		{"/api/pair", "[::1]:1", `{"code":"654321"}`, false, 404},
		{"/api/pair", "[::1]:1", `{"code":"1a3456"}`, false, 400},
	} {
		opts.LAN = tc.lan
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		r.Host = "localhost"
		r.RemoteAddr = tc.addr
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		New(opts).ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s from %s got %d, want %d", tc.path, tc.addr, w.Code, tc.status)
		}
	}
	if issued != 1 || redeemed != 2 {
		t.Fatalf("issued %d, redeemed %d", issued, redeemed)
	}
}
