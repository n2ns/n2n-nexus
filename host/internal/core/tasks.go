package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

func notFoundTask(id string) error { return api.Errorf("Task '%s' not found.", id) }

// task is a task as get_task returns it.
type task struct {
	ID              string            `json:"id"`
	Status          string            `json:"status"`
	Progress        float64           `json:"progress"`
	SourceMeetingID *string           `json:"source_meeting_id"`
	Metadata        json.RawMessage   `json:"metadata"`
	ResultURI       *string           `json:"result_uri"`
	ErrorMessage    *string           `json:"error_message"`
	CreatedAt       string            `json:"created_at"`
	UpdatedAt       string            `json:"updated_at"`
	TTL             *int64            `json:"ttl"`
	Project         string            `json:"project,omitempty"`
	Dispatch        json.RawMessage   `json:"dispatch,omitempty"`
	Dispatches      []json.RawMessage `json:"dispatches,omitempty"`
}

const dispatchJSON = `json_object('id', d.id, 'ownerId', d.owner_id,
	'ownerName', COALESCE((SELECT NULLIF(title, '') FROM agent_sessions WHERE id = d.owner_id), d.owner_name),
	'assigneeId', d.assignee_id,
	'assigneeName', d.assignee_name, 'brief', d.brief, 'messageId', d.message_id, 'status', d.status,
	'revision', d.revision, 'report', d.report, 'result_uri', d.result_uri, 'updated_at', d.updated_at)`

// Preserve all dispatch fields and localize only the timestamp.
func localDispatch(data []byte) (json.RawMessage, error) {
	var d map[string]json.RawMessage
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	var updated string
	if err := json.Unmarshal(d["updated_at"], &updated); err != nil {
		return nil, err
	}
	local, err := json.Marshal(store.Local(updated))
	if err != nil {
		return nil, err
	}
	d["updated_at"] = local
	return json.Marshal(d)
}

const dispatchExpired = `d.id IS NOT NULL AND t.status IN ('pending', 'running')
	AND ` + taskdispatch.Deadline + ` <= :now`
const taskStatus = `CASE WHEN ` + dispatchExpired + ` THEN 'failed' ELSE t.status END`
const taskSelect = `SELECT t.id, ` + taskStatus + `, t.progress, t.source_meeting_id, t.metadata, t.result_uri,
	CASE WHEN ` + dispatchExpired + ` THEN 'TTL expired' ELSE t.error_message END,
	t.created_at, t.updated_at, t.ttl, t.project, CASE WHEN d.id IS NOT NULL THEN ` + dispatchJSON + ` END
	FROM tasks t LEFT JOIN task_dispatches d ON ` + taskdispatch.Current

type scanner interface{ Scan(dest ...any) error }

func scanTask(s scanner) (task, error) {
	var t task
	var meeting, metadata, uri, message sql.NullString
	var ttl sql.NullInt64
	var dispatch []byte
	if err := s.Scan(&t.ID, &t.Status, &t.Progress, &meeting, &metadata, &uri, &message, &t.CreatedAt, &t.UpdatedAt, &ttl,
		&t.Project, &dispatch); err != nil {
		return t, err
	}
	t.CreatedAt, t.UpdatedAt = store.Local(t.CreatedAt), store.Local(t.UpdatedAt)
	if dispatch != nil {
		var err error
		if t.Dispatch, err = localDispatch(dispatch); err != nil {
			return t, err
		}
	}
	// Empty strings read as null, as they always have.
	str := func(v sql.NullString) *string {
		if !v.Valid || v.String == "" {
			return nil
		}
		return &v.String
	}
	t.SourceMeetingID, t.ResultURI, t.ErrorMessage = str(meeting), str(uri), str(message)
	t.Metadata = json.RawMessage("{}")
	if metadata.Valid && metadata.String != "" {
		t.Metadata = json.RawMessage(metadata.String)
	}
	if ttl.Valid && ttl.Int64 != 0 {
		t.TTL = &ttl.Int64
	}
	return t, nil
}

