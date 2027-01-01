package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/api"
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
	if run != nil && userSources(run.Sources) {
		key = "turn:" + run.id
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
	if _, err := tx.Exec(`INSERT INTO call_work(task_id,work_id,session_id) VALUES(?,?,?)
		ON CONFLICT(task_id) DO UPDATE SET session_id=excluded.session_id`, task, key, caller); err != nil {
		return err
	}
	return a.taskCallResult(tx, task, now)
}

// A report and its queue entry commit together. Wait for the entire group
// unless a worker needs a decision now. Reassignment retires stale results.
func (a *conversationStore) taskCallResult(tx *sql.Tx, task string, now time.Time) error {
	var key, session, owner, ownerClient, ownerStatus string
	err := tx.QueryRow(`SELECT w.work_id,w.session_id,o.id,o.client,o.status FROM call_work w JOIN tasks t ON t.id=w.task_id
		JOIN task_dispatches d ON `+taskdispatch.Current+` JOIN session_states o ON o.id=d.owner_id WHERE w.task_id=?`, task).
		Scan(&key, &session, &owner, &ownerClient, &ownerStatus)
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
		// The phone may still be ringing about the block that is over.
		if _, err := tx.Exec("UPDATE call_items SET state='banner' WHERE id=? AND reason='blocked' AND "+unanswered, key); err != nil {
			return err
		}
	}
	if pending && reason != "blocked" || len(reports) == 0 {
		_, err = tx.Exec("DELETE FROM call_items WHERE id=? AND (state IN ('waiting','queued','banner') OR state='missed' AND reason='blocked')", key)
		return err
	}
	var turn string
	if strings.HasPrefix(key, "turn:") {
		turn = strings.TrimPrefix(key, "turn:")
	}
	text := strings.Join(reports, "\n\n")
	if reason == "blocked" {
		// The session that gave the task out is woken by the report. It answers, or asks the user with call_user.
		if !a.hook.DirectClient(ownerClient) && ownerStatus != "offline" {
			a.logCall(key, "does not ring: task %s is blocked and %s is asked first", task, owner)
			_, err := tx.Exec("DELETE FROM call_items WHERE id=? AND state IN ('waiting','queued','banner')", key)
			return err
		}
		due, state := a.ringAt(key, now)
		return enqueueResult(tx, key, session, task, turn, reason, text, now, due, state)
	}
	if since, err := callRequest(tx, session); err != nil {
		return err
	} else if since != 0 {
		// The reports wake the session, which goes on with them: the user asked for a call at its end.
		if open, _, err := openTasks(tx, session, since, now); err != nil || open > 0 {
			return err
		}
		a.logCall(key, "waits for %s to go on with the result", session)
		return a.requestedCall(tx, key, session, task, turn, reason, text, callGoesOn, now, now.Add(callNextTurn))
	}
	a.logCall(key, "does not ring: %s, and the user did not ask for a call", reason)
	return enqueueResult(tx, key, session, task, turn, reason, text, now, now, "banner")
}

// enqueueResult: state is waiting until due, queued to ring at once, or banner for an unread item without a sound.
func enqueueResult(tx *sql.Tx, key, session, task, turn, reason, text string, at, due time.Time, state string) error {
	_, err := tx.Exec(`INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET task_id=excluded.task_id,reason=excluded.reason,text=excluded.text,
			at=excluded.at,due=excluded.due,state=excluded.state,viewed=0
		WHERE excluded.task_id!='' AND call_items.snoozed=0 AND CASE WHEN call_items.reason='blocked' AND call_items.rung
			THEN excluded.reason!='blocked' AND call_items.state IN ('banner','missed') ELSE call_items.state IN ('waiting','queued','banner') END`,
		key, session, task, turn, reason, text, at.UnixMilli(), due.UnixMilli(), state)
	return err
}

func readCallTurn(tx *sql.Tx, id string) (endedTurn, int64, error) {
	var seq int64
	var raw []byte
	var t endedTurn
	err := tx.QueryRow("SELECT seq,json_extract(payload,'$.turn') FROM chat_events WHERE json_extract(payload,'$.turn.id')=?", id).Scan(&seq, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return t, 0, errCallInput
	}
	if err != nil {
		return t, 0, err
	}
	err = json.Unmarshal(raw, &t)
	return t, seq, err
}

// offerCall takes a phone's judgement of a turn. It never rings: it leaves an unread item. Whether
// the user wants a call is registered with call_user.
func (a *Agents) offerCall(tx *sql.Tx, r api.CallAction, now time.Time) error {
	if r.TurnID == "" {
		return errCallInput
	}
	if r.Action == "immediate" {
		return nil
	}
	if !slices.Contains([]string{"completed", "failed", "blocked", "banner"}, r.Reason) {
		return errCallInput
	}
	t, seq, err := readCallTurn(tx, r.TurnID)
	if err != nil {
		return err
	}
	root := t.ID
	if !userSources(t.Sources) {
		if !slices.Equal(t.Sources, []string{"system"}) || r.OriginTurnID == "" {
			return nil
		}
		origin, prior, err := readCallTurn(tx, r.OriginTurnID)
		if err != nil {
			return err
		}
		if prior >= seq || origin.Session != t.Session || !userSources(origin.Sources) {
			return errCallInput
		}
		root = origin.ID
	}
	key := "turn:" + root
	var assigned bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM call_work WHERE work_id=?)", key).Scan(&assigned); err != nil {
		return err
	}
	if assigned || strings.TrimSpace(t.Text) == "" {
		return nil
	}
	// The Host has an item for this turn by itself, or the session has called with a question.
	var called bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM call_items WHERE turn_id=? AND (asked!=0 OR held!=0 OR id!=? AND id NOT LIKE 'ask:%'))", t.ID, key).Scan(&called); err != nil || called {
		return err
	}
	// A progress banner can precede a separate background completion.
	if root != t.ID && r.Reason != "banner" {
		if _, err := tx.Exec("DELETE FROM call_items WHERE id=? AND state='banner' AND reason='banner'", key); err != nil {
			return err
		}
	}
	at, err := time.Parse(time.RFC3339Nano, t.EndedAt)
	if err != nil {
		return err
	}
	a.storage.logCall(key, "does not ring: a phone judged it %s, and the user did not ask for a call", r.Reason)
	return enqueueResult(tx, key, t.Session, "", root, r.Reason, t.Text, at, at, "banner")
}

// A report triggers delivery by itself. When the owner finishes summarizing
// that same work before ringing, read its words instead of the raw reports.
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
	n, err := store.Affected(tx.Exec("UPDATE call_items SET text=? WHERE id=? AND session_id=? AND state IN ('waiting','queued','banner')", t.Text, work, t.Session))
	return n != 0, err
}
