package agents

import (
	"context"
	"testing"
	"time"
)

// abortedHook sends a hook event of codex:r while the coordinator is busy,
// drops its connection once the event waits for the coordinator, and lets the
// coordinator go on only after the server noticed the closed connection; it
// returns when the coordinator has answered the event.
func (h *harness) abortedHook(event string, extra ...map[string]any) {
	h.t.Helper()
	watch := &hookWatch{arrived: make(chan context.Context, 1), returned: make(chan struct{}, 1)}
	h.watch.Store(watch)
	defer h.watch.Store(nil)
	h.ag.mu.Lock() // the coordinator is busy
	held := h.openHook("codex", event, "r", extra...)
	serverSide, ok := receive(watch.arrived) // the event reached the coordinator, which is busy
	if ok {
		held.cancel()                      // client killed
		_, ok = receive(serverSide.Done()) // the server noticed the closed connection
	}
	h.ag.mu.Unlock()
	if !ok {
		h.t.Fatal("the event did not reach the coordinator, or the server did not notice its closed connection")
	}
	if _, ok := receive(watch.returned); !ok {
		h.t.Fatal("the coordinator did not answer the event")
	}
}

func receive[T any](c <-chan T) (T, bool) {
	select {
	case v := <-c:
		return v, true
	case <-time.After(10 * time.Second):
		var zero T
		return zero, false
	}
}

// A hook whose client is already gone when the coordinator gets to it ends
// without its first check: nothing is marked delivered that nobody received.
func TestAbortedBeforeFirstCheckBackground(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "Stop", "r", stopActive)
	eq(t, h.status("codex:r"), "idle")
	h.send("s", "codex:r", "pending", false)

	h.abortedHook(testContract.Hook.BackgroundWaitEvent)
	notified := h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'codex:r' AND notified_at IS NOT NULL")
	if notified != 0 || h.status("codex:r") != "idle" {
		t.Errorf("wake delivered to a gone client: notified=%d status=%s", notified, h.status("codex:r"))
	}
}

func TestDisconnectedClientExpiry(t *testing.T) {
	for _, client := range []string{"codex", "antigravity"} {
		t.Run(client, func(t *testing.T) {
			h := start(t, listenWait(time.Minute))
			id := client + ":r"
			h.hook(client, "SessionStart", "r")
			h.hook(client, "SessionStart", "other")
			wait := h.openHook(client, testContract.Hook.BackgroundWaitEvent, "r")
			h.untilStatus(id, "listening")
			wait.cancel()
			h.untilStatus(id, "idle")
			h.at(59 * time.Second)
			h.hook(client, "SessionStart", "other")
			eq(t, h.status(id), "idle")
			h.at(time.Minute)
			n, err := h.ag.OnlineSessions()
			if err != nil {
				t.Fatal(err)
			}
			eq(t, n, 1)
			h.hook(client, "SessionStart", "other")
			eq(t, h.status(id), "offline")
			eq(t, h.session(id).StaleFrom, "idle")
			wait = h.openHook(client, testContract.Hook.BackgroundWaitEvent, "r")
			h.untilStatus(id, "listening")
			wait.cancel()
			h.untilStatus(id, "idle")
			h.hook(client, "SessionStart", "r")
			h.at(3 * time.Minute)
			h.hook(client, "SessionStart", "other")
			eq(t, h.status(id), "idle")
		})
	}
}

func TestDisconnectDoesNotExpireResumedAntigravity(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	h.hook("antigravity", "SessionStart", "r")
	wait := h.openHook("antigravity", testContract.Hook.BackgroundWaitEvent, "r")
	h.untilStatus("antigravity:r", "listening")
	h.hook("antigravity", "SessionStart", "r")
	wait.cancel()
	h.untilStatus("antigravity:r", "idle")
	h.at(2 * time.Minute)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("antigravity:r"), "idle")
}

func TestBackgroundTimeoutKeepsIdleSession(t *testing.T) {
	h := start(t, listenWait(20*time.Millisecond))
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", testContract.Hook.BackgroundWaitEvent, "r")
	h.at(2 * time.Minute)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("codex:r"), "idle")
}

func TestDisconnectFollowedByActivityKeepsClient(t *testing.T) {
	h := start(t, listenWait(time.Minute))
	for _, id := range []string{"prompt", "tool", "reconnect"} {
		h.hook("codex", "SessionStart", id)
		wait := h.openHook("codex", testContract.Hook.BackgroundWaitEvent, id)
		h.untilStatus("codex:"+id, "listening")
		wait.cancel()
		h.untilStatus("codex:"+id, "idle")
	}
	h.at(30 * time.Second)
	h.hook("codex", "UserPromptSubmit", "prompt")
	h.hook("codex", "Stop", "prompt")
	h.codex("tool", "peers", nil)
	wait := h.openHook("codex", testContract.Hook.BackgroundWaitEvent, "reconnect")
	h.untilStatus("codex:reconnect", "listening")
	h.at(2 * time.Minute)
	h.hook("codex", "SessionStart", "other")
	eq(t, h.status("codex:prompt"), "idle")
	eq(t, h.status("codex:tool"), "idle")
	eq(t, h.status("codex:reconnect"), "listening")
	wait.cancel()
	h.untilStatus("codex:reconnect", "idle")
}

// A Stop hook can finish in transit after its own session has already exited.
func TestLateStopAfterExit(t *testing.T) {
	for _, client := range []string{"codex", "claude", "pi", "antigravity"} {
		t.Run(client, func(t *testing.T) {
			h := start(t)
			h.hook(client, "SessionStart", "r", map[string]any{"monitor_id": "r"})
			h.hook(client, "UserPromptSubmit", "r")
			if client == "antigravity" {
				h.hook(client, "SessionPulse", "r", map[string]any{"monitor_id": "r", "exited": true})
			} else {
				h.hook(client, "SessionEnd", "r", map[string]any{"reason": "exit"})
			}
			eq(t, h.status(client+":r"), "offline")
			h.hook(client, "Stop", "r")
			eq(t, h.status(client+":r"), "offline")
			h.hook(client, "SessionStart", "r")
			eq(t, h.status(client+":r"), "idle")
		})
	}
}
