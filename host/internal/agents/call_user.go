package agents

import (
	"cmp"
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
	"nexus/host/internal/taskdispatch"
)

type callUserArgs struct {
	Question string `json:"question"`
	// Options is nil when they are left out. Only a question asked again may leave out both: it keeps its own.
	Options  []string `json:"options"`
	Confirm  bool     `json:"confirm"`
	WhenDone bool     `json:"whenDone"`
	Done     bool     `json:"done"`
	Again    bool     `json:"again"`
	Check    bool     `json:"check"`
}

type callUserReceipt struct {
	Status string `json:"status"`
	Note   string `json:"note"`
	// State and Seen: with already_called, the last state a device reported and whether the user has looked at it.
	State string `json:"state,omitempty"`
	Seen  *bool  `json:"seen,omitempty"`
	// Said is there with checked, newest first.
	Said []saidState `json:"said,omitzero"`
}

// toolCallUser puts a question to the user that the work cannot go on without, or registers
// that the user wants a call once the work is done, or that this work is done, or says what
// has become of the last words and files of the session (mu held).
func (a *Agents) toolCallUser(c api.Call, args callUserArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	args.Question = strings.TrimSpace(args.Question)
	given := 0
	for _, is := range []bool{args.Question != "", args.WhenDone, args.Done, args.Check} {
		if is {
			given++
		}
	}
	if given != 1 || (args.Again || args.Confirm || args.Options != nil) && args.Question == "" {
		return nil, api.Errorf("Give one of question, whenDone: true, done: true and check: true; again, options and confirm go with question.")
	}
	if args.Confirm && len(args.Options) > 0 {
		return nil, api.Errorf("Give options or confirm: true, not both.")
	}
	texts := a.o.Contract.Hook.Texts
	now := a.o.Clock.Now()
	if args.Check {
		said, err := lastSaid(a.storage.db(), self.ID, userSources(a.delivery.run(self.ID).Sources))
		if err != nil {
			return nil, err
		}
		return callUserReceipt{Status: "checked", Note: texts.CallUserChecked, Said: said}, nil
	}
	if args.Done {
		err := a.storage.tx(func(tx *sql.Tx) error {
			origin, err := originOf(tx, self.ID)
			if err != nil {
				return err
			}
			r, err := callRequest(tx, self.ID, origin)
			if err == nil && len(r.devices) == 0 {
				err = api.Errorf("%s", texts.CallUserNotAsked)
			}
			if err != nil {
				return err
			}
			return r.each(tx, "UPDATE call_done SET done=1 WHERE session_id=? AND device=?")
		})
		if err != nil {
			return nil, err
		}
		a.storage.logCall(self.ID, "the session says the work is done: it is told at the next stop")
		return callUserReceipt{Status: "registered", Note: texts.CallUserDone}, nil
	}
	run := a.delivery.run(self.ID)
	if !userSources(run.Sources) && !run.check {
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
	if len(args.Options) == 1 {
		return nil, api.Errorf("%s", texts.CallUserOneOption)
	}
	answerable := args.Options != nil || args.Confirm
	options := ""
	if len(args.Options) > 0 {
		raw, err := json.Marshal(args.Options)
		if err != nil {
			return nil, err
		}
		options = string(raw)
	}
	receipt := callUserReceipt{Status: "registered", Note: texts.CallUserRegistered}
	err = a.storage.tx(func(tx *sql.Tx) error {
		origin, err := originOf(tx, self.ID)
		if err != nil {
			return err
		}
		if args.WhenDone {
			a.storage.logCall(self.ID, "registered for the end of the work")
			_, err := tx.Exec("INSERT INTO call_done(session_id,device,at) VALUES(?,?,?) ON CONFLICT(session_id,device) DO UPDATE SET done=0", self.ID, origin, now.UnixMilli())
			return err
		}
		// has answers with what has become of the question id so far.
		has := func(id string) error {
			receipt = callUserReceipt{Status: "already_called", Note: texts.CallUserAlready}
			return tx.QueryRow("SELECT state,seen FROM user_events WHERE id=?", id).Scan(&receipt.State, &receipt.Seen)
		}
		sent := func(id string) error {
			note, err := a.sentNote(tx, id)
			receipt = callUserReceipt{Status: "sent", Note: note}
			return err
		}
		turn := run.id
		if run.check {
			// Nobody sees this turn: the question belongs to the one before it.
			if err := tx.QueryRow("SELECT turn_id FROM session_turns WHERE session_id=?", self.ID).Scan(&turn); err != nil {
				return err
			}
		}
		id, anew, err := askAgain(tx, self.ID, origin, turn, args.Question, options, args.Confirm, answerable, args.Again || run.check, now)
		switch {
		case err != nil:
			return err
		case anew:
			return sent(id)
		case id != "":
			return has(id)
		}
		if !answerable {
			return api.Errorf("%s", texts.CallUserOptions)
		}
		if options == "" && !args.Confirm && !run.noOptions {
			run.noOptions = true
			return api.Errorf("%s", texts.CallUserNoOptions)
		}
		id, asked, err := optional(tx.QueryRow("SELECT id FROM user_events WHERE asked=1 AND turn_id=? AND device=?", turn, origin))
		if err != nil {
			return err
		}
		if !asked {
			id = "ask:" + uuid.NewString()
			to := targetOf(origin)
			if _, err := tx.Exec(`INSERT INTO user_events(id,session_id,type,turn_id,text,options,confirm,at,due,device,for_main,asked) VALUES(?,?,?,?,?,?,?,?,?,?,?,1)`,
				id, self.ID, questionEvent, turn, args.Question, options, args.Confirm, now.UnixMilli(), now.UnixMilli(), to.device, to.main); err != nil {
				return err
			}
			return sent(id)
		}
		// One event for one matter: until the user answers, a question that has not rung takes the new words.
		n, err := store.Affected(tx.Exec("UPDATE user_events SET text=?,options=?,confirm=? WHERE id=? AND rung=0 AND in_call=0", args.Question, options, args.Confirm, id))
		if err != nil {
			return err
		}
		if n == 0 {
			return has(id)
		}
		return sent(id)
	})
	if err != nil {
		return nil, err
	}
	a.notifyEvents()
	return receipt, nil
}

// sentNote says that the question is on its way, and what keeps it from the user now (mu held).
func (a *Agents) sentNote(tx *sql.Tx, id string) (string, error) {
	at, err := deviceOf(tx, id)
	texts := a.o.Contract.Hook.Texts
	note := texts.CallUserSent
	if len(a.events.devices) == 0 || at != "" && a.events.devices[at] == nil {
		note += " " + texts.CallNoPhone
	} else if a.events.dnd(at) {
		note += " " + texts.CallDnd
	}
	return note, err
}

// askAgain puts a question to the user again under the same event, when the session has one that is not
// settled: the one with these words, or with again the last. It comes anew when the user has said something
// since. Its options or confirm stay unless the session gives something else. The same words about the work of
// another phone are another question. id is "" when there is none to ask again.
func askAgain(tx *sql.Tx, session, origin, turn, text, options string, confirm, given, again bool, now time.Time) (id string, anew bool, err error) {
	var asked int
	err = tx.QueryRow(`SELECT id,asked FROM user_events WHERE session_id=?1 AND asked BETWEEN 1 AND 3 AND (?2 OR text=?3 AND device=?4)
		ORDER BY text=?3 DESC, asked>1 DESC, device=?4 DESC, at DESC, rowid DESC LIMIT 1`, session, again, text, origin).Scan(&id, &asked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err := tx.Exec("UPDATE user_events SET text=?1,turn_id=?2,options=CASE WHEN ?3 THEN ?4 ELSE options END,confirm=CASE WHEN ?3 THEN ?5 ELSE confirm END WHERE id=?6",
		text, turn, given, options, confirm, id); err != nil || asked == 1 {
		return id, false, err
	}
	_, err = tx.Exec("UPDATE user_events SET asked=1,gone='',at=MAX(?1,at+1),due=?1,seen=0,rung=0,state='',state_at=0,told='' WHERE id=?2", now.UnixMilli(), id)
	return id, true, err
}

// settleQuestions: the session stops. What the user said after a question can have been an answer or only
// something about it, which the session knows: it is asked once. A question it does not ask again then is
// settled (mu held).
func (a *Agents) settleQuestions(id string) {
	now := a.o.Clock.Now()
	a.logErr("questions to the user", a.storage.tx(func(tx *sql.Tx) error {
		var pending bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM agent_notices WHERE "+pendingCheck+")", id).Scan(&pending); err != nil || pending {
			return err
		}
		if _, err := tx.Exec("UPDATE user_events SET asked=4 WHERE session_id=? AND asked=3", id); err != nil {
			return err
		}
		rows, err := tx.Query("SELECT text FROM user_events WHERE session_id=? AND asked=2 ORDER BY at,rowid", id)
		questions, err := store.Append(nil, rows, err, store.ScanString)
		if err != nil || len(questions) == 0 {
			return err
		}
		a.storage.logCall(id, "the session is asked whether what the user said settles its question")
		if _, err := tx.Exec("UPDATE user_events SET asked=3 WHERE session_id=? AND asked=2", id); err != nil {
			return err
		}
		return a.storage.addNotice(tx, id, fmt.Sprintf(a.o.Contract.Hook.Texts.CallUndecided, strings.Join(questions, "\n")), api.NoticeData{Type: api.NoticeQuestion}, now)
	}))
}

