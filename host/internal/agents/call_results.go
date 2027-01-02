package agents

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

func userSources(s []string) bool {
	return slices.Contains(s, "desktop") || slices.Contains(s, "phone")
}

// Sibling assignments share the originating user turn. Work delegated by
// an assignee without a fresh user request only reports to its parent.
func (a *conversationStore) registerCallWork(tx *sql.Tx, task string, owner, worker *session, run *chatRun, now time.Time, direct bool) error {
	key, caller := "task:"+task, owner.ID
	if direct {
		caller = worker.ID
	}
	origin, err := originOf(tx, owner.ID)
	if direct {
		origin, _, err = phoneOf(tx, owner.ID)
	}
	if err != nil {
		return err
	}
	if run != nil && userSources(run.Sources) {
		key = "turn:" + run.id
		// A turn can have work of two phones, whose results do not go together.
		mixed, err := store.Exists(tx.QueryRow("SELECT 1 FROM call_work WHERE work_id=? AND device!=? AND task_id!=?", key, origin, task))
		if err != nil {
			return err
		}
		if mixed {
			key = "task:" + task
		}
	} else {
		var nested bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.assignee_id=? AND t.status IN ('pending','running') AND COALESCE(`+taskdispatch.Deadline+`>?,1))`, owner.ID, now.UnixMilli()).Scan(&nested)
		if err != nil {
			return err
		}
		if nested || run != nil && len(run.Sources) > 0 {
			key = ""
		}
	}
	if _, err := tx.Exec(`INSERT INTO call_work(task_id,work_id,session_id,device) VALUES(?,?,?,?)
		ON CONFLICT(task_id) DO UPDATE SET session_id=excluded.session_id`, task, key, caller, origin); err != nil {
		return err
	}
	return a.taskCallResult(tx, task, now)
}

// A report and its event commit together. Wait for the entire group
// unless a worker needs a decision now. Reassignment retires stale results.
func (a *conversationStore) taskCallResult(tx *sql.Tx, task string, now time.Time) error {
	var key, session, owner, ownerClient, ownerStatus, origin string
	err := tx.QueryRow(`SELECT w.work_id,w.session_id,w.device,o.id,o.client,o.status FROM call_work w JOIN tasks t ON t.id=w.task_id
		JOIN task_dispatches d ON `+taskdispatch.Current+` JOIN session_states o ON o.id=d.owner_id WHERE w.task_id=?`, task).
		Scan(&key, &session, &origin, &owner, &ownerClient, &ownerStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || key == "" {
		return err
	}
	rows, err := tx.Query(`SELECT d.status,d.report FROM call_work w JOIN tasks t ON t.id=w.task_id
		JOIN task_dispatches d ON `+taskdispatch.Current+` WHERE w.work_id=? AND t.status!='cancelled' ORDER BY d.seq`, key)
	if err != nil {
		return err
	}
	defer rows.Close()
	reason := "completed"
	var reports []string
	pending := false
	for rows.Next() {
		var status, text string
		if err := rows.Scan(&status, &text); err != nil {
			return err
		}
		switch status {
		case "blocked":
			reason = "blocked"
		case "failed":
			if reason != "blocked" {
				reason = "failed"
			}
		case "completed":
		default:
			pending = true
			continue
		}
		reports = append(reports, text)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if reason != "blocked" {
		// A phone may still be ringing about the block that is over.
		if _, err := tx.Exec("UPDATE user_events SET in_call=0 WHERE id=? AND status='blocked' AND NOT EXISTS(SELECT 1 FROM call_line WHERE state='answered')", key); err != nil {
			return err
		}
	}
	if pending && reason != "blocked" || len(reports) == 0 {
		_, err = tx.Exec("UPDATE user_events SET gone=? WHERE id=? AND type=? AND gone=''", goneTakenBack, key, taskEvent)
		return err
	}
	var turn string
	if strings.HasPrefix(key, "turn:") {
		turn = strings.TrimPrefix(key, "turn:")
	}
	text := strings.Join(reports, "\n\n")
	result := eventRow{id: key, session: session, kind: taskEvent, status: reason, task: task, turn: turn, text: text, at: now, to: targetOf(origin)}
	if reason == "blocked" {
		// The session that gave the task out is woken by the report. It answers, or asks the user with call_user.
		if !a.hook.DirectClient(ownerClient) && ownerStatus != "offline" {
			a.logCall(key, "task %s is blocked: %s is asked first", task, owner)
			_, err := tx.Exec("UPDATE user_events SET gone=? WHERE id=? AND type=? AND gone=''", goneTakenBack, key, taskEvent)
			return err
		}
		return putEvent(tx, result, false, now)
	}
	if r, err := callRequest(tx, session, origin); err != nil {
		return err
	} else if len(r.devices) > 0 {
		// The reports wake the session, which goes on with them: the user asked for a call at its end.
		if open, _, err := openTasks(tx, session, origin, r.since, now); err != nil || open > 0 {
			return err
		}
		a.logCall(key, "waits for %s to go on with the result", session)
		return a.requestedCall(tx, r, workDoneEvent, key, task, turn, reason, text, callGoesOn, now, now.Add(callNextTurn))
	}
	return putEvent(tx, result, false, now)
}

// A report triggers delivery by itself. When the owner finishes summarizing
// that same work, its words replace the raw reports.
func ownerSummary(tx *sql.Tx, t *endedTurn) (bool, error) {
	if t == nil || !slices.Equal(t.Sources, []string{"agent"}) || len(t.Received) == 0 || strings.TrimSpace(t.Text) == "" {
		return false, nil
	}
	var work string
	for _, in := range t.Received {
		var key string
		err := tx.QueryRow(`SELECT w.work_id FROM agent_messages m
			JOIN call_work w ON w.task_id=json_extract(m.report,'$.taskId')
			JOIN tasks t ON t.id=w.task_id JOIN task_dispatches d ON `+taskdispatch.Current+`
			WHERE m.id=? AND m.to_id=? AND d.id=json_extract(m.report,'$.dispatchId') AND d.status=json_extract(m.report,'$.status')`, in.MessageID, t.Session).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if key == "" || work != "" && key != work {
			return false, nil
		}
		work = key
	}
	n, err := store.Affected(tx.Exec("UPDATE user_events SET text=? WHERE id=? AND session_id=? AND type=? AND status!='blocked' AND gone='' AND in_call=0", t.Text, work, t.Session, taskEvent))
	return n != 0, err
}
