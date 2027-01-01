package agents

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

type callUserArgs struct {
	Question string `json:"question"`
	WhenDone bool   `json:"whenDone"`
}

type callUserReceipt struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

// toolCallUser queues a question the work cannot go on without, or registers
// that the user wants a call once the work is done (mu held).
func (a *Agents) toolCallUser(c api.Call, args callUserArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	args.Question = strings.TrimSpace(args.Question)
	if args.WhenDone == (args.Question != "") {
		return nil, api.Errorf("Give either question or whenDone: true.")
	}
	texts := a.o.Contract.Hook.Texts
	now := a.o.Clock.Now()
	run := a.delivery.run(self.ID)
	if !userSources(run.Sources) {
		if slices.Equal(run.Sources, []string{"meeting"}) {
			return nil, api.Errorf("%s", texts.CallUserInMeeting)
		}
		assigned, err := openAssignment(a.storage.db(), self.ID, now)
		if err != nil {
			return nil, err
		}
		if assigned {
			return nil, api.Errorf("%s", texts.CallUserForTask)
		}
	}
	receipt := callUserReceipt{Status: "registered", Note: texts.CallUserRegistered}
	err = a.storage.tx(func(tx *sql.Tx) error {
		if args.WhenDone {
			_, err := tx.Exec("INSERT INTO call_done(session_id,at) VALUES(?,?) ON CONFLICT(session_id) DO NOTHING", self.ID, now.UnixMilli())
			return err
		}
		receipt = callUserReceipt{Status: "calling", Note: texts.CallUserCalling}
		asked, err := askedIn(tx, run.id)
		if err != nil {
			return err
		}
		if !asked {
			_, err := tx.Exec(`INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state,asked) VALUES(?,?,'',?,'blocked',?,?,?,'queued',1)`,
				"ask:"+uuid.NewString(), self.ID, run.id, args.Question, now.UnixMilli(), now.UnixMilli())
			return err
		}
		// One call for one matter: until the user answers, a question that has not rung takes the new words.
		n, err := store.Affected(tx.Exec("UPDATE call_items SET text=? WHERE asked=1 AND turn_id=? AND state IN ('waiting','queued')", args.Question, run.id))
		if err == nil && n == 0 {
			receipt = callUserReceipt{Status: "already_called", Note: texts.CallUserAlready}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	a.notifyCalls()
	return receipt, nil
}

// openAssignment: the session works on a task of another session, which gets its reports.
func openAssignment(q querier, id string, now time.Time) (bool, error) {
	var open bool
	err := q.QueryRowContext(bg, `SELECT EXISTS(SELECT 1 FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.assignee_id=? AND t.status IN ('pending','running') AND COALESCE(`+taskdispatch.Deadline+`>?,1))`, id, now.UnixMilli()).Scan(&open)
	return open, err
}

// askedIn: the session called the user in this turn and has had no answer.
func askedIn(tx *sql.Tx, turn string) (bool, error) {
	var asked bool
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM call_items WHERE asked=1 AND turn_id=?)", turn).Scan(&asked)
	return asked, err
}

// userSpoke: the user said something to the session, so its question needs no call any more, and
// a request that has led to a call with work still running has done its part (mu held).
func (a *Agents) userSpoke(id string) {
	_, err := a.storage.db().ExecContext(bg, "DELETE FROM call_done WHERE told=1 AND session_id=?", id)
	a.logErr("call request", err)
	n, err := store.Affected(a.storage.db().ExecContext(bg, `UPDATE call_items SET asked=0,
		state=CASE WHEN state='active' THEN state ELSE 'seen' END WHERE asked=1 AND session_id=?`, id))
	a.logErr("answered question", err)
	if n > 0 {
		a.notifyCalls()
	}
}

// A call the user asked for waits this long for the session to go on after it has more to handle.
const callNextTurn = time.Minute

// How a requested call is held back (call_items.held).
const (
	callRings = iota
	callStillRunning
	callGoesOn
)

// callRequest is the user's request to be called at the end of the session's work; since is 0 without one.
func callRequest(tx *sql.Tx, session string) (since int64, told bool, err error) {
	err = tx.QueryRow("SELECT at,told FROM call_done WHERE session_id=?", session).Scan(&since, &told)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return since, told, err
}

// stoppedWork calls the user who asked for it once the session's work is done (mu held). That the
// session has stopped is enough: no model judges it, and no model has to be reachable. It is not
// the end when the session has just called with a question, waits for the tasks it gave out, whose
// reports wake it, goes on with what has arrived, or left something running in the background.
func (a *Agents) stoppedWork(t *endedTurn, background []any, known, goesOn bool) {
	if slices.Equal(t.Sources, []string{"meeting"}) {
		return
	}
	now := a.o.Clock.Now()
	changed := false
	a.logErr("call at the end of work", a.storage.tx(func(tx *sql.Tx) error {
		since, told, err := callRequest(tx, t.Session)
		if err != nil || since == 0 {
			return err
		}
		if asked, err := askedIn(tx, t.ID); err != nil || asked {
			return err
		}
		var waits bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM call_work w JOIN tasks t ON t.id=w.task_id JOIN task_dispatches d ON `+taskdispatch.Current+`
			WHERE w.session_id=? AND t.status IN ('pending','running') AND d.status IN ('assigned','accepted')
			AND COALESCE(`+taskdispatch.Deadline+`>?,1) AND ROUND(unixepoch(t.created_at,'subsec')*1000)>=?)`, t.Session, now.UnixMilli(), since).Scan(&waits); err != nil || waits {
			return err
		}
		reason, held, due := "completed", callRings, now
		switch {
		case t.Outcome == turnFailed:
			reason = "failed"
		case goesOn:
			held, due = callGoesOn, now.Add(callNextTurn)
		case a.stillRuns(t.Session, background, known, since):
			if told {
				return nil
			}
			held, due = callStillRunning, now.Add(ms(a.o.Contract.Hook.Timing.StallCommandMs))
			// The limit counts from the first stop, or a session that looks in now and then would never ring.
			var first sql.NullInt64
			if err := tx.QueryRow("SELECT MIN(due) FROM call_items WHERE held=? AND session_id=?", callStillRunning, t.Session).Scan(&first); err != nil {
				return err
			}
			if first.Valid {
				due = time.UnixMilli(min(due.UnixMilli(), first.Int64))
			}
		}
		changed = true
		return a.storage.requestedCall(tx, "turn:"+t.ID, t.Session, "", t.ID, reason, t.Text, held, now, due)
	}))
	if changed {
		a.notifyCalls()
	}
}

// requestedCall queues the call the user asked for, in place of one held back for the session.
func (a *conversationStore) requestedCall(tx *sql.Tx, key, session, task, turn, reason, text string, held int, now, due time.Time) error {
	if strings.TrimSpace(text) == "" {
		text = a.hook.Texts.CallDoneNoText
	}
	if _, err := tx.Exec("DELETE FROM call_items WHERE held!=0 AND session_id=?", session); err != nil {
		return err
	}
	state := "waiting"
	if held == callRings {
		state = "queued"
		if _, err := tx.Exec("DELETE FROM call_done WHERE session_id=?", session); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state,held) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET task_id=excluded.task_id,reason=excluded.reason,text=excluded.text,at=excluded.at,due=excluded.due,
			state=excluded.state,held=excluded.held,snoozed=0 WHERE call_items.state!='active'`,
		key, session, task, turn, reason, text, now.UnixMilli(), due.UnixMilli(), state, held)
	return err
}

// stillRuns: something the session started since then goes on in the background. Claude Code lists it
// with each Stop (known); of a Codex session the daemon names the commands. One that had run longer
// than a call is held back when the user asked for it, such as a development server, is not what the
// work waits for; a younger one can be the work itself.
func (a *Agents) stillRuns(id string, background []any, known bool, since int64) bool {
	since -= int64(a.o.Contract.Hook.Timing.StallCommandMs)
	commands := map[string]*stallCommand{}
	if s := a.stalls.sessions[id]; s != nil {
		commands = s.commands
	}
	if !known {
		for _, c := range commands {
			if (c.background || c.terminal != "") && c.since.UnixMilli() >= since {
				return true
			}
		}
		return false
	}
	for _, raw := range background {
		text, _ := raw.(string)
		earlier := false
		for _, c := range commands {
			earlier = earlier || text != "" && c.text == text && c.since.UnixMilli() < since
		}
		if !earlier {
			return true
		}
	}
	return false
}

// commandsEnded: nothing of an idle session runs any more. Claude Code is woken by that, and its next
// stop calls the user; for Codex the last stop was the end.
func (a *Agents) commandsEnded(id string) {
	due := a.o.Clock.Now().Add(callNextTurn).UnixMilli()
	n, err := store.Affected(a.storage.db().ExecContext(bg, "UPDATE call_items SET held=?,due=MIN(due,?) WHERE held=? AND session_id=?",
		callGoesOn, due, callStillRunning, id))
	a.logErr("call at the end of work", err)
	if n > 0 {
		a.notifyCalls()
	}
}

// releaseHeld rings for the calls held back long enough, unless their session works: its next stop decides.
func (a *Agents) releaseHeld(tx *sql.Tx, now int64) error {
	const due = "held=%d AND due<=? AND session_id NOT IN (SELECT id FROM session_states WHERE status='working')"
	over, running := fmt.Sprintf(due, callGoesOn), fmt.Sprintf(due, callStillRunning)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"DELETE FROM call_done WHERE session_id IN (SELECT session_id FROM call_items WHERE " + over + ")", []any{now}},
		{"UPDATE call_items SET state='queued',held=0 WHERE " + over, []any{now}},
		{"UPDATE call_done SET told=1 WHERE session_id IN (SELECT session_id FROM call_items WHERE " + running + ")", []any{now}},
		// It has not finished, and must not sound as if it had.
		{"UPDATE call_items SET state='queued',held=0,reason='blocked',text=? || text WHERE " + running, []any{a.o.Contract.Hook.Texts.CallStillRunning, now}},
	} {
		if _, err := tx.Exec(q.sql, q.args...); err != nil {
			return err
		}
	}
	return nil
}