// pendingCheck selects what settleQuestions asks a session and it has not been shown.
const pendingCheck = "session_id=? AND notified_at IS NULL AND json_extract(data,'$.type')='" + api.NoticeQuestion + "'"

// openQuestion: the session waits for an answer of the user about the work of origin, or has still to say whether
// it got one.
func openQuestion(tx *sql.Tx, session, origin string) (bool, error) {
	devices, err := devicesOf(tx, origin, "SELECT device FROM user_events WHERE asked BETWEEN 1 AND 3 AND session_id=?", session)
	return len(devices) > 0, err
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
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM user_events WHERE asked=1 AND turn_id=?)", turn).Scan(&asked)
	return asked, err
}

// logCall logs what becomes of an event, the line, or the requested call of a session.
func (a *conversationStore) logCall(id, why string, args ...any) {
	a.logger.Printf("agents: event %s: %s", id, fmt.Sprintf(why, args...))
}

// userSpoke: the user said something to the session. Its questions and results need the user no more.
// On the phone answers can name the one they answered, which settles it; the others go on waiting.
// Without that a question may still be open: settleQuestions asks the session when it stops (mu held).
func (a *Agents) userSpoke(id, answers string) {
	a.quotaOver(id, goneAnswered)
	a.logErr("answered events", a.storage.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE call_done SET done=0 WHERE session_id=?", id); err != nil {
			return err
		}
		for _, pending := range []string{pendingCheck, pendingResult} {
			if _, err := tx.Exec("DELETE FROM agent_notices WHERE "+pending, id); err != nil {
				return err
			}
		}
		const named = "session_id=?1 AND (?2='' OR id=?2 OR turn_id=?2)"
		if _, err := tx.Exec(`UPDATE user_events SET asked=CASE WHEN ?2='' THEN 2 ELSE 4 END,
			gone=CASE WHEN ?2='' THEN '`+goneTakenBack+`' ELSE '`+goneAnswered+`' END WHERE asked BETWEEN 1 AND 3 AND `+named, id, answers); err != nil {
			return err
		}
		// The result of a task that was blocked is still to come under the same ID. One that has ended stays unread.
		_, err := tx.Exec("UPDATE user_events SET gone=? WHERE gone='' AND held=0 AND (type IN (?,?) OR type=? AND status='blocked') AND session_id=? AND (?='' OR id=? OR turn_id=?)",
			goneAnswered, workDoneEvent, exitedEvent, taskEvent, id, answers, answers, answers)
		return err
	}))
	a.notifyEvents()
}

