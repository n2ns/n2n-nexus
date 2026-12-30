package agents

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"nexus/host/internal/store"
)

func TestInProject(t *testing.T) {
	for _, c := range []struct {
		cwd, dir string
		want     bool
	}{
		{"/work/proj", "/work/proj", true},
		{"/work/proj/sub", "/work/proj", true},
		{"/work/proj/sub", "/work/proj/", true},
		{"/work/project", "/work/proj", false},
		{"/work", "/work/proj", false},
		{"/anything", "/", true},
		{`C:\work\proj\sub`, `C:\work\proj`, true},
		{`C:\work\project`, `C:\work\proj`, false},
		{`C:\work\proj`, `C:\work\proj\`, true},
	} {
		if got := inProject(c.cwd, c.dir); got != c.want {
			t.Errorf("inProject(%q, %q) = %v, want %v", c.cwd, c.dir, got, c.want)
		}
	}
}

// broadcastCopies returns, per session, the deliveries of broadcast id it holds.
func (h *harness) broadcastCopies(id string) map[string]int {
	h.t.Helper()
	rows, err := h.st.DB.Query("SELECT to_id, COUNT(*) FROM broadcast_deliveries WHERE broadcast_id = ? GROUP BY to_id", id)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]int{}
	for rows.Next() {
		var to string
		var n int
		if err := rows.Scan(&to, &n); err != nil {
			h.t.Fatal(err)
		}
		got[to] = n
	}
	return got
}

func TestBroadcastGoesToOnlineSessionsOnly(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s", map[string]any{"cwd": "/work/proj"})
	h.hook("codex", "SessionStart", "same", map[string]any{"cwd": "/work/proj/sub"})
	h.hook("claude", "SessionStart", "other", map[string]any{"cwd": "/work/other"})
	h.hook("codex", "SessionStart", "off", map[string]any{"cwd": "/work/proj"})
	h.hook("codex", "SessionEnd", "off")

	// An active meeting changes nothing for a broadcast.
	h.meeting("m1", map[string]string{"codex:s": "active", "codex:same": "active"})
	all := h.codex("s", "broadcast", map[string]any{"text": "rules changed"})
	eq(t, all.status, 200)
	id, _ := all.result["broadcastId"].(string)
	if id == "" || len(all.result["recipients"].([]any)) != 2 {
		t.Fatalf("result: %v", all.result)
	}
	// Every online session but the sender; the offline one gets nothing, not even when it comes back.
	if got := h.broadcastCopies(id); !reflect.DeepEqual(got, map[string]int{"codex:same": 1, "claude:other": 1}) {
		t.Fatal(got)
	}
	h.hook("codex", "SessionStart", "off", map[string]any{"cwd": "/work/proj"})
	if out := h.hook("codex", "UserPromptSubmit", "off"); out != nil {
		t.Fatalf("offline session got the broadcast: %v", out)
	}

	project := h.codex("s", "broadcast", map[string]any{"text": "proj only", "project": "/work/proj/"})
	eq(t, project.status, 200)
	if got := h.broadcastCopies(project.result["broadcastId"].(string)); !reflect.DeepEqual(got, map[string]int{"codex:same": 1, "codex:off": 1}) {
		t.Fatal(got)
	}

	// Nobody online in it: still sent, to nobody.
	none := h.codex("s", "broadcast", map[string]any{"text": "x", "project": "/nowhere"})
	eq(t, none.status, 200)
	eq(t, len(none.result["recipients"].([]any)), 0)
	eq(t, len(h.broadcastCopies(none.result["broadcastId"].(string))), 0)
}

func TestBroadcastNotificationAndRead(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.hook("codex", "Stop", "r", stopActive)
	// An idle recipient: by default no reply is asked, and its Stop is not held.
	sent := h.codex("s", "broadcast", map[string]any{"text": "fyi all", "project": "/work"})
	eq(t, sent.status, 200)
	id := sent.result["broadcastId"].(string)
	if out := h.hook("codex", "Stop", "r", stopInactive); out != nil {
		t.Fatalf("Stop held by a broadcast: %v", out)
	}
	ctx := h.hook("codex", "UserPromptSubmit", "r").context()
	contains(t, ctx, fmt.Sprintf(texts.BroadcastHeader, id, "codex@proj#s (box · Linux)", "codex:s", store.Local(store.ISO(h.t0)), fmt.Sprintf(texts.BroadcastToProject, "/work"))+"\nfyi all\n")
	contains(t, ctx, texts.MessageEnd[:len("--- End of message ")]+id+" ---")
	contains(t, ctx, " ---\n"+texts.NoReplyMark+"\n")
	contains(t, ctx, texts.MessageInfoNote)

	// read: a broadcast's messageId is the broadcast's id, with its kind and scope.
	second := h.codex("s", "broadcast", map[string]any{"text": "second", "expectsReply": true, "project": "/work"}).result["broadcastId"].(string)
	direct := h.send("s", "codex:r", "direct", false)
	msgs := h.codex("r", "read", nil).result["messages"].([]any)
	eq(t, len(msgs), 2)
	want := []map[string]any{
		{"messageId": second, "kind": "broadcast", "scope": "/work", "expectsReply": true, "replyTo": nil, "replyToKind": nil},
		{"messageId": direct, "kind": "direct", "scope": nil, "expectsReply": true, "replyTo": nil, "replyToKind": nil},
	}
	for i, w := range want {
		for k, v := range w {
			eq(t, msgs[i].(map[string]any)[k], v)
		}
	}
}

func TestBroadcastToEveryOnlineSessionIsNamed(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	id := h.codex("s", "broadcast", map[string]any{"text": "hello"}).result["broadcastId"].(string)
	contains(t, h.hook("codex", "UserPromptSubmit", "r").context(), fmt.Sprintf(texts.BroadcastHeader, id, "codex@proj#s (box · Linux)", "codex:s", store.Local(store.ISO(h.t0)), texts.BroadcastToAll))
}

func TestBroadcastWakesListeningSessionsOnly(t *testing.T) {
	h := start(t, listenWait(2*time.Second))
	for _, id := range []string{"s", "work", "idle", "wait"} {
		h.hook("codex", "SessionStart", id)
	}
	h.hook("codex", "UserPromptSubmit", "work")
	h.hook("codex", "Stop", "wait", stopActive)
	waiting := h.openHook("codex", texts0BackgroundWait(), "wait")
	h.untilStatus("codex:wait", "listening")
	// wake is no argument of broadcast: it is dropped.
	eq(t, h.codex("s", "broadcast", map[string]any{"text": "heads up", "wake": true}).status, 200)

	// Listening: woken at once with it.
	contains(t, h.wokenText("wait", waiting.wait(t)), "heads up")
	// Only the listening session's delivery may wake.
	eq(t, h.count("SELECT COUNT(*) FROM broadcast_deliveries WHERE wake = 1"), 1)
	eq(t, h.count("SELECT COUNT(*) FROM broadcast_deliveries WHERE wake = 1 AND to_id = 'codex:wait'"), 1)
	// Working: not interrupted; its next tool call shows it, and its Stop is not held.
	contains(t, h.hook("codex", "PostToolUse", "work").context(), "heads up")
	if out := h.hook("codex", "Stop", "work", stopInactive); out != nil {
		t.Fatalf("working session's Stop held by a broadcast: %v", out)
	}
	// Idle: not woken; its next prompt shows it.
	contains(t, h.hook("codex", "UserPromptSubmit", "idle").context(), "heads up")
}

func TestBroadcastReplyGoesToTheSender(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r1")
	h.hook("codex", "SessionStart", "r2")
	id := h.codex("s", "broadcast", map[string]any{"text": "who is free?", "expectsReply": true}).result["broadcastId"].(string)
	// The recipient answers the broadcast by its id.
	eq(t, h.codex("r1", "read", nil).result["messages"].([]any)[0].(map[string]any)["messageId"], any(id))
	// The sender cannot answer its own broadcast, nor anyone else a broadcast it did not get.
	eq(t, h.codex("s", "reply", map[string]any{"messageId": id, "text": "x"}).status, 400)
	replied := h.codex("r1", "reply", map[string]any{"messageId": id, "text": "me"})
	eq(t, replied.status, 200)
	eq(t, replied.result["to"].(map[string]any)["id"], any("codex:s"))
	// The answered delivery is read: r1's next prompt shows nothing.
	if out := h.hook("codex", "UserPromptSubmit", "r1"); out != nil {
		t.Fatalf("answered broadcast announced again: %v", out)
	}
	// The sender sees which broadcast it answers, in the notification and in read.
	contains(t, h.hook("codex", "PostToolUse", "s").context(), fmt.Sprintf(texts.MessageReplyToBroadcast, id)+"\nme\n")
	m := h.codex("s", "read", nil).result["messages"].([]any)[0].(map[string]any)
	eq(t, m["replyTo"], any(id))
	eq(t, m["replyToKind"], any("broadcast"))
	eq(t, m["kind"], any("direct"))
	// The other recipient gets nothing new.
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE to_id = 'codex:r2'"), 0)
}

func TestBroadcastExpiresWithoutTellingTheSender(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	h.codex("s", "broadcast", map[string]any{"text": "never read"})
	h.at(time.Duration(timing.MessageTtlMs+1) * time.Millisecond)
	if _, err := h.ag.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	eq(t, h.count("SELECT COUNT(*) FROM broadcast_deliveries WHERE status = 'expired'"), 1)
	eq(t, h.count("SELECT COUNT(*) FROM agent_notices WHERE session_id = 'codex:s'"), 0)
	if out := h.hook("codex", "UserPromptSubmit", "r"); out != nil {
		t.Fatalf("expired broadcast announced: %v", out)
	}
}

func TestBroadcastCleanup(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	id := h.codex("s", "broadcast", map[string]any{"text": "q", "expectsReply": true}).result["broadcastId"].(string)
	h.codex("r", "reply", map[string]any{"messageId": id, "text": "a"})
	h.codex("s", "read", nil)
	// Past the retention, the read delivery, the reply (read at the same time) and then the broadcast go.
	h.at(8 * 24 * time.Hour)
	if _, err := h.ag.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	eq(t, h.count("SELECT COUNT(*) FROM broadcast_deliveries"), 0)
	eq(t, h.count("SELECT COUNT(*) FROM broadcasts"), 0)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages"), 0) // the reply was read too
	// Sessions that only sent or got broadcasts are cleaned up once those are gone.
	h.at(16 * 24 * time.Hour)
	if _, err := h.ag.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	eq(t, h.count("SELECT COUNT(*) FROM agent_sessions"), 0)
}

// A broadcast can go before a reply to it that was read later: the reply keeps its text without the link.
func TestBroadcastGoesBeforeItsReply(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "r")
	id := h.codex("s", "broadcast", map[string]any{"text": "q", "expectsReply": true}).result["broadcastId"].(string)
	h.codex("r", "reply", map[string]any{"messageId": id, "text": "a"})
	h.at(12 * time.Hour)
	h.codex("s", "read", nil)
	h.at(7*24*time.Hour + time.Hour)
	if _, err := h.ag.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	eq(t, h.count("SELECT COUNT(*) FROM broadcasts"), 0)
	eq(t, h.count("SELECT COUNT(*) FROM agent_messages WHERE text = 'a' AND reply_to_broadcast IS NULL"), 1)
}

func TestBroadcastReceiptSkipsTasksOnly(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "s")
	h.hook("codex", "SessionStart", "ordinary")
	h.hook("codex", "SessionStart", "worker", map[string]any{"tasks_only": true})
	h.hook("codex", "UserPromptSubmit", "worker")
	peers := h.codex("s", "peers", nil)
	for _, value := range peers.result["peers"].([]any) {
		p := value.(map[string]any)
		eq(t, p["tasksOnly"] == true, p["id"] == "codex:worker")
	}
	args := map[string]any{"text": "hello", "requestId": "first"}
	sent := h.codex("s", "broadcast", args)
	eq(t, sent.status, 200)
	want := []any{map[string]any{"id": "codex:ordinary", "name": "codex@proj#nary"}}
	if !reflect.DeepEqual(sent.result["recipients"], want) {
		t.Fatalf("unexpected recipients: %v", sent.result["recipients"])
	}
	if got := h.broadcastCopies(sent.result["broadcastId"].(string)); !reflect.DeepEqual(got, map[string]int{"codex:ordinary": 1}) {
		t.Fatal(got)
	}
	eq(t, h.codex("s", "assign_task", map[string]any{"to": "codex:worker", "brief": "work"}).status, 200)
	h.hook("codex", "SessionStart", "worker")
	h.hook("codex", "SessionEnd", "ordinary")
	again := h.codex("s", "broadcast", args)
	if !reflect.DeepEqual(again.result, sent.result) {
		t.Fatal("retry changed the receipt")
	}
	next := h.codex("s", "broadcast", map[string]any{"text": "another"})
	if got := h.broadcastCopies(next.result["broadcastId"].(string)); !reflect.DeepEqual(got, map[string]int{"codex:worker": 1}) {
		t.Fatal(got)
	}
}
