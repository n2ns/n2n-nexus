// Package core implements the project, document, meeting, chat, event and
// task tools and their tables (store/migrations/0001_core.sql).
package core

import (
	"database/sql"
	"encoding/json"
	"log"

	"nexus/host/internal/api"
	"nexus/host/internal/attachments"
	"nexus/host/internal/clock"
	"nexus/host/internal/protocol"
	"nexus/host/internal/store"
)

// Deps are what the core tools need; every field is required.
type Deps struct {
	Store       *store.Store
	Attachments *attachments.Store
	Clock       clock.Clock
	Contract    *protocol.Contract
	Logger      *log.Logger
	// Identities resolves who a chat or meeting call acts as.
	Identities api.IdentityResolver
	// Confirms keeps what a program has not confirmed.
	Confirms api.Confirmer
	// Meetings is told about meeting changes after they are committed.
	Meetings api.MeetingNotifier
	// Sessions gives a conversation a notice, such as that its task was cancelled.
	Sessions api.SessionNotifier
	// SessionExpiry snapshots live monitors and disconnected sessions before a meeting read.
	SessionExpiry func() store.SessionExpiry
	// Cleaner cleans up the conversations' rows with the core's.
	Cleaner api.Cleaner
	// MeetingRetentionDays and RetentionDays are the settings of the same names.
	MeetingRetentionDays, RetentionDays int
}

// Core holds the core tools.
type Core struct {
	d        Deps
	tasks    taskWatches
	meetings meetingWatches
}

// New returns the core tools.
func New(d Deps) *Core { return &Core{d: d} }

// Register adds every core tool to srv.
func (c *Core) Register(srv *api.Server) {
	// Projects
	srv.Register("sync_project_assets", api.Tool(syncArgs{}, c.syncProjectAssets))
	srv.Register("update_project", api.Tool(updateProjectArgs{}, c.updateProject))
	srv.Register("rename_project", api.Tool(renameArgs{}, c.renameProject))
	srv.Register("search_projects", api.Tool(searchArgs{Limit: 10}, c.searchProjects))
	srv.Register("get_global_topology", api.Tool(topologyArgs{}, c.getGlobalTopology))
	srv.Register("get_project", api.Tool(getProjectArgs{IncludeDocs: true}, c.getProject))
	srv.Register("host_delete_project", api.Tool(projectIDArgs{}, c.deleteProject))
	// Chat and events
	srv.Register("send_message", api.Tool(sendMessageArgs{}, c.sendMessage))
	srv.Register("send_file", api.Tool(attachmentArgs{}, c.sendFile))
	srv.Register("read_messages", api.Tool(readMessagesArgs{Count: 10}, c.readMessages))
	srv.Register("list_events", api.Tool(listEventsArgs{Limit: 20}, c.listEvents))
	srv.Register("host_maintenance", api.Tool(maintenanceArgs{}, c.hostMaintenance))
	// Strategy and shared documents
	srv.Register("get_global_strategy", api.Tool(struct{}{}, c.getGlobalStrategy))
	srv.Register("update_global_strategy", api.Tool(strategyArgs{}, c.updateGlobalStrategy))
	srv.Register("list_global_docs", api.Tool(struct{}{}, c.listGlobalDocs))
	srv.Register("get_global_doc", api.Tool(docIDArgs{}, c.getGlobalDoc))
	srv.Register("sync_global_doc", api.Tool(syncDocArgs{}, c.syncGlobalDoc))
	// Meetings
	srv.Register("list_meetings", api.Tool(listMeetingsArgs{Limit: 20}, c.listMeetings))
	srv.Register("start_meeting", api.Tool(startMeetingArgs{}, c.startMeeting))
	srv.Register("end_meeting", api.Tool(endMeetingArgs{}, c.endMeeting))
	srv.Register("archive_meeting", api.Tool(meetingIDArgs{}, c.archiveMeeting))
	srv.Register("reopen_meeting", api.Tool(meetingIDArgs{}, c.reopenMeeting))
	srv.Register("join_meeting", api.Tool(joinMeetingArgs{Mode: "active"}, c.joinMeeting))
	srv.Register("leave_meeting", api.Tool(meetingIDArgs{}, c.leaveMeeting))
	srv.Register("decide_draft", api.Tool(decisionArgs{}, c.decideDraft))
	srv.Register("stance", api.Tool(stanceArgs{}, c.stance))
	// Tasks
	srv.Register("create_task", api.Tool(createTaskArgs{}, c.createTask))
	srv.Register("get_task", api.Tool(taskIDArgs{}, c.getTask))
	srv.Register("list_tasks", api.Tool(listTasksArgs{Limit: defaultTaskLimit}, c.listTasks))
	srv.Register("update_task", api.Tool(updateTaskArgs{}, c.updateTask))
	srv.Register("cancel_task", api.Tool(taskIDArgs{}, c.cancelTask))
	c.d.Store.OnTaskChange(c.tasksChanged)
	srv.SetTaskWatch(c.watchTasks)
	c.d.Store.OnMeetingChange(c.meetingsChanged)
	srv.SetMeetingWatch(c.watchMeetings)
}

// tx runs fn in one transaction of the call.
func (c *Core) tx(call api.Call, fn func(tx *sql.Tx) error) error {
	return c.d.Store.Tx(call.Ctx, fn)
}

func (c *Core) now() string { return store.ISO(c.d.Clock.Now()) }

func exec(tx *sql.Tx, query string, args ...any) (int64, error) {
	return store.Affected(tx.Exec(query, args...))
}

// recordEvent appends to the activity log; target "" and detail nil are stored as NULL.
func (c *Core) recordEvent(tx *sql.Tx, actor, action, target string, detail any) error {
	var t, d any
	if target != "" {
		t = target
	}
	if detail != nil {
		raw, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		d = string(raw)
	}
	_, err := tx.Exec(`INSERT INTO events (timestamp, actor, action, target, detail) VALUES (?, ?, ?, ?, ?)`,
		c.now(), actor, action, t, d)
	return err
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullable(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

func toNull(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}
