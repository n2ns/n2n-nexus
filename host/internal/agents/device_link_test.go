package agents

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"slices"
	"testing"
	"time"

	"nexus/host/internal/api"
)

// The sessions of a device have a minute after the end of its link to come
// back, also when a call that the device left behind is done meanwhile.
func TestDeviceSessionGoesOfflineAMinuteAfterItsLink(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "pc")
	srv := api.New(api.Options{Version: "test", Contract: testContract, Clock: h.clk, Logger: log.New(io.Discard, "", 0), SessionOf: h.ag.SessionOf, LinkClosed: h.ag.LinkClosed})
	h.ag.Register(srv)
	srv.SetHook(h.ag.Hook)
	open := func() *api.Link {
		t.Helper()
		answers := make(chan any, 1)
		l := srv.OpenLink("device:phone", func(_ context.Context, frame any) error {
			answers <- frame
			return nil
		})
		raw, _ := json.Marshal(map[string]any{"id": 1, "hook": map[string]any{"client": direct, "input": map[string]any{
			"hook_event_name": "SessionStart", "session_id": "p", "cwd": "/x", "machine": map[string]any{"hostname": "phone", "platform": "linux", "environment": "", "utcOffset": 0}}}})
		if err := l.Receive(raw); err != nil {
			t.Fatal(err)
		}
		<-answers
		return l
	}
	// status is as peers shows it to another session at that time after t0.
	status := func(after time.Duration) string {
		t.Helper()
		h.clk.Set(h.t0.Add(after))
		eq(t, h.codex("pc", "peers", map[string]any{}).status, 200)
		return h.session(direct + ":p").Status
	}
	first := open()
	second := open()                        // the device moved to a new link before the old one ended
	h.hook(direct, "UserPromptSubmit", "p") // also in the middle of a turn
	first.Close()
	if got := status(2 * time.Minute); got == "offline" {
		t.Fatal("the session on a newer link went offline with the old one")
	}
	second.Close()
	if got := status(2*time.Minute + 50*time.Second); got == "offline" {
		t.Fatal("offline within the minute")
	}
	eq(t, status(3*time.Minute+10*time.Second), "offline")

	left := json.RawMessage(`{"tool":"assign_task","args":{"to":"codex:pc","brief":"Work","requestId":"r"},"caller":{"client":"acme","sessionId":"p"}}`)
	code, body := srv.CallLater(t.Context(), "device:phone", left)
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	eq(t, status(4*time.Minute+20*time.Second), "offline")
}

// device is one link of the session acme:p, as a phone has it.
type device struct {
	t       *testing.T
	link    *api.Link
	last    int64
	answers chan map[string]any
}

func (d *device) ask(event string, extra map[string]any) int64 {
	d.t.Helper()
	d.last++
	input := map[string]any{"hook_event_name": event, "session_id": "p", "cwd": "", "machine": testMachine}
	for k, v := range extra {
		input[k] = v
	}
	raw, _ := json.Marshal(map[string]any{"id": d.last, "hook": map[string]any{"client": direct, "input": input}})
	if err := d.link.Receive(raw); err != nil {
		d.t.Fatal(err)
	}
	return d.last
}

// output is the answer to the request id; the others are left out.
func (d *device) output(id int64) hookOutput {
	d.t.Helper()
	for {
		select {
		case answer := <-d.answers:
			if answer["id"] == float64(id) {
				body, _ := answer["body"].(map[string]any)
				output, _ := body["output"].(map[string]any)
				return output
			}
		case <-time.After(5 * time.Second):
			d.t.Fatal("no answer")
		}
	}
}

func (d *device) wake() hookOutput {
	d.t.Helper()
	return d.output(d.ask("BackgroundWait", nil))
}

// A phone that leaves a network gets a new link before the host notices that the
// old one is dead, so a wake that went into the old one is delivered again.
func TestWakeIntoADeadLinkIsDeliveredOnTheNextOne(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "pc")
	srv := api.New(api.Options{Version: "test", Contract: testContract, Clock: h.clk, RateLimit: 10000, RateBurst: 10000, Logger: log.New(io.Discard, "", 0), SessionOf: h.ag.SessionOf, LinkClosed: h.ag.LinkClosed})
	h.ag.Register(srv)
	srv.SetHook(h.ag.Hook)
	open := func(source string) *device {
		t.Helper()
		d := &device{t: t, answers: make(chan map[string]any, 16)}
		d.link = srv.OpenLink("device:phone", func(_ context.Context, frame any) error {
			raw, _ := json.Marshal(frame)
			var answer map[string]any
			_ = json.Unmarshal(raw, &answer)
			d.answers <- answer
			return nil
		})
		d.output(d.ask("SessionStart", map[string]any{"source": source}))
		return d
	}
	send := func(text string) string {
		t.Helper()
		return h.codex("pc", "send", map[string]any{"to": direct + ":p", "text": text}).result["messageId"].(string)
	}
	has := func(wake hookOutput, ids ...string) {
		t.Helper()
		var got []string
		all, _ := wake["messageIds"].([]any)
		for _, id := range all {
			got = append(got, id.(string))
		}
		slices.Sort(got)
		slices.Sort(ids)
		if !slices.Equal(got, ids) {
			t.Fatalf("the wake has %v, want %v", got, ids)
		}
	}

	first := open("startup")
	lost := send("lost")
	has(first.wake(), lost) // nobody reads it there

	second := open("resume")
	wake := second.wake()
	has(wake, lost)
	second.output(second.ask("WakeResult", map[string]any{"dispatch_id": wake.str("dispatchId"), "ok": true}))
	second.output(second.ask("Stop", map[string]any{"stop_hook_active": true}))

	// What was confirmed does not come again. The old links end only now: that brings nothing back and
	// does not disturb what the new one is just getting.
	third := open("resume")
	next := send("next")
	wake = third.wake()
	has(wake, next)
	first.link.Close()
	second.link.Close()
	third.output(third.ask("WakeResult", map[string]any{"dispatch_id": wake.str("dispatchId"), "ok": true}))
	third.output(third.ask("Stop", map[string]any{"stop_hook_active": true}))
	if output := third.wake(); output["wake"] != nil {
		t.Fatalf("it came again: %v", output)
	}
	third.link.Close()
}
