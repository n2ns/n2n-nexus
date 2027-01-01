package agents

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nexus/host/internal/api"
)

func TestOpenRecentProject(t *testing.T) {
	h := start(t)
	h.hook("codex", "SessionStart", "old", map[string]any{"project": "proj"})
	h.hook("codex", "SessionEnd", "old")
	h.at(time.Minute)
	h.hook("claude", "SessionStart", "newer", map[string]any{"project": "proj", "cwd": "/work/proj/sub"})
	h.hook("claude", "SessionEnd", "newer")
	h.hook(direct, "SessionStart", "phone")
	list, err := h.ag.RecentProjects()
	if err != nil {
		t.Fatal(err)
	}
	rows := list["projects"].([]recentProject)
	b, _ := json.Marshal(rows)
	if len(rows) != 1 || strings.Contains(string(b), "/work") || rows[0].Client != "claude" || rows[0].Reason != "launcher_offline" {
		t.Fatal(string(b))
	}
	r := api.ProjectRequest{Caller: api.Caller{Client: direct, SessionID: "phone"}, ProjectID: rows[0].ProjectID, ComputerID: rows[0].ComputerID, Client: "claude", Brief: "Count the plums", RequestID: "try1"}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	check := func(reason string) {
		t.Helper()
		got, err := h.ag.OpenProject(ctx, r)
		if err != nil || got["reason"] != reason {
			t.Fatal(got, err)
		}
	}
	check("launcher_offline")
	r.ProjectID = "/work/not-listed"
	check("unknown_project")
	r.ProjectID = rows[0].ProjectID
	launches := make(chan map[string]any, 2)
	w := &api.Watch{Snapshot: func(any) {}, Delta: func(d any) { launches <- d.(map[string]any) }}
	conn := h.ag.ConnectLauncher(api.LauncherMachine{Hostname: "box", Platform: "linux"}, w)
	reply := make(chan map[string]any, 2)
	for range 2 {
		go func(req api.ProjectRequest) {
			got, err := h.ag.OpenProject(ctx, req)
			if err != nil {
				t.Error(err)
			}
			reply <- got
		}(r)
	}
	var job map[string]any
	select {
	case job = <-launches:
	case <-ctx.Done():
		t.Fatal("no launch")
	}
	if job["project"] != "proj" || job["directories"].([]string)[0] != "/work/proj/sub" {
		t.Fatal(job)
	}
	h.hook("claude", "SessionStart", "worker", map[string]any{"project": "proj"})
	out := h.hook("claude", "UserPromptSubmit", "worker", map[string]any{"user_prompt": job["prompt"]})
	a, both := <-reply, <-reply
	if a["ok"] != true || a["sessionId"] != "claude:worker" || a["name"] == "" || a["taskId"] == nil || a["taskId"] != both["taskId"] || len(launches) > 0 || !strings.Contains(out.context(), r.Brief) {
		t.Fatalf("launch: %v %v; context: %.360s", a, both, out.context())
	}
	conn.Close()
	h.restart()
	again, err := h.ag.OpenProject(ctx, r)
	if err != nil || again["taskId"] != a["taskId"] {
		t.Fatal(again, err)
	}
	r.Brief = "Different task"
	check("request_conflict")
}

func TestWindowsProjectUnavailable(t *testing.T) {
	h := start(t)
	h.hook("claude", "SessionStart", "prev", map[string]any{"project": "proj", "machine": map[string]any{"hostname": "pc", "platform": "win32", "environment": "", "utcOffset": 0}})
	list, err := h.ag.RecentProjects()
	if err != nil {
		t.Fatal(err)
	}
	rows := list["projects"].([]recentProject)
	if len(rows) != 1 || rows[0].Available || rows[0].Reason != "windows_unsupported" {
		t.Fatal(rows)
	}
}
