package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"
)

type ProjectRequest struct {
	Caller     Caller `json:"caller"`
	ComputerID string `json:"computerId"`
	ProjectID  string `json:"projectId"`
	Client     string `json:"client"`
	RequestID  string `json:"requestId"`
	Brief      string `json:"brief"`
}

type LauncherMachine struct {
	Hostname    string `json:"hostname"`
	Platform    string `json:"platform"`
	Environment string `json:"environment"`
}

type LauncherConnection struct {
	Close  func()
	Failed func(id, reason string)
}

type ProjectService interface {
	RecentProjects() (map[string]any, error)
	OpenProject(context.Context, ProjectRequest) (map[string]any, error)
	ConnectLauncher(LauncherMachine, *Watch) *LauncherConnection
}

func (s *Server) SetProjects(service ProjectService) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects = service
}

func (l *Link) projectRequest(ctx context.Context, r linkRequest) {
	l.s.mu.RLock()
	service := l.s.projects
	l.s.mu.RUnlock()
	if service == nil {
		l.push(linkAnswer{r.ID, 501, errorBody("Project launch unavailable")})
		return
	}
	decode := func(raw json.RawMessage, p any) bool {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		return bytes.HasPrefix(raw, []byte("{")) && d.Decode(p) == nil
	}
	run := func(f func() (map[string]any, error)) {
		l.run(r.ID, func() (map[string]any, *httpError) {
			if wait := l.s.addresses.Take(l.address); wait > 0 {
				return nil, rateLimited(wait, "this client address")
			}
			body, err := f()
			if err != nil {
				return nil, &httpError{status: http.StatusInternalServerError, message: "Project launch failed"}
			}
			return body, nil
		})
	}
	switch {
	case r.RecentProjects != nil:
		if decode(r.RecentProjects, &struct{}{}) {
			run(service.RecentProjects)
			return
		}
	case r.OpenProject != nil:
		var p ProjectRequest
		if decode(r.OpenProject, &p) && p.Caller.SessionID != "" && p.Caller.Client != "" && p.ComputerID != "" && p.ProjectID != "" && p.Client != "" &&
			strings.TrimSpace(p.Brief) != "" && utf8.RuneCountInString(p.Brief) <= 32000 && strings.TrimSpace(p.RequestID) != "" && utf8.RuneCountInString(p.RequestID) <= 128 {
			if !l.refuse(r.ID, p.Caller.Client) {
				run(func() (map[string]any, error) { return service.OpenProject(ctx, p) })
			}
			return
		}
	case r.Launcher != nil:
		var m LauncherMachine
		if l.launcher == nil && decode(r.Launcher, &m) && m.Hostname != "" && Platforms[m.Platform] != "" {
			w := l.watch(r.ID, "launch")
			l.launcher = service.ConnectLauncher(m, &w)
			return
		}
	case r.LaunchFailed != nil:
		var p struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		}
		if l.launcher != nil && decode(r.LaunchFailed, &p) && p.ID != "" && p.Reason != "" {
			l.launcher.Failed(p.ID, p.Reason)
			l.push(linkAnswer{r.ID, 200, map[string]any{"ok": true}})
			return
		}
	}
	l.push(linkAnswer{r.ID, 400, errorBody("Invalid project request")})
}