// dropRequest: the user stopped the work, and with it the call they wanted at its end (mu held).
func (a *Agents) dropRequest(id, why string) {
	n, err := store.Affected(a.storage.db().ExecContext(bg, "DELETE FROM call_done WHERE session_id=?", id))
	a.logErr("call request", err)
	if n == 0 {
		return
	}
	a.storage.logCall(id, "request taken back: %s", why)
	_, err = a.storage.db().ExecContext(bg, "DELETE FROM user_events WHERE session_id=? AND held!=0", id)
	a.logErr("call request", err)
	a.notifyEvents()
}

// dropQuestions: the user threw the conversation away, and its questions with it (mu held).
func (a *Agents) dropQuestions(id string) {
	_, err := a.storage.db().ExecContext(bg, "UPDATE user_events SET asked=4,gone=? WHERE session_id=? AND asked BETWEEN 1 AND 3", goneTakenBack, id)
	a.logErr("questions of a cleared conversation", err)
	a.notifyEvents()
}

func exitCall(id string) string { return "exit:" + id }

// requestExited: a session that owes a call has ended. The user is told unless it soon comes back,
// as one does that is opened again. A lost connection does not come here (mu held).
func (a *Agents) requestExited(id string) {
	now := a.o.Clock.Now()
	a.logErr("call of an ended session", a.storage.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query("SELECT device FROM call_done WHERE session_id=? ORDER BY at,rowid", id)
		r := callRequests{session: id}
		if r.devices, err = store.Append(r.devices, rows, err, store.ScanString); err != nil || len(r.devices) == 0 {
			return err
		}
		var replaced bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM stalls WHERE session_id=? AND state='replacing')", id).Scan(&replaced); err != nil || replaced {
			return err
		}
		a.storage.logCall(id, "the session ended before its result: told in %v unless it comes back", callNextTurn)
		return a.storage.requestedCall(tx, r, exitedEvent, exitCall(id), "", "", "", a.o.Contract.Hook.Texts.CallSessionExited, callGoesOn, now, now.Add(callNextTurn))
	}))
	a.notifyEvents()
}

