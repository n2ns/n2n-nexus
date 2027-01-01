package agents

import (
	"cmp"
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
	Done     bool   `json:"done"`
}

type callUserReceipt struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

// toolCallUser queues a question the work cannot go on without, or registers
// that the user wants a call once the work is done, or that this work is done (mu held).
func (a *Agents) toolCallUser(c api.Call, args callUserArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	args.Question = strings.TrimSpace(args.Question)
	given := 0
	for _, is := range []bool{args.Question != "", args.WhenDone, args.Done} {
		if is {
			given++
		}
	}
	if given != 1 {
		return nil, api.Errorf("Give one of question, whenDone: true and done: true.")
	}
	texts := a.o.Contract.Hook.Texts
	now := a.o.Clock.Now()
	if args.Done {
		n, err := store.Affected(a.storage.db().ExecContext(bg, "UPDATE call_done SET done=1 WHERE session_id=?", self.ID))
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, api.Errorf("%s", texts.CallUserNotAsked)
		}
		a.storage.logCall(self.ID, "the session says the work is done: it rings at the next stop")
		return callUserReceipt{Status: "registered", Note: texts.CallUserDone}, nil
	}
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
			a.storage.logCall(self.ID, "registered for the end of the work")
			_, err := tx.Exec("INSERT INTO call_done(session_id,at) VALUES(?,?) ON CONFLICT(session_id) DO UPDATE SET done=0", self.ID, now.UnixMilli())
			return err
		}
		receipt = callUserReceipt{Status: "calling", Note: texts.CallUserCalling}
		asked, err := askedIn(tx, run.id)
		if err != nil {
			return err
		}
		if !asked {
			key := "ask:" + uuid.NewString()
			due, state := a.storage.ringAt(key, now)
			_, err := tx.Exec(`INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state,asked) VALUES(?,?,'',?,'blocked',?,?,?,?,1)`,
				key, self.ID, run.id, args.Question, now.UnixMilli(), due.UnixMilli(), state)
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

// logCall logs why a call (or the requested call of a session) rings, waits or is taken back.
func (a *conversationStore) logCall(id, why string, args ...any) {
	a.logger.Printf("agents: call %s: %s", id, fmt.Sprintf(why, args...))
}

// The user typed at a computer at most this long ago: what they have to decide shows there and on
// the phone, which rings only when they have not answered for callAnswerTime.
const (
	atComputerFor  = 10 * time.Minute
	callAnswerTime = 5 * time.Minute
)

// ringAt is when and in what state a matter that needs the user's decision is queued.
func (a *conversationStore) ringAt(key string, now time.Time) (time.Time, string) {
	if !a.typed.IsZero() && now.Sub(a.typed) < atComputerFor {
		a.logCall(key, "needs the user, who is at a computer: rings in %v without an answer", callAnswerTime)
		return now.Add(callAnswerTime), "waiting"
	}
	a.logCall(key, "needs the user: rings now")
	return now, "queued"
}

// userSpoke: the user said something to the session. Its questions and results need no call any more.
// On the phone answers can name the one they answered; then the others go on waiting (mu held).
func (a *Agents) userSpoke(id, answers string) {
	a.quotaOver(id, "the user spoke to the session")
	changed := false
	a.logErr("answered call", a.storage.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE call_done SET done=0 WHERE session_id=?", id); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id FROM call_items WHERE session_id=?1 AND (?2='' OR id=?2 OR turn_id=?2) AND (asked=1
			OR held=0 AND snoozed=0 AND state IN ('waiting','queued') AND id NOT LIKE 'stall:%' AND id NOT LIKE 'quota:%')`, id, answers)
		keys, err := store.Append([]string{}, rows, err, store.ScanString)
		if err != nil {
			return err
		}
		for _, key := range keys {
			a.storage.logCall(key, "taken back: the user spoke to the session")
			changed = true
			// The result of a task that was blocked is still to come under the same ID.
			if _, err := tx.Exec("DELETE FROM call_items WHERE id=? AND asked=0 AND reason='blocked'", key); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE call_items SET asked=0,state=CASE WHEN state='active' THEN state ELSE 'seen' END WHERE id=?", key); err != nil {
				return err
			}
		}
		return nil
	}))
	if changed {
		a.notifyCalls()
	}
}

// dropRequest: the user stopped the work, and with it the call they wanted at its end (mu held).
func (a *Agents) dropRequest(id, why string) {
	n, err := store.Affected(a.storage.db().ExecContext(bg, "DELETE FROM call_done WHERE session_id=?", id))
	a.logErr("call request", err)
	if n == 0 {
		return
	}
	a.storage.logCall(id, "request taken back: %s", why)
	_, err = a.storage.db().ExecContext(bg, "DELETE FROM call_items WHERE session_id=? AND (held!=0 OR id LIKE 'running:%')", id)
	a.logErr("call request", err)
	a.notifyCalls()
}

func exitCall(id string) string { return "exit:" + id }

// requestExited: a session that owes a call has ended. It rings unless the session soon comes back,
// as one does that is opened again. A lost connection does not come here (mu held).
func (a *Agents) requestExited(id string) {
	now := a.o.Clock.Now()
	a.logErr("call of an ended session", a.storage.tx(func(tx *sql.Tx) error {
		since, err := callRequest(tx, id)
		if err != nil || since == 0 {
			return err
		}
		var replaced bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM stalls WHERE session_id=? AND state='replacing')", id).Scan(&replaced); err != nil || replaced {
			return err
		}
		a.storage.logCall(id, "the session ended before its result: rings in %v unless it comes back", callNextTurn)
		return a.storage.requestedCall(tx, exitCall(id), id, "", "", "failed", a.o.Contract.Hook.Texts.CallSessionExited, callGoesOn, now, now.Add(callNextTurn))
	}))
	a.notifyCalls()
}

// requestBack: the session that had ended goes on (mu held).
func (a *Agents) requestBack(id string) {
	n, err := store.Affected(a.storage.db().ExecContext(bg, "DELETE FROM call_items WHERE id=? AND held!=0", exitCall(id)))
	a.logErr("call of an ended session", err)
	if n > 0 {
		a.storage.logCall(id, "the session is back: the request stays")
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
func callRequest(tx *sql.Tx, session string) (since int64, err error) {
	err = tx.QueryRow("SELECT at FROM call_done WHERE session_id=?", session).Scan(&since)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return since, err
}

// openTasks lists the unfinished tasks the session gave out, with those from before since or blocked, whose
// report does not by itself bring the session to an end, as doubtful.
func openTasks(tx *sql.Tx, session string, since int64, now time.Time) (open int, doubtful []string, err error) {
	rows, err := tx.Query(`SELECT t.id, d.status='blocked' OR ROUND(unixepoch(t.created_at,'subsec')*1000)<?1
		FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.owner_id=?2 AND t.status IN ('pending','running') AND d.status IN ('assigned','accepted','blocked')
		AND COALESCE(`+taskdispatch.Deadline+`>?3,1) ORDER BY d.seq`, since, session, now.UnixMilli())
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var doubt bool
		if err := rows.Scan(&id, &doubt); err != nil {
			return 0, nil, err
		}
		open++
		if doubt {
			doubtful = append(doubtful, "task "+id)
		}
	}
	return open, doubtful, rows.Err()
}

// stoppedWork calls the user who asked for it once the session's work is done (mu held). That the
// session has stopped is enough: no model of the phone judges it. It is not the end when the session
// has just called with a question, waits for the tasks it gave out, goes on with what has arrived,
// left something running in the background, or ran out of quota. Whether what goes on belongs to the
// work only the session knows: it is asked once, and answers with call_user done.
func (a *Agents) stoppedWork(t *endedTurn, background []any, known, goesOn, quota bool) {
	if slices.Equal(t.Sources, []string{"meeting"}) {
		return
	}
	now := a.o.Clock.Now()
	changed, notice := false, ""
	a.logErr("call at the end of work", a.storage.tx(func(tx *sql.Tx) error {
		since, err := callRequest(tx, t.Session)
		if err != nil || since == 0 {
			return err
		}
		wait := func(why string) { a.storage.logCall(t.Session, "turn %s does not ring: %s", t.ID, why) }
		if asked, err := askedIn(tx, t.ID); err != nil || asked {
			if asked {
				wait("it called with a question")
			}
			return err
		}
		if quota {
			wait("the quota is used up")
			return nil
		}
		var done, told bool
		if err := tx.QueryRow("SELECT done,asked FROM call_done WHERE session_id=?", t.Session).Scan(&done, &told); err != nil {
			return err
		}
		open, goOn, err := openTasks(tx, t.Session, since, now)
		if err != nil {
			return err
		}
		reason, held, due := "completed", callRings, now
		if t.Outcome == turnFailed {
			reason = "failed"
		}
		running := a.stillRuns(t.Session, background, known, since)
		switch {
		case goesOn:
			wait("it goes on with new input")
			held, due = callGoesOn, now.Add(callNextTurn)
		case done || reason == "failed":
		case open > 0:
			wait("tasks it gave out are open")
		case len(running) > 0:
			wait("something it started still runs")
			held, due = callStillRunning, now.Add(ms(a.o.Contract.Hook.Timing.StallCommandMs))
			// The limit counts from the first stop, or a session that looks in now and then would never reach it.
			var first sql.NullInt64
			if err := tx.QueryRow("SELECT MIN(due) FROM call_items WHERE held=? AND session_id=?", callStillRunning, t.Session).Scan(&first); err != nil {
				return err
			}
			if first.Valid {
				due = time.UnixMilli(min(due.UnixMilli(), first.Int64))
			}
		}
		if !goesOn && !done && reason != "failed" && (open > 0 || len(running) > 0) {
			goOn = append(goOn, running...)
			if !told && len(goOn) > 0 {
				notice = fmt.Sprintf(a.o.Contract.Hook.Texts.CallWaitsFor, strings.Join(goOn, "\n"))
				if err := a.storage.addNotice(tx, t.Session, notice, api.NoticeData{Type: api.NoticeStall}, now); err != nil {
					return err
				}
				if _, err := tx.Exec("UPDATE call_done SET asked=1 WHERE session_id=?", t.Session); err != nil {
					return err
				}
			}
			if open > 0 {
				return nil
			}
		}
		changed = true
		if held == callRings {
			a.storage.logCall(t.Session, "turn %s rings: the work the user wants a call for has %s", t.ID, reason)
		}
		return a.storage.requestedCall(tx, "turn:"+t.ID, t.Session, "", t.ID, reason, t.Text, held, now, due)
	}))
	if notice != "" {
		a.waiters.wake(t.Session)
	}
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
		if _, err := tx.Exec("DELETE FROM call_items WHERE session_id=? AND id LIKE 'running:%'", session); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state,held) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET task_id=excluded.task_id,reason=excluded.reason,text=excluded.text,at=excluded.at,due=excluded.due,
			state=excluded.state,held=excluded.held,snoozed=0 WHERE call_items.state!='active'`,
		key, session, task, turn, reason, text, now.UnixMilli(), due.UnixMilli(), state, held)
	return err
}

