package agents

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

type assignTaskArgs struct {
	TaskID             string `json:"taskId"`
	To                 string `json:"to"`
	Brief              string `json:"brief"`
	ExpectedDispatchID string `json:"expectedDispatchId"`
	Title              string `json:"title"`
	Project            string `json:"project"`
	RequestID          string `json:"requestId"`
	NotifyWhenIdle     bool   `json:"notifyWhenIdle"`
	// Writes is nil when the call does not say what the work changes.
	Writes         *[]string `json:"writes"`
	CheckedTaskIDs []string  `json:"checkedTaskIds"`
}

// titleMax is the longest title assign_task stores for a task it creates.
const titleMax = 128

// newTaskTitle is the title of a task assign_task creates: the given title, else
// the first line of the brief, cut to titleMax characters.
func newTaskTitle(title, brief string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	first, _, _ := strings.Cut(strings.TrimSpace(brief), "\n")
	first = strings.TrimSpace(first)
	if r := []rune(first); len(r) > titleMax {
		first = string(r[:titleMax])
	}
	return first
}

type assignmentReceipt struct {
	TaskID     string    `json:"taskId"`
	DispatchID string    `json:"dispatchId"`
	MessageID  string    `json:"messageId"`
	To         recipient `json:"to"`
	// Note: the recipient is not listening, so it may not see the task soon.
	Note string `json:"note,omitempty"`
	// Related is the unfinished work of the project that may touch the same files, at most relatedMax of RelatedCount.
	Related      []relatedTask `json:"related,omitempty"`
	RelatedCount int           `json:"relatedCount,omitempty"`
}

// acceptMinutes is how long an assignment may stay unaccepted before its owner is told.
func (a *conversationStore) acceptMinutes() int64 {
	return a.hook.Timing.AssignmentAcceptMs / 60000
}

// notListeningNote is the receipt's note for a recipient that is idle or offline, "" otherwise.
func (a *conversationStore) notListeningNote(s recipient) string {
	if s.Status != "idle" && s.Status != "offline" {
		return ""
	}
	return fmt.Sprintf(a.hook.Texts.AssignedNotListening, s.Name, s.Status, a.acceptMinutes())
}

// requestedTask is the receipt of the task that the conversation created with
// this requestId, with its current dispatch; nil when there is none.
func (a *conversationStore) requestedTask(ownerID, requestID string, now time.Time) (*assignmentReceipt, error) {
	var r assignmentReceipt
	err := a.db().QueryRowContext(bg, `SELECT t.id, d.id, d.message_id, d.assignee_id, d.assignee_name,
		COALESCE(d.assignee_status, s.status, 'offline')
		FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		LEFT JOIN session_runtime s ON s.id = d.assignee_id WHERE t.creator_id = ? AND t.request_id = ?`, ownerID, requestID).
		Scan(&r.TaskID, &r.DispatchID, &r.MessageID, &r.To.ID, &r.To.Name, &r.To.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Note = a.notListeningNote(r.To)
	scope, err := a.scopeOf(a.db(), r.TaskID, now)
	r.addRelated(scope)
	return &r, err
}

func (a *Agents) toolAssignTask(c api.Call, args assignTaskArgs) (any, error) {
	owner, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Brief) == "" {
		return nil, api.Errorf("Enter the work to assign.")
	}
	newTask := args.TaskID == ""
	if newTask && args.ExpectedDispatchID != "" {
		return nil, api.Errorf("Give the taskId of the task to reassign with expectedDispatchId, or omit both to create a task.")
	}
	now := a.o.Clock.Now()
	if args.RequestID != "" {
		if !newTask {
			return nil, api.Errorf("requestId is for a task that this call creates: omit it or taskId.")
		}
		// Every tool call here holds a.mu, so of two that arrive together the second finds the task.
		if receipt, err := a.storage.requestedTask(owner.ID, args.RequestID, now); receipt != nil || err != nil {
			return receipt, err
		}
	}
	project := strings.TrimSpace(args.Project)
	if args.Project != "" && project == "" {
		return nil, api.Errorf("Enter a project key or omit project.")
	}
	if args.Writes != nil {
		writes, err := writePaths(*args.Writes)
		if err != nil {
			return nil, err
		}
		args.Writes = &writes
	}
	assignee, err := a.storage.findRecipient(args.To)
	if err != nil {
		return nil, err
	}
	receipt, wake, err := a.storage.assignTask(owner, assignee, args, project, now, a.delivery.runs[owner.ID])
	if err != nil {
		return nil, err
	}
	if len(wake) > 0 && args.NotifyWhenIdle {
		if err := a.storage.subscribeIdle(owner.ID, assignee.ID, now); err != nil {
			return nil, err
		}
	}
	a.notifyEvents()
	a.waiters.wake(wake...)
	receipt.Note = a.storage.notListeningNote(receipt.To)
	return receipt, nil
}