// requestBack: the session that had ended goes on (mu held).
func (a *Agents) requestBack(id string) {
	n, err := store.Affected(a.storage.db().ExecContext(bg, "DELETE FROM user_events WHERE session_id=? AND type=? AND held!=0", id, exitedEvent))
	a.logErr("call of an ended session", err)
	if n > 0 {
		a.storage.logCall(id, "the session is back: the request stays")
		a.notifyEvents()
	}
}

// A call the user asked for waits this long for the session to go on after it has more to handle.
const callNextTurn = time.Minute

// How the end of requested work is held back (user_events.held).
const (
	callRings = iota
	callStillRunning
	callGoesOn
)

// callRequests are the requests of the user to be called at the end of the session's work that came from one place:
// the devices they are kept under, and when the first was made.
type callRequests struct {
	session     string
	devices     []string
	since       int64
	done, asked bool
}

func callRequest(tx *sql.Tx, session, origin string) (callRequests, error) {
	devices, err := devicesOf(tx, origin, "SELECT device FROM call_done WHERE session_id=? ORDER BY at,rowid", session)
	if err != nil {
		return callRequests{}, err
	}
	return requestsOf(tx, session, devices)
}

func requestsOf(tx *sql.Tx, session string, devices []string) (callRequests, error) {
	r := callRequests{session: session, devices: devices, done: true, asked: true}
	for _, device := range devices {
		var at int64
		var done, asked bool
		if err := tx.QueryRow("SELECT at,done,asked FROM call_done WHERE session_id=? AND device=?", session, device).Scan(&at, &done, &asked); err != nil {
			return r, err
		}
		if r.since == 0 || at < r.since {
			r.since = at
		}
		r.done, r.asked = r.done && done, r.asked && asked
	}
	return r, nil
}

// leftRequests are the requests from elsewhere than r with nothing open that would bring a turn of their own, such as
// when the user answered the question of one phone on another: that work has ended here.
func leftRequests(tx *sql.Tx, r callRequests, now time.Time) ([]string, error) {
	rows, err := tx.Query(`SELECT device FROM call_done d WHERE session_id=?1
		AND NOT EXISTS(SELECT 1 FROM user_events e WHERE e.session_id=?1 AND e.device=d.device AND (held!=0 OR asked BETWEEN 1 AND 3)) ORDER BY at,rowid`, r.session)
	all, err := store.Append(nil, rows, err, store.ScanString)
	if err != nil {
		return nil, err
	}
	var left []string
	for _, device := range all {
		if slices.Contains(r.devices, device) {
			continue
		}
		open, _, err := openTasks(tx, r.session, device, 0, now)
		if err != nil {
			return nil, err
		}
		if open == 0 {
			left = append(left, device)
		}
	}
	return left, nil
}

// each runs a statement for each request, with the session and the device.
func (r callRequests) each(tx *sql.Tx, query string) error {
	for _, device := range r.devices {
		if _, err := tx.Exec(query, r.session, device); err != nil {
			return err
		}
	}
	return nil
}

