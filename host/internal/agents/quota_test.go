package agents

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func TestQuotaCallsOncePerAccount(t *testing.T) {
	h := start(t)
	out := func(id string, resets time.Time) {
		h.hook("antigravity", "UserPromptSubmit", id, map[string]any{"background_prompt": true})
		h.hook("antigravity", "Stop", id, map[string]any{"ended_by": "error", "quota_resets_at": resets.UTC().Format(time.RFC3339)})
	}
	resets := h.t0.Add(4 * time.Hour)
	h.hook("antigravity", "SessionStart", "one", map[string]any{"title": "Digua"})
	h.hook("antigravity", "SessionStart", "two", map[string]any{"title": "Tudou"})
	p, _ := dialPhone(t, h, "p", false)
	out("one", resets)
	h.at(5 * time.Second)
	out("two", resets.Add(time.Second))
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	h.at(21 * time.Second)
	v := p.action("claim", "busy", false)
	eq(t, len(v.Items), 1)
	contains(t, v.Call.Text, "Digua, Tudou stopped")
	contains(t, v.Call.Text, resets.Local().Format("15:04"))
	p.action("missed", "callId", v.Call.ID)
	// Woken again without quota, also after a restart of the host: no second call.
	h.at(time.Hour)
	out("one", resets)
	h.restart()
	out("two", resets)
	p, v = dialPhone(t, h, "p", false)
	h.at(2 * time.Hour)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
	eq(t, len(v.Items), 1)
	// Another account, which works again before the phone rings.
	other := h.t0.Add(6 * time.Hour)
	out("one", other)
	h.hook("antigravity", "UserPromptSubmit", "one", map[string]any{"background_prompt": true})
	h.hook("antigravity", "Stop", "one", said("Done"))
	h.at(3 * time.Hour)
	p.send("callAction", map[string]any{"action": "claim", "busy": false}, 409)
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
	for _, want := range []string{"registered for the end", "does not ring: something it started still runs", "turn " + turn + " rings",
		"turn:" + turn + ": not sent: no phone is connected", "turn " + turn + " of claude:a stopped by Stop, caused by system"} {
		contains(t, b.String(), want)
	}
	if strings.Contains(b.String(), "secret") {
		t.Fatal(b.String())
	}
}
