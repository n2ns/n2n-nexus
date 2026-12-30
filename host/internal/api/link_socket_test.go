package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"nexus/host/internal/clock"
	"nexus/host/internal/modules"
	"nexus/host/internal/protocol"
)

// linkServer is a server on a real socket. Its hook BackgroundWait is held until
// the request ends, and its watch of tasks gives the test the links that watch.
type linkServer struct {
	*Server
	t    *testing.T
	http *httptest.Server
	// waits counts the hooks held now.
	waits   sync.WaitGroup
	watches chan *TaskWatch
	mu      sync.Mutex
	// gone are the sessions that LinkClosed named.
	gone []string
}

func newLinkServer(t *testing.T) *linkServer {
	t.Helper()
	contract, err := protocol.Load()
	if err != nil {
		t.Fatal(err)
	}
	s := &linkServer{t: t, watches: make(chan *TaskWatch, 100)}
	s.Server = New(Options{Version: "test", Contract: contract, Clock: clock.System{}, Modules: modules.New(nil, clock.System{}), Logger: log.New(io.Discard, "", 0),
		LinkClosed: func(ids []string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.gone = append(s.gone, ids...)
		}})
	s.SetHook(func(ctx context.Context, _ string, input map[string]any) (map[string]any, error) {
		if input["hook_event_name"] == "BackgroundWait" {
			s.waits.Add(1)
			defer s.waits.Done()
			<-ctx.Done()
		}
		return nil, nil
	})
	s.SetTaskWatch(func(w *TaskWatch) (func(), error) {
		w.Snapshot(map[string]any{"tasks": []any{}})
		s.watches <- w
		return func() {}, nil
	})
	s.http = httptest.NewServer(s)
	t.Cleanup(func() {
		s.CloseLinks()
		s.http.Close()
	})
	return s
}

func (s *linkServer) dial() *websocket.Conn {
	s.t.Helper()
	conn, _, err := websocket.Dial(s.t.Context(), strings.Replace(s.http.URL, "http", "ws", 1)+linkPath, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	conn.SetReadLimit(-1)
	s.t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func write(t *testing.T, conn *websocket.Conn, frame string) {
	t.Helper()
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(frame)); err != nil {
		t.Fatal(err)
	}
}

// until reads the frames of a link up to the first one that ok accepts.
func until(t *testing.T, conn *websocket.Conn, ok func(map[string]any) bool) {
	t.Helper()
	ctx, done := context.WithTimeout(t.Context(), 5*time.Second)
	defer done()
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var frame map[string]any
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		if ok(frame) {
			return
		}
	}
}

// within fails unless fn returns in time.
func within(t *testing.T, limit time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		stacks := make([]byte, 1<<20)
		t.Fatalf("%s took more than %s\n%s", what, limit, stacks[:runtime.Stack(stacks, true)])
	}
}

func (s *linkServer) closed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, gone := range s.gone {
		if gone == id {
			return true
		}
	}
	return false
}

// A program that stops reading loses its link once it is linkBacklog frames
// behind. Whoever tells it changes never waits for it, nor do the other links.
func TestSlowProgramLosesOnlyItsOwnLink(t *testing.T) {
	s := newLinkServer(t)
	slow, quick := s.dial(), s.dial()
	write(t, slow, `{"id":1,"hook":{"client":"web","input":{"hook_event_name":"BackgroundWait","session_id":"slow"}}}`)
	write(t, slow, `{"id":2,"watchTasks":{}}`)
	watch := <-s.watches
	// More than the buffers of the socket hold.
	big := strings.Repeat("x", 64<<10)
	begin := time.Now()
	for range 2 * linkBacklog {
		watch.Delta(big)
	}
	if took := time.Since(begin); took > time.Second {
		t.Fatalf("telling the changes took %s", took)
	}
	write(t, quick, `{"beat":true}`)
	begin = time.Now()
	until(t, quick, func(f map[string]any) bool { return f["beat"] == true })
	if took := time.Since(begin); took > time.Second {
		t.Fatalf("the other link waited %s", took)
	}
	within(t, 5*time.Second, "ending the slow link", func() {
		for !s.closed("web:slow") {
			time.Sleep(time.Millisecond)
		}
	})
	s.waits.Wait() // its request has ended as well
}