// openTasks lists the unfinished tasks the session gave out in the work of origin, with those from before since or blocked, whose
// report does not by itself bring the session to an end, as doubtful.
func openTasks(tx *sql.Tx, session, origin string, since int64, now time.Time) (open int, doubtful []string, err error) {
	primary, err := primaryPhone(tx)
	if err != nil {
		return 0, nil, err
	}
	rows, err := tx.Query(`SELECT t.id, d.status='blocked' OR ROUND(unixepoch(t.created_at,'subsec')*1000)<?1,
		COALESCE((SELECT device FROM call_work WHERE task_id=t.id),'')
		FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.owner_id=?2 AND t.status IN ('pending','running') AND d.status IN ('assigned','accepted','blocked')
		AND COALESCE(`+taskdispatch.Deadline+`>?3,1) ORDER BY d.seq`, since, session, now.UnixMilli())
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, device string
		var doubt bool
		if err := rows.Scan(&id, &doubt, &device); err != nil {
			return 0, nil, err
		}
		if !samePlace(primary, device, origin) {
			continue
		}
		open++
		if doubt {
			doubtful = append(doubtful, "task "+id)
		}
	}
	return open, doubtful, rows.Err()
}

// stoppedWork tells the user who asked for a call once the session's work is done (mu held). That the
// session has stopped is enough: no model of the phone judges it. It is not the end when the session
// waits for an answer of the user, waits for the tasks it gave out, goes on with what has arrived,
// left something running in the background, or ran out of quota. Whether what goes on belongs to the
// work only the session knows: it is asked once, and answers with call_user done. Only the requests for the work
// that the turn was about are looked at, and those of other phones that nothing else would end: what another phone
// wants a call for ends with a turn of its own.
func (a *Agents) stoppedWork(t *endedTurn, background []any, known, goesOn, quota bool) {
	if slices.Equal(t.Sources, []string{"meeting"}) {
		return
	}
	now := a.o.Clock.Now()
	changed, notice := false, ""
	a.logErr("call at the end of work", a.storage.tx(func(tx *sql.Tx) error {
		origin, err := originOf(tx, t.Session)
		if err != nil {
			return err
		}
		r, err := callRequest(tx, t.Session, origin)
		if err != nil {
			return err
		}
		if !goesOn && !quota && t.Outcome != turnFailed {
			left, err := leftRequests(tx, r, now)
			if err != nil {
				return err
			}
			if r, err = requestsOf(tx, t.Session, slices.Concat(r.devices, left)); err != nil {
				return err
			}
		}
		if len(r.devices) == 0 {
			return nil
		}
		wait := func(why string) { a.storage.logCall(t.Session, "turn %s is not the end of the work: %s", t.ID, why) }
		asked, err := askedIn(tx, t.ID)
		if err == nil && !asked && t.Outcome != turnFailed {
			asked, err = openQuestion(tx, t.Session, origin)
		}
		if err != nil || asked {
			if asked {
				wait("the user has still to answer its question")
			}
			return err
		}
		if quota {
			wait("the quota is used up")
			return nil
		}
		open, goOn, err := openTasks(tx, t.Session, origin, r.since, now)
		if err != nil {
			return err
		}
		reason, held, due := "completed", callRings, now
		if t.Outcome == turnFailed {
			reason = "failed"
		}
		running := a.stillRuns(t.Session, background, known, r.since)
		switch {
		case goesOn:
			wait("it goes on with new input")
			held, due = callGoesOn, now.Add(callNextTurn)
		case r.done || reason == "failed":
		case open > 0:
			wait("tasks it gave out are open")
		case len(running) > 0:
			wait("something it started still runs")
			held = callStillRunning
		}
		if !goesOn && !r.done && reason != "failed" && (open > 0 || len(running) > 0) {
			goOn = append(goOn, running...)
			if !r.asked && len(goOn) > 0 {
				notice = fmt.Sprintf(a.o.Contract.Hook.Texts.CallWaitsFor, strings.Join(goOn, "\n"))
				if err := a.storage.addNotice(tx, t.Session, notice, api.NoticeData{Type: api.NoticeStall}, now); err != nil {
					return err
				}
				if err := r.each(tx, "UPDATE call_done SET asked=1 WHERE session_id=? AND device=?"); err != nil {
					return err
				}
			}
			if open > 0 {
				return nil
			}
		}
		changed = true
		if held == callRings {
			a.storage.logCall(t.Session, "turn %s: the work the user wants a call for has %s", t.ID, reason)
		}
		return a.storage.requestedCall(tx, r, workDoneEvent, "turn:"+t.ID, "", t.ID, reason, t.Text, held, now, due)
	}))
	if notice != "" {
		a.waiters.wake(t.Session)
	}
	if changed {
		a.notifyEvents()
	}
}

