package api

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"nexus/host/internal/clock"
	"nexus/host/internal/protocol"
)

func TestRefusesWhatIsMeantForAnotherHost(t *testing.T) {
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Version: "test", HostID: "a", Contract: contract, Clock: clock.System{}, Logger: log.New(io.Discard, "", 0),
		Health: func() map[string]any { return nil }})
	for id, want := range map[string]int{"": 200, "a": 200, "b": 421} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/health", nil)
		req.Header.Set("X-Nexus-Host", id)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("X-Nexus-Host %q: got %d, want %d", id, rec.Code, want)
		}
	}
}
