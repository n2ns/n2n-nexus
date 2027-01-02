package agents

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

const launchPrompt = "Receive the Nexus task assigned to this session. Launch ID: "

type recentProject struct {
	ProjectID  string `json:"projectId"`
	ComputerID string `json:"computerId"`
	Name       string `json:"name"`
	Computer   string `json:"computer"`
	Client     string `json:"client"`
	LastUsed   string `json:"lastUsed"`
	Available  bool   `json:"available"`
	Reason     string `json:"reason,omitempty"`
	dirs       []string
}

func projectKey(parts ...string) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func computerKey(host, platform, environment string) string {
	return projectKey(host, platform, environment)
}

// Only the actual project history from the hook clients supplies directories.
// Several working directories can refer to the same checkout.
func (a *Agents) projects() ([]recentProject, error) {
	rows, err := a.storage.db().Query(`SELECT project,hostname,platform,environment,label,client,last_active_at,cwd
 FROM session_states WHERE project!='' AND hostname!='' AND cwd!='' ORDER BY last_active_at DESC,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []recentProject{}
	positions := map[string]int{}
	for rows.Next() {
		var s session
		var project string
		if err := rows.Scan(&project, &s.Hostname, &s.Platform, &s.Environment, &s.Label, &s.Client, &s.LastActiveAt, &s.Cwd); err != nil {
			return nil, err
		}
		if !slices.Contains(a.o.Contract.Hook.Clients, s.Client) || strings.ContainsAny(project, "/\\") || project == "." || project == ".." {
			continue
		}
		computer := computerKey(s.Hostname, s.Platform, s.Environment)
		key := projectKey(computer, project)
		if index, ok := positions[key]; ok {
			if !slices.Contains(list[index].dirs, s.Cwd) {
				list[index].dirs = append(list[index].dirs, s.Cwd)
			}
			continue
		}
		reason := ""
		if s.Platform == "win32" {
			reason = "windows_unsupported"
		} else if a.launchers[computer] == nil {
			reason = "launcher_offline"
		}
		positions[key] = len(list)
		list = append(list, recentProject{
			ProjectID: key, ComputerID: computer, Name: project, Computer: s.machineName(),
			Client: s.Client, LastUsed: store.Local(s.LastActiveAt), Available: reason == "", Reason: reason, dirs: []string{s.Cwd},
		})
	}
	return list, rows.Err()
}

func (a *Agents) RecentProjects() (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	list, err := a.projects()
	return map[string]any{"projects": list}, err
}

type projectLaunch struct {
	id       string
	request  api.ProjectRequest
	project  recentProject
	launcher *api.Watch
	done     chan struct{}
	result   map[string]any
	timer    *time.Timer
}

func launchError(code string) map[string]any { return map[string]any{"ok": false, "reason": code} }

func (a *Agents) ConnectLauncher(m api.LauncherMachine, w *api.Watch) *api.LauncherConnection {
	key := computerKey(m.Hostname, m.Platform, m.Environment)
	a.mu.Lock()
	if a.launchers == nil {
		a.launchers = make(map[string]*api.Watch)
	}
	if a.launchers[key] != nil {
		a.mu.Unlock()
		w.Snapshot(launchError("launcher_running"))
		return &api.LauncherConnection{Close: func() {}, Failed: func(string, string) {}}
	}
	a.launchers[key] = w
	w.Snapshot(map[string]any{"computerId": key})
	a.mu.Unlock()
	return &api.LauncherConnection{
		Close: func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.launchers[key] == w {
				delete(a.launchers, key)
			}
		},
		Failed: func(id, reason string) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if p := a.launches[id]; p != nil && p.launcher == w {
				switch reason {
				case "project_missing", "client_missing", "tmux_missing", "windows_unsupported", "start_failed":
				default:
					reason = "start_failed"
				}
				a.finishLaunch(p, launchError(reason))
			}
		},
	}
}

func (a *Agents) finishLaunch(p *projectLaunch, result map[string]any) {
	p.timer.Stop()
	b, _ := json.Marshal(result)
	if _, err := a.storage.db().Exec("UPDATE project_launches SET result=? WHERE launch_id=?", string(b), p.id); err != nil {
		a.logErr("save project launch", err)
	}
	p.result = result
	delete(a.launches, p.id)
	close(p.done)
}

func launched(r assignmentReceipt) map[string]any {
	return map[string]any{"ok": true, "sessionId": r.To.ID, "name": r.To.Name, "taskId": r.TaskID, "dispatchId": r.DispatchID}
}

func (a *Agents) OpenProject(ctx context.Context, r api.ProjectRequest) (map[string]any, error) {
	a.mu.Lock()
	a.learnPhone(sessionKey(r.Caller.Client, r.Caller.SessionID), r.Caller.Client, api.FrameOf(ctx))
	p, result, err := a.startProject(r)
	a.mu.Unlock()
	if p == nil {
		return result, err
	}
	select {
	case <-p.done:
		return p.result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.closing:
		return nil, context.Canceled
	}
}

// Keep the reservation after a lost connection. A retry waits for the same
// registration or returns its receipt, never another instruction to spawn.
func (a *Agents) startProject(r api.ProjectRequest) (*projectLaunch, map[string]any, error) {
	if a.closed {
		return nil, nil, context.Canceled
	}
	if !a.isDirect(r.Caller.Client) || !slices.Contains(a.o.Contract.Hook.Clients, r.Client) {
		return nil, launchError("invalid_client"), nil
	}
	owner := sessionKey(r.Caller.Client, r.Caller.SessionID)
	s, err := getSession(a.storage.db(), owner)
	if err != nil {
		return nil, nil, err
	}
	if s == nil || s.TasksOnly || s.Client == web {
		return nil, launchError("unknown_caller"), nil
	}
	fingerprint := projectKey(r.ComputerID, r.ProjectID, r.Client, r.Brief)
	var id, previous, saved string
	err = a.storage.db().QueryRow("SELECT launch_id,fingerprint,result FROM project_launches WHERE owner=? AND request_id=?", owner, r.RequestID).Scan(&id, &previous, &saved)
	if err == nil {
		if previous != fingerprint {
			return nil, launchError("request_conflict"), nil
		}
		if p := a.launches[id]; p != nil {
			return p, nil, nil
		}
		if saved != "" {
			var v map[string]any
			err = json.Unmarshal([]byte(saved), &v)
			return nil, v, err
		}
		receipt, err := a.storage.requestedTask(owner, id, a.o.Clock.Now())
		if err != nil {
			return nil, nil, err
		}
		if receipt != nil {
			return nil, launched(*receipt), nil
		}
		return nil, launchError("launch_interrupted"), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	projects, err := a.projects()
	if err != nil {
		return nil, nil, err
	}
	for _, project := range projects {
		if project.ComputerID != r.ComputerID || project.ProjectID != r.ProjectID {
			continue
		}
		if !project.Available {
			return nil, launchError(project.Reason), nil
		}
		id = uuid.NewString()
		if _, err := a.storage.db().Exec("INSERT INTO project_launches(owner,request_id,launch_id,fingerprint) VALUES(?,?,?,?)", owner, r.RequestID, id, fingerprint); err != nil {
			return nil, nil, err
		}
		p := &projectLaunch{id: id, project: project, request: r, launcher: a.launchers[r.ComputerID], done: make(chan struct{})}
		if a.launches == nil {
			a.launches = make(map[string]*projectLaunch)
		}
		a.launches[id] = p
		p.timer = time.AfterFunc(time.Minute, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.launches[id] == p && !a.closed {
				a.finishLaunch(p, launchError("session_timeout"))
			}
		})
		p.launcher.Delta(map[string]any{"id": id, "client": r.Client, "project": project.Name, "directories": project.dirs, "prompt": launchPrompt + id})
		return p, nil, nil
	}
	return nil, launchError("unknown_project"), nil
}

func (a *Agents) receiveLaunch(id, worker, client string, m *machine) bool {
	p := a.launches[id]
	if p == nil || client != p.request.Client || m == nil || computerKey(m.Hostname, m.Platform, m.Environment) != p.project.ComputerID {
		return false
	}
	project, err := a.storage.projectOf(worker)
	if err != nil || project != p.project.Name {
		a.finishLaunch(p, launchError("project_mismatch"))
		return true
	}
	r, err := a.toolAssignTask(api.Call{Ctx: bg, Caller: &p.request.Caller}, assignTaskArgs{To: worker, Brief: p.request.Brief, Project: project, RequestID: id})
	if err != nil {
		a.logErr("assign launched task", err)
		a.finishLaunch(p, launchError("assignment_failed"))
		return true
	}
	switch receipt := r.(type) {
	case assignmentReceipt:
		a.finishLaunch(p, launched(receipt))
	case *assignmentReceipt:
		a.finishLaunch(p, launched(*receipt))
	default:
		a.finishLaunch(p, launchError("assignment_failed"))
	}
	return true
}
