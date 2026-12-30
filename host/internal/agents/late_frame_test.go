package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"slices"
	"sync"
	"testing"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/modules"
)

// phone is a server whose slow host has a frame with "late": true, but handles it only when the test lets it.
type phone struct {
	*harness
	srv         *api.Server
	begun, late chan struct{}
}

func newPhone(t *testing.T) *phone {
	t.Helper()
	h := start(t, listenWait(300*time.Millisecond))
	p := &phone{h, nil, make(chan struct{}), make(chan struct{})}
	hold := func(late bool) {
		if late {
			close(p.begun)
			<-p.late
		}
	}
	p.srv = api.New(api.Options{Version: "test", Contract: testContract, Clock: h.clk, RateLimit: 10000, RateBurst: 10000, Logger: log.New(io.Discard, "", 0), SessionOf: h.ag.SessionOf, LinkClosed: h.ag.LinkClosed, Modules: modules.New(h.st, h.clk)})
	h.ag.Register(p.srv)
	read := h.ag.locked(api.Tool(readArgs{Count: 10}, h.ag.toolRead))
	p.srv.Register("read", func(c api.Call) (any, error) { hold(c.InstanceID == "late"); return read(c) })
	p.srv.SetHook(func(ctx context.Context, client string, input map[string]any) (map[string]any, error) {
		hold(input["late"] == true)
		return h.ag.Hook(ctx, client, input)
	})
	h.hook("codex", "SessionStart", "pc")
	return p
}

func (p *phone) open() *device {
	d := &device{t: p.t, answers: make(chan map[string]any, 20)}
	d.link = p.srv.OpenLink("device:phone", func(ctx context.Context, frame any) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		raw, _ := json.Marshal(frame)
		var answer map[string]any
		_ = json.Unmarshal(raw, &answer)
		d.answers <- answer
		return nil
	})
	return d
}

// ask sends the frame that is handled late.
func (p *phone) ask(d *device, event string) {
	p.t.Helper()
	if event == "read" {
		d.last++
		if err := d.link.Receive(fmt.Appendf(nil, `{"id":%d,"call":{"tool":"read","args":{},"instanceId":"late","caller":{"client":%q,"sessionId":"p"},"confirm":true}}`, d.last, direct)); err != nil {
			p.t.Fatal(err)
		}
	} else {
		d.ask(event, map[string]any{"confirm": true, "late": true})
	}
	<-p.begun
}

var lateEvents = []string{"PostToolUse", "UserPromptSubmit", "Stop", "read", "BackgroundWait", "SessionEnd"}

// The host handles a frame of the old link only after the SessionStart of the
// new one: it marks nothing as delivered and does not change the session. The
// old link ends before that, or stays because the host has not noticed its end.
func TestLateFrameOfTheOldLink(t *testing.T) {
	for _, noticed := range []bool{true, false} {
		for _, event := range lateEvents {
			t.Run(fmt.Sprint(event, " noticed ", noticed), func(t *testing.T) {
				p := newPhone(t)
				first := p.open()
				first.output(first.ask("SessionStart", nil))
				id := p.send("pc", direct+":p", "important", false)
				p.ask(first, event)
				closed := make(chan struct{})
				end := func() { first.link.Close(); close(closed) }
				if noticed {
					first.link.End()
					go end()
				}
				second := p.open()
				second.output(second.ask("SessionStart", map[string]any{"source": "resume"}))
				close(p.late)
				if noticed {
					<-closed
				} else {
					first.link.Receive([]byte(`{"beat":true}`))
					time.Sleep(50 * time.Millisecond)
				}
				eq(t, p.count("SELECT COUNT(*) FROM unconfirmed_deliveries"), 0)
				eq(t, p.status(direct+":p"), "idle")
				// No Stop: the new link has begun no turn.
				if wake := second.wake(); wake["messageIds"] == nil || !slices.Equal(wake["messageIds"].([]any), []any{id}) {
					t.Fatalf("the new link got %v", wake)
				}
				if !noticed {
					end()
				}
				second.link.Close()
			})
		}
	}
}

// A page that is loaded again starts anew on the same link.
func TestLateFrameOfTheSameLink(t *testing.T) {
	for _, event := range lateEvents {
		t.Run(event, func(t *testing.T) {
			p := newPhone(t)
			d := p.open()
			d.output(d.ask("SessionStart", nil))
			p.send("pc", direct+":p", "important", false)
			p.ask(d, event)
			d.output(d.ask("SessionStart", map[string]any{"source": "resume"}))
			close(p.late)
			time.Sleep(50 * time.Millisecond)
			eq(t, p.count("SELECT COUNT(*) FROM unconfirmed_deliveries"), 0)
			if wake := d.wake(); wake["wake"] == nil {
				t.Fatalf("got %v", wake)
			}
			d.link.Close()
		})
	}
}

// A program that goes on without a SessionStart: what went into its old link comes again when that ends.
func TestTheEndOfALinkTakesBackWhatWentIntoIt(t *testing.T) {
	p := newPhone(t)
	first := p.open()
	first.output(first.ask("SessionStart", nil))
	id := p.send("pc", direct+":p", "important", false)
	if wake := first.wake(); wake["wake"] == nil {
		t.Fatalf("got %v", wake)
	}
	second := p.open()
	wait := second.ask("BackgroundWait", nil)
	time.Sleep(50 * time.Millisecond)
	first.link.Close()
	if wake := second.output(wait); wake["messageIds"] == nil || !slices.Equal(wake["messageIds"].([]any), []any{id}) {
		t.Fatalf("the new link got %v", wake)
	}
	second.link.Close()
}

// Sessions move between links while the old ones end: each belongs to the last
// link it used, so an old one that ends later never takes it offline.
func TestSessionsMoveBetweenLinks(t *testing.T) {
	p := newPhone(t)
	var programs, olds sync.WaitGroup
	last := make([]*api.Link, 20)
	for i := range last {
		programs.Go(func() {
			for range 20 {
				old := last[i]
				last[i] = p.srv.OpenLink("device:x", func(context.Context, any) error { return nil })
				raw, _ := json.Marshal(map[string]any{"id": 1, "hook": map[string]any{"client": direct, "input": map[string]any{
					"hook_event_name": "SessionStart", "session_id": fmt.Sprint(i), "cwd": "", "machine": testMachine}}})
				if err := last[i].Receive(raw); err != nil {
					t.Error(err)
				}
				if old != nil {
					olds.Go(old.Close)
				}
			}
		})
	}
	programs.Wait()
	olds.Wait()
	without := func() int { p.ag.mu.Lock(); defer p.ag.mu.Unlock(); return len(p.ag.disconnected) }
	p.until("every session on its last link", func() bool { p.ag.mu.Lock(); defer p.ag.mu.Unlock(); return len(p.ag.frames) == len(last) })
	eq(t, without(), 0)
	for _, l := range last {
		l.Close()
	}
	eq(t, without(), len(last))
	eq(t, len(p.ag.frames), 0)
}