// A program that is gone without a word, such as one on a computer that sleeps
// or has left the network, is noticed by its silence. One that beats stays.
func TestSilentLinkEnds(t *testing.T) {
	before := linkSilence
	linkSilence = 300 * time.Millisecond
	t.Cleanup(func() { linkSilence = before })
	s := newLinkServer(t)
	silent, alive := s.dial(), s.dial()
	for name, conn := range map[string]*websocket.Conn{"silent": silent, "alive": alive} {
		write(t, conn, fmt.Sprintf(`{"id":1,"hook":{"client":"web","input":{"hook_event_name":"BackgroundWait","session_id":%q}}}`, name))
	}
	for range 12 {
		time.Sleep(50 * time.Millisecond)
		write(t, alive, `{"beat":true}`)
	}
	if !s.closed("web:silent") || s.closed("web:alive") {
		t.Fatalf("ended: %v", s.gone)
	}
}

// The end of the host ends every link and its requests at once, and leaves nothing running.
func TestCloseLinksLeavesNothingRunning(t *testing.T) {
	s := newLinkServer(t)
	before := runtime.NumGoroutine()
	for i := range 30 {
		conn := s.dial()
		write(t, conn, fmt.Sprintf(`{"id":1,"hook":{"client":"web","input":{"hook_event_name":"BackgroundWait","session_id":"%d"}}}`, i))
		write(t, conn, `{"id":2,"watchTasks":{}}`)
		<-s.watches
	}
	within(t, 2*time.Second, "closing the links", s.CloseLinks)
	s.waits.Wait()
	s.mu.Lock()
	gone := len(s.gone)
	s.mu.Unlock()
	if gone != 30 {
		t.Fatalf("%d sessions without a link, want 30", gone)
	}
	s.http.Close()
	http.DefaultClient.CloseIdleConnections()
	within(t, 5*time.Second, "ending the goroutines", func() {
		for runtime.NumGoroutine() > before+2 {
			time.Sleep(5 * time.Millisecond)
		}
	})
}

// Sessions move between links while the old ones end: each belongs to the last
// link it used, so an old one that ends later never takes it offline.
func TestSessionsMoveBetweenLinks(t *testing.T) {
	s := newLinkServer(t)
	open := func() *Link {
		return s.OpenLink("device:x", func(context.Context, any) error { return nil })
	}
	event := func(l *Link, session string) {
		raw := fmt.Sprintf(`{"id":1,"hook":{"client":"web","input":{"hook_event_name":"SessionStart","session_id":%q}}}`, session)
		if err := l.Receive([]byte(raw)); err != nil {
			t.Error(err)
		}
	}
	var programs, olds sync.WaitGroup
	last := make([]*Link, 20)
	for i := range last {
		programs.Go(func() {
			for range 50 {
				old := last[i]
				last[i] = open()
				event(last[i], fmt.Sprint(i))
				if old != nil {
					olds.Go(old.Close)
				}
			}
		})
	}
	programs.Wait()
	olds.Wait()
	if len(s.gone) != 0 {
		t.Fatalf("without a link: %v", s.gone)
	}
	for _, l := range last {
		l.Close()
	}
	if len(s.gone) != len(last) || len(s.linkOf) != 0 {
		t.Fatalf("without a link: %v, still known: %v", s.gone, s.linkOf)
	}
}

// The first frame tells the version of the contract, before any answer.
func TestLinkTellsItsContractVersion(t *testing.T) {
	s := newLinkServer(t)
	conn := s.dial()
	write(t, conn, `{"beat":true}`)
	until(t, conn, func(f map[string]any) bool {
		if f["contractVersion"] != float64(s.opts.Contract.Version) {
			t.Fatalf("the first frame is %v", f)
		}
		return true
	})
}
