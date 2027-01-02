package agents

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func TestQuotaIsOneEventPerAccount(t *testing.T) {
	h := start(t)
	out := func(id string, resets time.Time) {
		h.hook("antigravity", "UserPromptSubmit", id, map[string]any{"background_prompt": true})
		h.hook("antigravity", "Stop", id, map[string]any{"ended_by": "error", "quota_resets_at": resets.UTC().Format(time.RFC3339)})
	}
	resets := h.t0.Add(4 * time.Hour)
	h.hook("antigravity", "SessionStart", "one", map[string]any{"title": "Digua"})
	h.hook("antigravity", "SessionStart", "two", map[string]any{"title": "Tudou"})
	p := dialPhone(t, h, "p", nil)
	out("one", resets)
	first := p.only()
	eq(t, first.Type, quotaEvent)
	eq(t, len(first.Sessions), 1)
	h.at(5 * time.Second)
	out("two", resets.Add(time.Second))
	e := p.only()
	eq(t, e.ID+e.At, first.ID+first.At)
	eq(t, len(e.Sessions), 2)
	contains(t, e.Text, "Digua, Tudou stopped")
	contains(t, e.Text, resets.Local().Format("15:04"))
	p.state(e.ID, "seen")
	// Woken again without quota, also after a restart of the host: no second event.
	h.at(time.Hour)
	out("one", resets)
	h.restart()
	out("two", resets)
	p = dialPhone(t, h, "p", nil)
	eq(t, p.texts(), "")
	// Another account, which works again.
	out("one", h.t0.Add(6*time.Hour))
	id := p.only().ID
	h.hook("antigravity", "UserPromptSubmit", "one", map[string]any{"background_prompt": true})
	h.hook("antigravity", "Stop", "one", said("Done"))
	eq(t, p.texts(), "")
	eq(t, p.removed[id], goneBack)
	// Or whose time has come.
	out("two", h.t0.Add(5*time.Hour))
	p.act(200, "ringing", "callId", p.claim(200).ID)
	h.at(5 * time.Hour)
	eq(t, p.texts(), "")
	eq(t, p.call == nil, true)
}

// The log has IDs and reasons, never a text.
func TestCallLog(t *testing.T) {
	h := start(t)
	var b bytes.Buffer
	h.ag.o.Logger = log.New(&b, "", 0)
	h.ag.storage.logger = h.ag.o.Logger
	prompt(h, "claude", "a", "secret words")
	callUser(t, h, "claude", "a", whenDone, "registered")
	h.hook("claude", "Stop", "a", finished("secret answer", "secret command"))
	woken(h, "a")
	h.hook("claude", "Stop", "a", finished("secret answer"))
	turn := lastCallTurn(t, h, "claude:a")
	for _, want := range []string{"registered for the end", "is not the end of the work: something it started still runs", "turn " + turn + ": the work the user wants a call for has completed",
		"turn " + turn + " of claude:a stopped by Stop, caused by system"} {
		contains(t, b.String(), want)
	}
	if strings.Contains(b.String(), "secret") {
		t.Fatal(b.String())
	}
}