func loadTask(tx *sql.Tx, id string, now time.Time) (task, error) {
	t, err := scanTask(tx.QueryRow(taskSelect+` WHERE t.id = :taskId`,
		sql.Named("now", now.UnixMilli()), sql.Named("taskId", id)))
	if err == sql.ErrNoRows {
		return t, notFoundTask(id)
	}
	return t, err
}

// expiredDispatch is the current dispatch of a task that expired, whose assignee knows of it.
type expiredDispatch struct {
	task, id, owner, ownerName, assignee string
	ownerOffline                         bool
}

// expireTasks marks pending / running tasks whose TTL has passed as failed. The
// caller tells the assignees with tellExpired after the commit.
func expireTasks(tx *sql.Tx, now time.Time) (int64, []expiredDispatch, error) {
	const due = `t.status IN ('pending', 'running') AND ` + taskdispatch.Deadline + ` <= :now`
	rows, err := tx.Query(`SELECT t.id, d.id, d.owner_id, COALESCE(s.name, d.owner_name), d.assignee_id,
			COALESCE(s.status, 'offline') = 'offline'
		FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+` LEFT JOIN session_states s ON s.id = d.owner_id
		WHERE `+due+` AND `+taskdispatch.Known+` ORDER BY d.seq`, sql.Named("now", now.UnixMilli()))
	known, err := store.Append(nil, rows, err, func(rows *sql.Rows) (expiredDispatch, error) {
		var d expiredDispatch
		return d, rows.Scan(&d.task, &d.id, &d.owner, &d.ownerName, &d.assignee, &d.ownerOffline)
	})
	if err != nil {
		return 0, nil, err
	}
	n, err := exec(tx, `UPDATE tasks AS t SET status = 'failed', error_message = 'TTL expired', updated_at = :at
		WHERE `+due, sql.Named("at", store.ISO(now)), sql.Named("now", now.UnixMilli()))
	return n, known, err
}

func (c *Core) tellExpired(list []expiredDispatch) {
	for _, d := range list {
		c.d.Sessions.SessionNotice(d.assignee, fmt.Sprintf(c.d.Contract.Hook.Texts.TaskExpired, d.task, d.id, d.ownerName),
			api.NoticeData{Type: api.NoticeTaskExpired, TaskID: d.task, DispatchID: d.id, Session: d.owner, Name: d.ownerName, Offline: d.ownerOffline})
	}
}

// ExpireTasks is the host's periodic check for tasks whose TTL has passed; an
// assignee that works on one is told, so it does not work on until the cleanup.
func (c *Core) ExpireTasks(ctx context.Context) (string, error) {
	var known []expiredDispatch
	err := c.d.Store.Tx(ctx, func(tx *sql.Tx) (err error) {
		_, known, err = expireTasks(tx, c.d.Clock.Now())
		return err
	})
	if err == nil {
		c.tellExpired(known)
	}
	return "", err
}

// ---------------------------------------------------------------------------
// create_task

type createTaskArgs struct {
	SourceMeetingID string          `json:"source_meeting_id"`
	Metadata        json.RawMessage `json:"metadata"`
	TTL             int64           `json:"ttl"`
	Project         string          `json:"project"`
	RequestID       string          `json:"requestId"`
}

func (c *Core) createTask(call api.Call, a createTaskArgs) (any, error) {
	project := strings.TrimSpace(a.Project)
	if a.Project != "" && project == "" {
		return nil, api.Errorf("Enter a project key or omit project.")
	}
	now := c.d.Clock.Now()
	id := taskdispatch.NewTaskID(now)
	var t task
	err := c.tx(call, func(tx *sql.Tx) error {
		if a.RequestID != "" {
			if call.Session == "" {
				return api.Errorf("requestId needs a conversation that is registered with the host: omit it.")
			}
			// Transactions run one after the other, so of two calls that arrive together the second finds the task.
			err := tx.QueryRow("SELECT id FROM tasks WHERE creator_id = ? AND request_id = ?", call.Session, a.RequestID).Scan(&id)
			if err == nil {
				t, err = loadTask(tx, id, now)
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		if a.SourceMeetingID != "" {
			if ok, err := meetingExists(tx, a.SourceMeetingID); err != nil {
				return err
			} else if !ok {
				return notFoundMeeting(a.SourceMeetingID)
			}
		}
		var metadata, ttl any
		if len(a.Metadata) > 0 {
			metadata = string(a.Metadata)
		}
		if a.TTL > 0 {
			ttl = a.TTL
		}
		if _, err := tx.Exec(`
			INSERT INTO tasks (id, status, progress, source_meeting_id, metadata, created_at, updated_at, ttl, project, creator_id, request_id)
			VALUES (?, 'pending', 0.0, ?, ?, ?, ?, ?, ?, COALESCE((SELECT id FROM agent_sessions WHERE id = ?), ''), ?)`,
			id, nullString(a.SourceMeetingID), metadata, store.ISO(now), store.ISO(now), ttl, project, call.Session, a.RequestID); err != nil {
			return err
		}
		var err error
		t, err = loadTask(tx, id, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"task_id": t.ID, "status": t.Status, "message": "Task created.", "task": t}, nil
}

// ---------------------------------------------------------------------------
// get_task, list_tasks

type taskIDArgs struct {
	TaskID string `json:"taskId"`
}

func (c *Core) getTask(call api.Call, a taskIDArgs) (any, error) {
	var t task
	err := c.tx(call, func(tx *sql.Tx) error {
		var err error
		t, err = loadTask(tx, a.TaskID, c.d.Clock.Now())
		if err != nil || len(t.Dispatch) == 0 {
			return err
		}
		rows, err := tx.Query(`SELECT `+dispatchJSON+` FROM task_dispatches d WHERE d.task_id = ? ORDER BY d.seq DESC`, a.TaskID)
		t.Dispatches, err = store.Append(t.Dispatches, rows, err, func(rows *sql.Rows) (json.RawMessage, error) {
			var data []byte
			if err := rows.Scan(&data); err != nil {
				return nil, err
			}
			return localDispatch(data)
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

type listTasksArgs struct {
	Status         string `json:"status"`
	Limit          int    `json:"limit"`
	Project        string `json:"project"`
	AssigneeID     string `json:"assigneeId"`
	DispatchStatus string `json:"dispatchStatus"`
}

// defaultTaskLimit is how many tasks list_tasks and a watch give without a limit.
const defaultTaskLimit = 50

// queryTasks lists the tasks that match a, newest first.
func queryTasks(tx *sql.Tx, now time.Time, a listTasksArgs) ([]task, error) {
	rows, err := tx.Query(taskSelect+`
		WHERE (:status = '' OR `+taskStatus+` = :status) AND (:project = '' OR t.project = :project)
			AND (:assignee = '' OR d.assignee_id = :assignee) AND (:dispatch = '' OR d.status = :dispatch)
		ORDER BY t.created_at DESC, t.rowid DESC LIMIT :limit`,
		sql.Named("now", now.UnixMilli()), sql.Named("status", a.Status), sql.Named("project", a.Project),
		sql.Named("assignee", a.AssigneeID), sql.Named("dispatch", a.DispatchStatus), sql.Named("limit", a.Limit))
	return store.Append([]task{}, rows, err, func(rows *sql.Rows) (task, error) { return scanTask(rows) })
}

func (c *Core) listTasks(call api.Call, a listTasksArgs) (any, error) {
	project := strings.TrimSpace(a.Project)
	if a.Project != "" && project == "" {
		return nil, api.Errorf("Enter a project key or omit project.")
	}
	a.Project = project
	var tasks []task
	err := c.tx(call, func(tx *sql.Tx) error {
		var err error
		tasks, err = queryTasks(tx, c.d.Clock.Now(), a)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": len(tasks), "tasks": tasks}, nil
}

// ---------------------------------------------------------------------------
// update_task, cancel_task

type updateTaskArgs struct {
	TaskID       string          `json:"taskId"`
	Status       *string         `json:"status"`
	Progress     *float64        `json:"progress"`
	ResultURI    *string         `json:"result_uri"`
	ErrorMessage *string         `json:"error_message"`
	Metadata     json.RawMessage `json:"metadata"`
}

func (c *Core) updateTask(call api.Call, a updateTaskArgs) (any, error) {
	sets := []string{"updated_at = ?"}
	now := c.d.Clock.Now()
	values := []any{store.ISO(now)}
	set := func(column string, v any) {
		sets = append(sets, column+" = ?")
		values = append(values, v)
	}
	if a.Status != nil {
		set("status", *a.Status)
	}
	if a.Progress != nil {
		set("progress", *a.Progress)
	}
	if a.ResultURI != nil {
		set("result_uri", *a.ResultURI)
	}
	if a.ErrorMessage != nil {
		set("error_message", *a.ErrorMessage)
	}
	if len(a.Metadata) > 0 {
		set("metadata", string(a.Metadata))
	}
	values = append(values, a.TaskID)
	var t task
	err := c.tx(call, func(tx *sql.Tx) error {
		previous, err := loadTask(tx, a.TaskID, now)
		if err != nil {
			return err
		}
		if len(previous.Dispatch) != 0 {
			return api.Errorf("Use report_task to update an assigned task.")
		}
		if _, err = tx.Exec(`UPDATE tasks SET `+strings.Join(sets, ", ")+` WHERE id = ?`, values...); err != nil {
			return err
		}
		t, err = loadTask(tx, a.TaskID, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// cancelTask cancels a task. An assignee that knows of it is told; an assignment
// that it has not seen is taken out of its inbox instead.
func (c *Core) cancelTask(call api.Call, a taskIDArgs) (any, error) {
	type dispatch struct {
		id, owner, assignee, message string
		known                        bool // taskdispatch.Known
	}
	load := func(row *sql.Row) (dispatch, error) {
		var d dispatch
		err := row.Scan(&d.id, &d.owner, &d.assignee, &d.message, &d.known)
		if err == sql.ErrNoRows {
			err = nil // never assigned
		}
		return d, err
	}
	const query = `SELECT d.id, d.owner_id, d.assignee_id, d.message_id, ` + taskdispatch.Known + `
		FROM tasks t JOIN task_dispatches d ON ` + taskdispatch.Current + ` WHERE t.id = ?`
	d, err := load(c.d.Store.DB.QueryRow(query, a.TaskID))
	if err != nil {
		return nil, err
	}
	// Identities uses the database too, so it is asked before the transaction.
	var caller api.Identity
	if d.owner != "" {
		if caller, err = c.d.Identities.Identity(call); err != nil {
			return nil, err
		}
	}
	err = c.tx(call, func(tx *sql.Tx) error {
		if d, err = load(tx.QueryRow(query, a.TaskID)); err != nil {
			return err
		}
		if d.owner != "" && (caller.Kind != api.IdentitySession || caller.Subagent || (caller.ID != d.owner && !caller.UserClient)) {
			return api.Errorf("Only the assigning conversation or the user can cancel this task.")
		}
		now := c.d.Clock.Now()
		current, err := loadTask(tx, a.TaskID, now)
		if err != nil {
			return err
		}
		if current.Status != "pending" && current.Status != "running" {
			return api.Errorf("Task '%s' is already %s and cannot be cancelled.", a.TaskID, current.Status)
		}
		if _, err := tx.Exec(`UPDATE tasks SET status = 'cancelled', updated_at = ? WHERE id = ?`, store.ISO(now), a.TaskID); err != nil {
			return err
		}
		return taskdispatch.InvalidateMessage(tx, d.message)
	})
	if err != nil {
		return nil, err
	}
	if d.known {
		c.d.Sessions.SessionNotice(d.assignee, fmt.Sprintf(c.d.Contract.Hook.Texts.TaskCancelled, caller.Name, a.TaskID, d.id),
			api.NoticeData{Type: api.NoticeTaskCancelled, TaskID: a.TaskID, DispatchID: d.id, Session: caller.ID, Name: caller.Name})
	}
	return map[string]any{"ok": true, "taskId": a.TaskID, "message": "Task cancelled."}, nil
}