// requestedCall keeps the end of the work the user wanted a call for, in place of one held back for the session: an
// event for each phone whose work it was.
func (a *conversationStore) requestedCall(tx *sql.Tx, r callRequests, kind, key, task, turn, status, text string, held int, now, due time.Time) error {
	if strings.TrimSpace(text) == "" {
		text = a.hook.Texts.CallDoneNoText
	}
	if err := r.each(tx, "DELETE FROM user_events WHERE held!=0 AND session_id=? AND device=?"); err != nil {
		return err
	}
	origins, err := callTargets(tx, r.devices)
	if err != nil {
		return err
	}
	if held == callRings {
		if err := r.each(tx, "DELETE FROM call_done WHERE session_id=? AND device=?"); err != nil {
			return err
		}
	}
	for i, origin := range origins {
		id := key
		if i > 0 {
			id += "@" + origin
		}
		to := targetOf(origin)
		if _, err := tx.Exec(`INSERT INTO user_events(id,session_id,type,task_id,turn_id,status,text,at,due,held,device,for_main) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET type=excluded.type,task_id=excluded.task_id,status=excluded.status,text=excluded.text,at=MAX(excluded.at,user_events.at+1),
			due=excluded.due,held=excluded.held,device=excluded.device,for_main=excluded.for_main,seen=0,rung=0,state='',state_at=0,told='',gone='' WHERE user_events.in_call=0`,
			id, r.session, kind, task, turn, status, text, now.UnixMilli(), due.UnixMilli(), held, to.device, to.main); err != nil {
			return err
		}
	}
	return nil
}

// stillRuns lists what the session started since then and goes on in the background. Claude Code lists it
// with each Stop (known); of a Codex session the daemon names the commands. One that had run longer
// than a command may before the user asked for the call, such as a development server, is not what the
// work waits for; a younger one can be the work itself.
func (a *Agents) stillRuns(id string, background []any, known bool, since int64) []string {
	since -= int64(a.o.Contract.Hook.Timing.CallRunningMs)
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
// stop is the end; for Codex the last stop was it.
func (a *Agents) commandsEnded(id string) {
	n, err := store.Affected(a.storage.db().ExecContext(bg, "UPDATE user_events SET held=?,due=? WHERE held=? AND session_id=?",
		callGoesOn, a.o.Clock.Now().Add(callNextTurn).UnixMilli(), callStillRunning, id))
	a.logErr("call at the end of work", err)
	if n > 0 {
		a.notifyEvents()
	}
}

// releaseHeld lets the end of the work go to the user when the session did not go on. A working session's
// next stop decides instead, also when its connection was lost or the host has started anew: it comes
// back, or its end is reported (exitCall).
func (a *Agents) releaseHeld(tx *sql.Tx, now int64) error {
	rows, err := tx.Query(`SELECT id,session_id,type,device FROM user_events WHERE held=? AND due<=?
		AND (type='exited' OR session_id NOT IN (
			SELECT id FROM session_states WHERE status='working' OR stale_from='working' OR NOT has_runtime))`, callGoesOn, now)
	type heldCall struct{ id, session, kind, device string }
	due, err := store.Append([]heldCall{}, rows, err, func(rows *sql.Rows) (heldCall, error) {
		var c heldCall
		return c, rows.Scan(&c.id, &c.session, &c.kind, &c.device)
	})
	if err != nil {
		return err
	}
	for _, c := range due {
		if open, err := openQuestion(tx, c.session, c.device); err != nil {
			return err
		} else if open && c.kind != exitedEvent {
			a.storage.logCall(c.id, "not the end of the work: the user has still to answer a question of the session")
			if _, err := tx.Exec("DELETE FROM user_events WHERE id=?", c.id); err != nil {
				return err
			}
			continue
		}
		a.storage.logCall(c.id, "goes to the user: the session did not go on")
		if r, err := callRequest(tx, c.session, c.device); err != nil {
			return err
		} else if err := r.each(tx, "DELETE FROM call_done WHERE session_id=? AND device=?"); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE user_events SET held=0,due=? WHERE id=?", now, c.id); err != nil {
			return err
		}
	}
	return nil
}
