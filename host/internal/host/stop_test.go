package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/n2ns/n2n-nexus/host/internal/config"
)

// Stop lets a background wait retry on the restarted host.
func TestStopAnswersHeldWait(t *testing.T) {
	const want = `{"output":{"timeout":true}}`
	settings := config.Defaults()
	settings.Port = 0
	h, err := Start(Options{Version: "test", DataDir: t.TempDir(), Settings: settings, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(h.Stop)
	t.Cleanup(stop) // a failed step below does not leave the host running
	base := fmt.Sprintf("http://%s", h.Addr)
	post := func(path string, body any) (*http.Response, error) {
		raw, _ := json.Marshal(body)
		return http.Post(base+path, "application/json", bytes.NewReader(raw))
	}
	hook := func(event string, extra map[string]any) map[string]any {
		input := map[string]any{"hook_event_name": event, "session_id": "s", "cwd": "/tmp/x", "machine": map[string]any{"hostname": "box", "platform": "linux", "environment": "", "utcOffset": 0}}
		for k, v := range extra {
			input[k] = v
		}
		return map[string]any{"client": "codex", "input": input}
	}
	for _, step := range []map[string]any{hook("SessionStart", nil)} {
		if res, err := post("/api/hook", step); err != nil || res.StatusCode != 200 {
			t.Fatalf("SessionStart: %v %v", res, err)
		} else {
			res.Body.Close()
		}
	}
	type result struct {
		status int
		body   string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		res, err := post("/api/hook", hook("BackgroundWait", nil))
		if err != nil {
			done <- result{err: err}
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		done <- result{status: res.StatusCode, body: string(b)}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var status string
		if err := h.store.DB.QueryRow("SELECT status FROM session_states WHERE id = 'codex:s'").Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "listening" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hook was not held")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	select {
	case r := <-done:
		if r.err != nil || r.status != 200 || r.body != want {
			t.Fatalf("held wait got %d %q %v; want 200 %s", r.status, r.body, r.err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("held hook did not return")
	}
}