// stillRuns lists what the session started since then and goes on in the background. Claude Code lists it
// with each Stop (known); of a Codex session the daemon names the commands. One that had run longer
// than a command may before the user asked for the call, such as a development server, is not what the
// work waits for; a younger one can be the work itself.
func (a *Agents) stillRuns(id string, background []any, known bool, since int64) []string {
	since -= int64(a.o.Contract.Hook.Timing.StallCommandMs)
	commands := map[string]*stallCommand{}
	if s := a.stalls.sessions[id]; s != nil {
		commands = s.commands
	}
	var running []string
	if !known {
		for _, c := range commands {
			if (c.background || c.terminal != "") && c.since.UnixMilli() >= since {
				running = append(running, c.text)
			}
		}
		slices.Sort(running)
		return running
	}
	for _, raw := range background {
		text, _ := raw.(string)
		earlier := false
		for _, c := range commands {
			earlier = earlier || text != "" && c.text == text && c.since.UnixMilli() < since
		}
		if !earlier {
			running = append(running, cmp.Or(text, a.o.Contract.Hook.Texts.CallUnnamed))
		}
	}
	return running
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

// releaseHeld rings for the calls whose session did not go on, and says once, without ringing, that
// something still runs after the limit. A working session's next stop decides instead.
func (a *Agents) releaseHeld(tx *sql.Tx, now int64) error {
	rows, err := tx.Query(`SELECT id,session_id,held FROM call_items WHERE held!=0 AND due<=?
		AND session_id NOT IN (SELECT id FROM session_states WHERE status='working')`, now)
	type heldCall struct {
		id, session string
		held        int
	}
	due, err := store.Append([]heldCall{}, rows, err, func(rows *sql.Rows) (heldCall, error) {
		var c heldCall
		return c, rows.Scan(&c.id, &c.session, &c.held)
	})
	if err != nil {
		return err
	}
	for _, c := range due {
		if c.held == callGoesOn {
			a.storage.logCall(c.id, "rings: the session did not go on")
			if _, err := tx.Exec("DELETE FROM call_done WHERE session_id=?", c.session); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE call_items SET state='queued',held=0 WHERE id=?", c.id); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM call_items WHERE id=?", "running:"+c.session); err != nil {
				return err
			}
			continue
		}
		limit := a.o.Contract.Hook.Timing.StallCommandMs
		n, err := store.Affected(tx.Exec(`INSERT OR REPLACE INTO call_items(id,session_id,task_id,turn_id,reason,text,at,due,state)
			SELECT ?,i.session_id,'',i.turn_id,'banner',? || i.text,?,?,'banner' FROM call_items i JOIN call_done d ON d.session_id=i.session_id
			WHERE i.id=? AND d.told=0`, "running:"+c.session, a.o.Contract.Hook.Texts.CallStillRunning, now, now, c.id))
		if err != nil {
			return err
		}
		if n > 0 {
			a.storage.logCall(c.id, "does not ring: something still runs at the limit, which an unread item says")
		}
		if _, err := tx.Exec("UPDATE call_done SET told=1 WHERE session_id=?", c.session); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE call_items SET due=? WHERE id=?", now+int64(limit), c.id); err != nil {
			return err
		}
	}
	return nil
}