// assignTask commits the dispatch with its message and any reassignment
// notice. A retry returns the same receipt with no sessions to wake.
func (a *conversationStore) assignTask(owner, assignee *session, args assignTaskArgs, project string, now time.Time, run *chatRun) (assignmentReceipt, []string, error) {
	newTask := args.TaskID == ""
	if newTask {
		args.TaskID = taskdispatch.NewTaskID(now)
	}
	receipt := assignmentReceipt{TaskID: args.TaskID}
	var wake []string
	err := a.tx(func(tx *sql.Tx) error {
		if newTask {
			metadata, err := json.Marshal(map[string]string{"title": newTaskTitle(args.Title, args.Brief)})
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(bg, `INSERT INTO tasks (id, status, progress, metadata, created_at, updated_at, project, creator_id, request_id)
				VALUES (?, 'pending', 0.0, ?, ?, ?, ?, ?, ?)`, args.TaskID, string(metadata), store.ISO(now), store.ISO(now), project, owner.ID, args.RequestID); err != nil {
				return err
			}
		}
		var status, creator string
		var deadline sql.NullInt64
		err := tx.QueryRowContext(bg, `SELECT status, creator_id,
			`+taskdispatch.Deadline+`
			FROM tasks t WHERE id = ?`, args.TaskID).Scan(&status, &creator, &deadline)
		if errors.Is(err, sql.ErrNoRows) {
			return api.Errorf("Task '%s' not found.", args.TaskID)
		}
		if err != nil {
			return err
		}
		var currentID, previousID, ownerID, brief, messageID string
		var original recipient
		var working bool // the assignee knows of its dispatch and has not finished it
		err = tx.QueryRowContext(bg, `SELECT d.id, d.previous_id, d.owner_id, d.assignee_id, d.assignee_name,
			COALESCE(d.assignee_status, s.status, 'offline'), d.brief, d.message_id,
			d.status NOT IN ('completed', 'failed') AND `+taskdispatch.Known+`
			FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
			LEFT JOIN session_runtime s ON s.id = d.assignee_id WHERE t.id = ?`, args.TaskID).
			Scan(&currentID, &previousID, &ownerID, &original.ID, &original.Name, &original.Status, &brief, &messageID, &working)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if currentID != "" && ownerID != owner.ID {
			return api.Errorf("Only the conversation that assigned this task can reassign it.")
		}
		// A retry can still name the original recipient after a rename, disconnect or cleanup.
		if currentID != "" && previousID == args.ExpectedDispatchID && brief == args.Brief &&
			(args.To == original.ID || args.To == original.Name || (assignee != nil && assignee.ID == original.ID)) {
			receipt.DispatchID, receipt.MessageID, receipt.To = currentID, messageID, original
			scope, err := a.scopeOf(tx, args.TaskID, now)
			receipt.addRelated(scope)
			return err
		}
		if assignee == nil {
			return noRecipient(args.To, "Choose another known conversation (call peers for session IDs and names).")
		}
		if assignee.ID == owner.ID {
			return api.Errorf("Choose another known conversation (call peers for session IDs and names).")
		}
		receipt.To = recipient{ID: assignee.ID, Name: assignee.Name, Status: assignee.Status}
		if currentID != args.ExpectedDispatchID {
			return api.Errorf("The current dispatch changed. Call get_task and use its dispatch.id to reassign.")
		}
		if currentID == "" {
			if creator != "" && creator != owner.ID {
				return api.Errorf("Only the creating conversation can make the first assignment.")
			}
			if creator == "" && status != "pending" {
				return api.Errorf("Only a pending task without a known creator can be assigned for the first time.")
			}
		}
		expiresAt := a.messageDeadline(now)
		if deadline.Valid && deadline.Int64 < expiresAt.UnixMilli() {
			expiresAt = time.UnixMilli(deadline.Int64)
		}
		expired := !expiresAt.After(now)
		if expired || status == "completed" || status == "cancelled" {
			return api.Errorf("An expired, completed or cancelled task cannot be assigned.")
		}
		if !newTask && project != "" {
			if _, err := tx.ExecContext(bg, "UPDATE tasks SET project = ? WHERE id = ? AND project = ''", project, args.TaskID); err != nil {
				return err
			}
		}
		if args.Writes != nil {
			writes, err := json.Marshal(*args.Writes)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(bg, "UPDATE tasks SET writes = ? WHERE id = ?", string(writes), args.TaskID); err != nil {
				return err
			}
		}
		scope, err := a.scopeOf(tx, args.TaskID, now)
		if err != nil {
			return err
		}
		if args.Writes != nil && len(*args.Writes) > 0 && scope.project == "" {
			return api.Errorf("Give project with writes: the files are compared with the other work of that project.")
		}
		if err := scope.unchecked(args.CheckedTaskIDs); err != nil {
			return err
		}
		receipt.addRelated(scope)
		receipt.DispatchID = uuid.NewString()
		// A new dispatch starts at revision 0 (task_dispatches.revision).
		const revision = 0
		text := fmt.Sprintf("Task %s, dispatch %s, revision %d. Report with report_task(taskId, dispatchId, status, report, expectedRevision): "+
			"accepted when you start, completed or failed at the end. expectedRevision is %d for your first report, then the revision each report returns. "+
			"A report holds at most 2400 characters: put a longer result into a file and its path into result_uri. "+
			"Use reply only to ask the sender a question.\n\n%s%s",
			args.TaskID, receipt.DispatchID, revision, revision, args.Brief, scope.note())
		receipt.MessageID, err = a.insertMessage(tx, owner.ID, assignee.ID, text, "", nil, false, true, messageExtra{}, now, expiresAt)
		if err != nil {
			return err
		}
		wake = append(wake, assignee.ID)
		if _, err := tx.ExecContext(bg, `INSERT INTO task_dispatches
			(id, task_id, previous_id, owner_id, owner_name, assignee_id, assignee_name, assignee_status, brief, message_id, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, receipt.DispatchID, args.TaskID, currentID,
			owner.ID, cmp.Or(owner.Title, owner.Name), assignee.ID, assignee.Name, assignee.Status, args.Brief, receipt.MessageID, store.ISO(now)); err != nil {
			return err
		}
		if err := a.registerCallWork(tx, args.TaskID, owner, assignee, run, now, a.hook.DirectClient(owner.Client)); err != nil {
			return err
		}
		if messageID != "" {
			if err := taskdispatch.InvalidateMessage(tx, messageID); err != nil {
				return err
			}
			// The same assignee learns it from the new assignment.
			var replaced *session
			if working && original.ID != assignee.ID {
				if replaced, err = getSession(tx, original.ID); err != nil {
					return err
				}
			}
			if replaced != nil {
				text := fmt.Sprintf(a.hook.Texts.TaskReassigned, owner.Name, args.TaskID, currentID, assignee.Name)
				data := api.NoticeData{Type: api.NoticeTaskReassigned, TaskID: args.TaskID, DispatchID: currentID, Session: owner.ID, Name: owner.Name}
				if err := a.addNotice(tx, replaced.ID, text, data, now); err != nil {
					return err
				}
				wake = append(wake, replaced.ID)
			}
		}
		_, err = tx.ExecContext(bg, `UPDATE tasks SET status = 'pending', progress = 0,
			result_uri = NULL, error_message = NULL, updated_at = ? WHERE id = ?`, store.ISO(now), args.TaskID)
		return err
	})
	return receipt, wake, err
}

type reportTaskArgs struct {
	TaskID           string `json:"taskId"`
	DispatchID       string `json:"dispatchId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	Status           string `json:"status"`
	Report           string `json:"report"`
	ResultURI        string `json:"result_uri"`
	RequestID        string `json:"requestId"`
}

type reportReceipt struct {
	TaskID     string `json:"taskId"`
	DispatchID string `json:"dispatchId"`
	Status     string `json:"status"`
	Revision   int64  `json:"revision"`
	Applied    bool   `json:"applied"`
}

// requestedReport is the receipt of the report_task call that the conversation
// made with this requestID; nil when there is none.
func (a *conversationStore) requestedReport(sessionID, requestID string) (*reportReceipt, error) {
	var r reportReceipt
	err := a.db().QueryRowContext(bg,
		`SELECT task_id, dispatch_id, status, revision, applied FROM task_report_requests WHERE session_id = ? AND request_id = ?`,
		sessionID, requestID).Scan(&r.TaskID, &r.DispatchID, &r.Status, &r.Revision, &r.Applied)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (a *Agents) toolReportTask(c api.Call, args reportTaskArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	if args.RequestID != "" {
		// Every tool call here holds a.mu, so of two that arrive together the second finds the receipt.
		if first, err := a.storage.requestedReport(self.ID, args.RequestID); first != nil || err != nil {
			return first, err
		}
	}
	if strings.TrimSpace(args.Report) == "" {
		return nil, api.Errorf("Enter a report for this assignment.")
	}
	receipt, notify, err := a.storage.reportTask(self.ID, args, a.o.Clock.Now())
	if err != nil {
		return nil, err
	}
	a.notifyEvents()
	if notify != "" {
		a.waiters.wake(notify)
	}
	return receipt, nil
}

// reportTask applies the report and writes its message in one transaction.
// Return the owner to wake only when there is a new message for it.
func (a *conversationStore) reportTask(sessionID string, args reportTaskArgs, now time.Time) (reportReceipt, string, error) {
	receipt := reportReceipt{TaskID: args.TaskID, DispatchID: args.DispatchID, Status: args.Status}
	var notify string
	err := a.tx(func(tx *sql.Tx) error {
		var owner, assignee, status, report, resultURI, messageID, taskStatus string
		var current, expired bool
		var revision int64
		err := tx.QueryRowContext(bg, `SELECT d.owner_id, d.assignee_id, d.status, d.report, d.result_uri, d.revision,
			d.message_id, t.status, `+taskdispatch.Current+`,
			COALESCE(`+taskdispatch.Deadline+` <= ?, 0)
			FROM task_dispatches d JOIN tasks t ON t.id = d.task_id WHERE d.task_id = ? AND d.id = ?`,
			now.UnixMilli(), args.TaskID, args.DispatchID).
			Scan(&owner, &assignee, &status, &report, &resultURI, &revision, &messageID, &taskStatus, &current, &expired)
		if errors.Is(err, sql.ErrNoRows) {
			return api.Errorf("Dispatch '%s' was not found on task '%s'.", args.DispatchID, args.TaskID)
		}
		if err != nil {
			return err
		}
		if assignee != sessionID {
			return api.Errorf("Only the assigned conversation can report this dispatch.")
		}
		recordRequest := func() error {
			if args.RequestID == "" {
				return nil
			}
			_, err := tx.ExecContext(bg, `INSERT INTO task_report_requests (session_id, request_id, task_id, dispatch_id, status, revision, applied, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				sessionID, args.RequestID, receipt.TaskID, receipt.DispatchID, receipt.Status, receipt.Revision, receipt.Applied, store.ISO(now))
			return err
		}
		active := current && !expired && (taskStatus == "pending" || taskStatus == "running")
		sameReport := status == args.Status && report == args.Report && resultURI == args.ResultURI
		if sameReport && (args.ExpectedRevision == revision || args.ExpectedRevision == revision-1) {
			receipt.Revision = revision
			receipt.Applied = current && (active || taskStatus == status)
			return recordRequest()
		}
		if args.ExpectedRevision != revision {
			return api.Errorf("The report revision changed. Call get_task before reporting again.")
		}
		if current && !active {
			return api.Errorf("This task is closed or expired.")
		}
		if status == "completed" || status == "failed" {
			return api.Errorf("This dispatch already has a final report.")
		}
		if _, err := tx.ExecContext(bg, `UPDATE task_dispatches SET status = ?, report = ?, result_uri = ?,
			revision = revision + 1, updated_at = ? WHERE id = ?`, args.Status, args.Report, args.ResultURI, store.ISO(now), args.DispatchID); err != nil {
			return err
		}
		receipt.Revision = revision + 1
		if _, err := tx.ExecContext(bg, `UPDATE agent_messages SET status = 'read', read_at = ?
			WHERE id = ? AND status = 'unread'`, store.ISO(now), messageID); err != nil {
			return err
		}
		if !active {
			return recordRequest()
		}
		taskStatus, progress := "running", 0.0
		var result, failure any
		switch args.Status {
		case "completed":
			taskStatus, progress = "completed", 1
		case "failed":
			taskStatus, failure = "failed", args.Report
		}
		if args.ResultURI != "" {
			result = args.ResultURI
		}
		if _, err := tx.ExecContext(bg, `UPDATE tasks SET status = ?, progress = ?, result_uri = ?, error_message = ?,
			updated_at = ? WHERE id = ?`, taskStatus, progress, result, failure, store.ISO(now), args.TaskID); err != nil {
			return err
		}
		receipt.Applied = true
		if err := taskInHand(tx, args.DispatchID, sessionID, args.Status == "accepted", now); err != nil {
			return err
		}
		if err := recordRequest(); err != nil {
			return err
		}
		if err := a.taskCallResult(tx, args.TaskID, now); err != nil {
			return err
		}
		// Accepting changes only the task's state, which get_task, list_tasks and peers show:
		// the owner gets no message for it. Blocked and final reports reach the owner.
		if args.Status == "accepted" {
			return nil
		}
		text := fmt.Sprintf("Task %s, dispatch %s: %s.\n\n%s", args.TaskID, args.DispatchID, args.Status, args.Report)
		if args.ResultURI != "" {
			text += "\n\nEvidence: " + args.ResultURI
		}
		id, err := a.insertMessage(tx, sessionID, owner, text, "", nil, false, true, messageExtra{}, now, a.messageDeadline(now))
		if err != nil {
			return err
		}
		raw, err := json.Marshal(taskReport{args.TaskID, args.DispatchID, args.Status, args.Report, args.ResultURI})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(bg, "UPDATE agent_messages SET report = ? WHERE id = ?", string(raw), id); err != nil {
			return err
		}
		notify = owner
		return nil
	})
	return receipt, notify, err
}

// remindUnaccepted tells the owner of each current assignment that is still not
// accepted assignmentAcceptMs after it was made, once per dispatch, with a notice
// that wakes it (mu held).
func (a *Agents) remindUnaccepted(now time.Time) error {
	owners, err := a.storage.assignmentReminders(now)
	if err != nil {
		return err
	}
	a.waiters.wake(owners...)
	return nil
}

// assignmentReminders stores one notice per overdue dispatch and returns
// its owners in dispatch order, each once.
func (a *conversationStore) assignmentReminders(now time.Time) ([]string, error) {
	cutoff := store.ISO(now.Add(-ms(a.hook.Timing.AssignmentAcceptMs)))
	var owners []string
	err := a.tx(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(bg, `SELECT d.id, d.task_id, d.owner_id, d.assignee_id, d.assignee_name, COALESCE(s.status, 'offline')
			FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
			LEFT JOIN session_runtime s ON s.id = d.assignee_id
			WHERE d.status = 'assigned' AND d.accept_reminded = 0 AND d.updated_at <= ? AND t.status = 'pending'
				AND COALESCE(`+taskdispatch.Deadline+` > ?, 1)
			ORDER BY d.seq`, cutoff, now.UnixMilli())
		type row struct{ dispatch, task, owner, assignee, name, status string }
		list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (row, error) {
			var r row
			return r, rows.Scan(&r.dispatch, &r.task, &r.owner, &r.assignee, &r.name, &r.status)
		})
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, r := range list {
			if _, err := tx.ExecContext(bg, "UPDATE task_dispatches SET accept_reminded = 1 WHERE id = ?", r.dispatch); err != nil {
				return err
			}
			text := fmt.Sprintf(a.hook.Texts.AssignmentNotAccepted, r.name, r.assignee, r.task, r.dispatch, a.acceptMinutes(), r.status)
			data := api.NoticeData{Type: api.NoticeTaskNotAccepted, TaskID: r.task, DispatchID: r.dispatch, Session: r.assignee, Name: r.name, Offline: r.status == "offline"}
			if err := a.addNotice(tx, r.owner, text, data, now); err != nil {
				return err
			}
			if !seen[r.owner] {
				seen[r.owner] = true
				owners = append(owners, r.owner)
			}
		}
		return nil
	})
	return owners, err
}

// SessionNotice (api.SessionNotifier) gives the session a notice and wakes it with it.
func (a *Agents) SessionNotice(sessionID, text string, data api.NoticeData) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	if data.Type == api.NoticeTaskCancelled {
		a.notifyEvents()
	}
	s, err := getSession(a.storage.db(), sessionID)
	if err != nil {
		a.logErr("session notice", err)
		return
	}
	if s == nil {
		return
	}
	if err := a.storage.addNotice(a.storage.db(), sessionID, text, data, a.o.Clock.Now()); err != nil {
		a.logErr("session notice", err)
		return
	}
	a.waiters.wake(sessionID)
}

// RemindAssignments runs remindUnaccepted for the host's periodic check; the
// hook events and tool calls run it too.
func (a *Agents) RemindAssignments(context.Context) (string, error) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	return "", a.remindUnaccepted(a.o.Clock.Now())
}
