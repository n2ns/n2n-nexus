package agents

import (
	"cmp"
	"database/sql"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

// Stalled sessions. The host rings the user only when it needs them: an
// approval that waits, used up quota, or no response to a poke and to what the
// session monitor can do by itself. A command that runs too long is the other
// case: the user says whether to stop it. Every evaluation runs on the pulse of
// the session monitor, which also carries out the actions on the session's
// machine and reports their results with its next request. All under Agents.mu.

// How far the host got with a session that does not respond.
const (
	stallQuiet = iota
	stallPoked
	stallRescued
	stallReopened
	stallReported
)

const (
	stallCommandKind = "command"
	stallSilentKind  = "no_response"
)

type stallState struct {
	sessions map[string]*stallSession
	watches  map[*api.Watch]bool
}

// stallSession is what the host remembers of one session between events.
type stallSession struct {
	active time.Time // the last event of the session
	step   int
	stepAt time.Time // when the step was taken, zero while its poke is not delivered
	notice int64     // the notice that pokes an idle session
	// poked is the assignment an idle session was already asked about: once is enough.
	poked    string
	quota    string // the call about used up quota
	approval map[string]bool
	commands map[string]*stallCommand
	// awaiting is since when a Codex session waits for an approval or an answer in its window.
	awaiting time.Time
	// interrupted: the user stopped the turn at the computer, which Claude Code reports by no hook.
	interrupted bool
	// tried is what the host did about the silence: poke, interrupt, reopen.
	tried []string
	// can is what the session monitor can do for this session.
	can     stallCan
	actions []map[string]any
}

type stallCommand struct {
	text, agent, terminal string
	since                 time.Time
	// background: its call has returned and the command goes on; only the monitor sees it end.
	background bool
}

type stallCan struct {
	Rescue, Reopen, Stop, Replace, Terminals bool
	// Clients are the AI programs of that computer that can replace a session.
	Clients []string
}

func (a *Agents) stallOf(id string) *stallSession {
	if a.stalls.sessions == nil {
		a.stalls.sessions = map[string]*stallSession{}
	}
	s := a.stalls.sessions[id]
	if s == nil {
		s = &stallSession{active: a.o.Clock.Now(), approval: map[string]bool{}, commands: map[string]*stallCommand{}}
		a.stalls.sessions[id] = s
	}
	return s
}

// runsCommand: a running command keeps a session online however long it is silent.
func (a *Agents) runsCommand(id string) bool {
	s := a.stalls.sessions[id]
	return s != nil && len(s.commands) > 0
}

// stallEvent notes what a hook event says about its session (mu held).
func (a *Agents) stallEvent(client string, input map[string]any) {
	session, _ := input["session_id"].(string)
	event, _ := input["hook_event_name"].(string)
	if session == "" || event == a.o.Contract.Hook.BackgroundWaitEvent || event == a.o.Contract.Hook.WakeResultEvent {
		return
	}
	id := sessionKey(client, session)
	if event == "SessionEnd" {
		return // endSession
	}
	s := a.stallOf(id)
	now := a.o.Clock.Now()
	agent, _ := input["agent_id"].(string)
	call, _ := input["tool_use_id"].(string)
	clearCommands := func() {
		maps.DeleteFunc(s.commands, func(_ string, c *stallCommand) bool { return c.terminal == "" && !c.background && c.agent == agent })
	}
	responded := false
	switch event {
	case "SessionStart":
		if input["source"] != "compact" {
			clear(s.commands)
		}
	case "Interrupt":
		// It ends the turn of every sub-agent too.
		maps.DeleteFunc(s.commands, func(_ string, c *stallCommand) bool { return c.terminal == "" && !c.background })
		// Before the host has interrupted anything, it was the user at the computer.
		if s.step == stallPoked {
			s.step, s.notice, s.stepAt, s.actions = stallQuiet, 0, time.Time{}, nil
		}
	case "UserPromptSubmit":
		clearCommands()
		// A prompt without the user's words is a wake or the host's own poke.
		text, _ := input["user_prompt"].(string)
		responded = text != ""
	case "PreToolUse":
		if text, _ := input["command"].(string); text != "" && call != "" {
			s.commands[call] = &stallCommand{text: text, agent: agent, since: now}
		}
		responded = true
	case "PostToolUse", "PostToolUseFailure":
		if background, _ := input["background"].(bool); background && s.commands[call] != nil {
			s.commands[call].background = true
		} else {
			delete(s.commands, call)
		}
		responded = true
	case "PostToolBatch", "Stop":
		clearCommands()
		responded = true
	case "PermissionRequest":
		responded = true
	case "StopFailure":
		clearCommands()
		if kind, _ := input["error"].(string); agent == "" && (kind == "rate_limit" || kind == "billing_error") && s.quota == "" {
			s.quota = "stall:" + id + ":quota:" + uuid.NewString()
			a.stallCall("blocked", s.quota, id, a.o.Contract.Hook.Texts.StallQuotaCall, now)
		}
	}
	s.active = now
	if responded {
		s.step, s.notice, s.stepAt = stallQuiet, 0, time.Time{}
		s.actions, s.tried = nil, nil
		a.withdrawCall(s.quota)
		s.quota = ""
		a.dropStalls("session_id = ? AND kind = ? AND state != 'replacing'", id, stallSilentKind)
	}
	a.dropEndedCommands(id, s)
}

// stallEnded: the session went offline. A reopen goes through here, so how far the host got stays.
func (a *Agents) stallEnded(id string) {
	s := a.stalls.sessions[id]
	if s == nil {
		return
	}
	clear(s.commands)
	for key := range s.approval {
		a.withdrawCall(key)
	}
	clear(s.approval)
	a.dropStalls("session_id = ? AND state != 'replacing'", id)
}

// stallCall queues the call ("blocked") or banner about a stalled session; %s in text is its name.
func (a *Agents) stallCall(reason, key, id, text string, now time.Time, args ...any) {
	s, err := getSession(a.storage.db(), id)
	if err != nil || s == nil {
		a.logErr("stall call", err)
		return
	}
	text = fmt.Sprintf(text, append([]any{cmp.Or(s.Title, s.Name)}, args...)...)
	a.logErr("stall call", a.storage.tx(func(tx *sql.Tx) error {
		state := "queued"
		if reason == "banner" {
			state = "banner"
		}
		a.storage.logCall(key, "%s for %s", state, id)
		return enqueueResult(tx, key, id, "", "", reason, text, now, now, state)
	}))
	a.notifyCalls()
}

// withdrawCall takes back a call that the user has not answered.
func (a *Agents) withdrawCall(key string) {
	if key == "" {
		return
	}
	n, err := store.Affected(a.storage.db().ExecContext(bg, "DELETE FROM call_items WHERE id = ? AND (state IN ('waiting','queued','banner') OR "+unanswered+")", key))
	a.logErr("stall call", err)
	if n > 0 {
		a.storage.logCall(key, "taken back: it is over")
		a.notifyCalls()
	}
}

// stallItem is a stalled session as the phone gets it (watchStalls in contract/errors.json).
type stallItem struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	State    string `json:"state"`
	Session  string `json:"session"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Computer string `json:"computer"`
	Client   string `json:"client"`
	Cwd      string `json:"cwd"`
	Command  string `json:"command,omitempty"`
	Since    string `json:"since"`
	// Work is what the session was doing, Tried what the host did about its silence.
	Work    string   `json:"work,omitempty"`
	Tried   []string `json:"tried,omitempty"`
	Actions []string `json:"actions"`
	// Clients: what "replace" may start, the kind of the session first.
	Clients []string `json:"clients,omitempty"`
	Error   string   `json:"error,omitempty"`

	commandID string
	since     int64
}

func (a *Agents) stallItems(cond string, args ...any) ([]stallItem, error) {
	rows, err := a.storage.db().QueryContext(bg, `SELECT t.id, t.kind, t.state, t.session_id, s.name, s.title, s.hostname, s.client, s.cwd,
		t.command, t.command_id, t.since, t.error, t.work, t.tried FROM stalls t JOIN agent_sessions s ON s.id = t.session_id WHERE `+cond+` ORDER BY t.since, t.rowid`, args...)
	return store.Append([]stallItem{}, rows, err, func(rows *sql.Rows) (stallItem, error) {
		var i stallItem
		var tried string
		err := rows.Scan(&i.ID, &i.Kind, &i.State, &i.Session, &i.Name, &i.Title, &i.Computer, &i.Client, &i.Cwd, &i.Command, &i.commandID, &i.since, &i.Error, &i.Work, &tried)
		i.Tried = strings.FieldsFunc(tried, func(r rune) bool { return r == ',' })
		i.Since = callTime(i.since)
		i.Actions = []string{}
		var can stallCan
		if s := a.stalls.sessions[i.Session]; s != nil {
			can = s.can
		}
		switch {
		case i.Kind == stallCommandKind && (i.State == "open" || i.State == "waiting"):
			if i.State == "open" {
				i.Actions = append(i.Actions, "wait")
			}
			if can.Stop {
				i.Actions = append(i.Actions, "stop")
			}
		case i.Kind == stallSilentKind && i.State == "open":
			if can.Replace {
				i.Actions = append(i.Actions, "replace")
				if slices.Contains(can.Clients, i.Client) {
					i.Clients = append(i.Clients, i.Client)
				}
				for _, client := range can.Clients {
					if client != i.Client {
						i.Clients = append(i.Clients, client)
					}
				}
			}
			i.Actions = append(i.Actions, "leave")
		}
		return i, err
	})
}

func (a *Agents) watchStalls(w *api.Watch) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	items, err := a.stallItems("1")
	if err != nil {
		return nil, err
	}
	w.Snapshot(map[string]any{"stalls": items})
	if a.stalls.watches == nil {
		a.stalls.watches = map[*api.Watch]bool{}
	}
	a.stalls.watches[w] = true
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.stalls.watches, w)
	}, nil
}

func (a *Agents) publishStalls(upsert []stallItem, removed []string) {
	for w := range a.stalls.watches {
		w.Delta(map[string]any{"upsert": upsert, "removed": removed})
	}
}

func (a *Agents) publishStall(id string) {
	items, err := a.stallItems("t.id = ?", id)
	a.logErr("stall", err)
	if len(items) > 0 {
		a.publishStalls(items, []string{})
	}
}

// dropStalls removes the rows that match, with their calls.
func (a *Agents) dropStalls(cond string, args ...any) {
	rows, err := a.storage.db().QueryContext(bg, "SELECT id FROM stalls WHERE "+cond, args...)
	ids, err := store.Append([]string{}, rows, err, store.ScanString)
	if err == nil && len(ids) > 0 {
		_, err = a.storage.db().ExecContext(bg, "DELETE FROM stalls WHERE "+cond, args...)
	}
	a.logErr("stall", err)
	if err != nil || len(ids) == 0 {
		return
	}
	for _, id := range ids {
		a.withdrawCall("stall:" + id)
	}
	a.publishStalls([]stallItem{}, ids)
}

// dropEndedCommands removes the items of the commands that run no more.
func (a *Agents) dropEndedCommands(id string, s *stallSession) {
	items, err := a.stallItems("t.session_id = ? AND t.kind = ?", id, stallCommandKind)
	a.logErr("stall", err)
	for _, i := range items {
		// A stop under way ends with the result of the monitor.
		if s.commands[i.commandID] == nil && i.State != "stopping" {
			a.dropStalls("id = ?", i.ID)
		}
	}
}

func (a *Agents) addStall(id, kind, reason string, command, commandID string, since time.Time, text string, args ...any) {
	stall := uuid.NewString()
	var tried []string
	if kind == stallSilentKind {
		tried = a.stallOf(id).tried
	}
	work, err := a.stallWork(id)
	a.logErr("stall", err)
	if _, err := a.storage.db().ExecContext(bg, "INSERT INTO stalls (id, session_id, kind, state, command, command_id, since, work, tried) VALUES (?, ?, ?, 'open', ?, ?, ?, ?, ?)",
		stall, id, kind, command, commandID, since.UnixMilli(), work, strings.Join(tried, ",")); err != nil {
		a.logErr("stall", err)
		return
	}
	a.publishStall(stall)
	a.stallCall(reason, "stall:"+stall, id, text, a.o.Clock.Now(), args...)
}

// stallWork is what the session was doing: its accepted task, else the user's last words to it.
func (a *Agents) stallWork(id string) (string, error) {
	var work string
	err := a.storage.db().QueryRowContext(bg, `SELECT COALESCE(
		(SELECT d.brief FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
			WHERE d.assignee_id = ?1 AND d.status IN ('accepted','blocked') AND t.status IN ('pending','running') ORDER BY d.seq DESC LIMIT 1),
		(SELECT json_extract(payload,'$.prompt.text') FROM chat_events
			WHERE session_id = ?1 AND json_extract(payload,'$.prompt.text') IS NOT NULL ORDER BY seq DESC LIMIT 1), '')`, id).Scan(&work)
	if r := []rune(work); len(r) > 1000 {
		work = string(r[:1000])
	}
	return work, err
}

// answerStall takes what the user chose on the phone (answerStall in contract/errors.json).
func (a *Agents) answerStall(phone bool, stall, action, client string) (int, any) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	refuse := func(status int, text string) (int, any) {
		return status, map[string]any{"ok": false, "error": text}
	}
	items, err := a.stallItems("t.id = ?", stall)
	if err != nil {
		a.logErr("stall", err)
		return refuse(500, "The host could not read the item")
	}
	if len(items) == 0 {
		return refuse(410, "This item is answered, over or unknown")
	}
	i := items[0]
	if !slices.Contains(i.Actions, action) {
		return refuse(400, "This item does not take that answer")
	}
	if client != "" && (action != "replace" || !slices.Contains(i.Clients, client)) {
		return refuse(400, "This item cannot be taken over by that client")
	}
	if phone {
		a.usedPhone()
	}
	s := a.stallOf(i.Session)
	state := ""
	switch action {
	case "wait":
		state = "waiting"
		a.withdrawCall("stall:" + i.ID)
	case "leave":
		a.dropStalls("id = ?", i.ID)
	case "stop":
		c := s.commands[i.commandID]
		if c == nil {
			a.dropStalls("id = ?", i.ID)
			return refuse(410, "The command has ended")
		}
		state = "stopping"
		s.actions = append(s.actions, map[string]any{"id": i.ID, "type": "stop", "command": c.text, "terminal": c.terminal, "turnId": a.stallTurn(i.Session),
			"text": fmt.Sprintf(a.o.Contract.Hook.Texts.StallStopped, c.text, int(a.o.Clock.Now().Sub(c.since).Minutes()))})
		a.withdrawCall("stall:" + i.ID)
	case "replace":
		action, err := a.replacement(i)
		if err == nil {
			action["client"] = cmp.Or(client, i.Client)
		}
		if err != nil {
			a.logErr("stall replace", err)
			return refuse(500, "The host could not prepare the replacement")
		}
		// Nothing the old one asked for may be allowed any more.
		a.approvals.dropApprovals(i.Session)
		state = "replacing"
		s.actions = append(s.actions, action)
		a.withdrawCall("stall:" + i.ID)
	}
	if state != "" {
		_, err := a.storage.db().ExecContext(bg, "UPDATE stalls SET state = ?, error = '' WHERE id = ?", state, i.ID)
		a.logErr("stall", err)
		a.publishStall(i.ID)
	}
	return 200, map[string]any{"ok": true}
}

// stallTurn is the running turn of a Codex session, as its hooks name it.
func (a *Agents) stallTurn(id string) string { return strings.TrimSuffix(a.prompts[id], " ended") }

// owedTask is the current dispatch of a task the session accepted and owes a
// report for, while it waits for no task of its own; "" when there is none.
func (a *Agents) owedTask(id string, now time.Time) (string, error) {
	var dispatch string
	err := a.storage.db().QueryRowContext(bg, `SELECT d.id FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.assignee_id = ?1 AND d.status = 'accepted' AND t.status IN ('pending','running') AND COALESCE(`+taskdispatch.Deadline+` > ?2, 1)
		AND NOT EXISTS (SELECT 1 FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
			WHERE d.owner_id = ?1 AND d.status IN ('assigned','accepted') AND t.status IN ('pending','running'))
		LIMIT 1`, id, now.UnixMilli()).Scan(&dispatch)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return dispatch, err
}

// stallPulse evaluates a session on the pulse of its monitor and puts what the
// monitor has to do into out (mu held).
func (a *Agents) stallPulse(id string, input, out map[string]any) error {
	now := a.o.Clock.Now()
	s := a.stallOf(id)
	session, err := getSession(a.storage.db(), id)
	if err != nil || session == nil {
		return err
	}
	can, _ := input["can"].(map[string]any)
	flag := func(name string) bool { v, _ := can[name].(bool); return v }
	var clients []string
	list, _ := can["clients"].([]any)
	for _, raw := range list {
		if c, _ := raw.(string); slices.Contains(a.o.Contract.Hook.Clients, c) {
			clients = append(clients, c)
		}
	}
	s.can = stallCan{flag("rescue"), flag("reopen"), flag("stop"), flag("replace"), flag("terminals"), clients}
	interrupted, _ := input["interrupted"].(bool)
	if interrupted && !s.interrupted && s.step < stallRescued {
		a.dropRequest(id, "the user stopped the turn")
	}
	s.interrupted = interrupted
	ran := len(s.commands) > 0
	if list, ok := input["terminals"].([]any); ok {
		a.stallTerminals(s, list, now)
		if awaiting, _ := input["awaiting"].(bool); !awaiting {
			s.awaiting = time.Time{}
		} else if s.awaiting.IsZero() {
			s.awaiting = now
		}
	}
	if session.Status != "working" {
		s.awaiting = time.Time{}
	}
	ended, _ := input["ended"].([]any)
	for _, key := range ended {
		if key, ok := key.(string); ok {
			delete(s.commands, key)
		}
	}
	if ran && len(s.commands) == 0 {
		a.commandsEnded(id)
	}
	a.dropEndedCommands(id, s)
	if err := a.stallDecide(id, session, s, now); err != nil {
		return err
	}
	if len(s.actions) > 0 {
		out["actions"] = s.actions
		s.actions = nil
	}
	terminals := false
	var check []map[string]any
	for key, c := range s.commands {
		terminals = terminals || c.terminal != ""
		if c.background {
			check = append(check, map[string]any{"id": key, "command": c.text})
		}
	}
	if s.can.Terminals && (session.Status == "working" || terminals) {
		out["listTerminals"] = true
	}
	if check != nil {
		out["checkCommands"] = check
	}
	return nil
}

// stallTerminals replaces the commands of a Codex session, whose daemon names them.
func (a *Agents) stallTerminals(s *stallSession, list []any, now time.Time) {
	seen := map[string]bool{}
	for _, raw := range list {
		t, _ := raw.(map[string]any)
		process, _ := t["id"].(string)
		text, _ := t["command"].(string)
		if process == "" || text == "" {
			continue
		}
		key := "terminal:" + process
		seen[key] = true
		if s.commands[key] == nil {
			s.commands[key] = &stallCommand{text: text, terminal: process, since: now}
		}
	}
	maps.DeleteFunc(s.commands, func(key string, c *stallCommand) bool { return c.terminal != "" && !seen[key] })
}

// withdrawApprovals takes back the calls about approvals of the session that are answered or gone (mu held).
func (a *Agents) withdrawApprovals(id string) {
	s := a.stalls.sessions[id]
	if s == nil {
		return
	}
	for key := range s.approval {
		approval := strings.TrimPrefix(key, "stall:"+id+":approval:")
		if approval == "codex" && !s.awaiting.IsZero() || a.approvals.findApproval(approval) != nil {
			continue
		}
		a.withdrawCall(key)
		delete(s.approval, key)
	}
}

func (a *Agents) stallDecide(id string, session *session, s *stallSession, now time.Time) error {
	texts := a.o.Contract.Hook.Texts
	quiet := ms(a.o.Contract.Hook.Timing.StallQuietMs)
	// An approval that has waited this long needs the user.
	asked := map[string]bool{}
	for _, p := range a.approvals.asked {
		if p.Session != id {
			continue
		}
		key := "stall:" + id + ":approval:" + p.ID
		asked[key] = true
		if !s.approval[key] && now.Sub(p.asked) >= quiet {
			s.approval[key] = true
			a.stallCall("blocked", key, id, texts.StallApprovalCall, now)
		}
	}
	if !s.awaiting.IsZero() {
		key := "stall:" + id + ":approval:codex"
		asked[key] = true
		if !s.approval[key] && now.Sub(s.awaiting) >= quiet {
			s.approval[key] = true
			a.stallCall("blocked", key, id, texts.StallApprovalCall, now)
		}
	}
	a.withdrawApprovals(id)
	if len(asked) > 0 {
		s.active = now
		return nil
	}
	if len(s.commands) > 0 {
		limit := ms(a.o.Contract.Hook.Timing.StallCommandMs)
		for _, key := range slices.Sorted(maps.Keys(s.commands)) {
			c := s.commands[key]
			if now.Sub(c.since) < limit {
				continue
			}
			items, err := a.stallItems("t.session_id = ? AND t.command_id = ?", id, key)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				// A command that the turn waits for stops the session, and rings like one that does not respond. One
				// in the background, such as a development server, only tells.
				reason := "blocked"
				if c.background {
					reason = "banner"
				}
				a.addStall(id, stallCommandKind, reason, c.text, key, c.since, texts.StallCommandCall, int(now.Sub(c.since).Minutes()), c.text)
			}
		}
		// Only a command the turn waits for explains the silence.
		for _, c := range s.commands {
			if !c.background {
				s.active = now
				return nil
			}
		}
	}
	if s.step == stallReported || s.quota != "" || s.interrupted && s.step <= stallPoked {
		return nil
	}
	since := s.active
	switch s.step {
	case stallQuiet:
		if now.Sub(since) < quiet {
			return nil
		}
		if session.Status == "working" {
			// What is only queued for a session in a turn never reaches a step that hangs.
			if !s.can.Rescue {
				a.stallReport(id, s, now)
				return nil
			}
			a.stallAct(id, s, "say", texts.StallPoke, now)
			return nil
		}
		if session.Status == "offline" {
			return nil
		}
		dispatch, err := a.owedTask(id, now)
		if err != nil || dispatch == "" || dispatch == s.poked {
			return err
		}
		if err := a.storage.addNotice(a.storage.db(), id, texts.StallPoke, api.NoticeData{Type: api.NoticeStall}, now); err != nil {
			return err
		}
		if err := a.storage.db().QueryRowContext(bg, "SELECT MAX(id) FROM agent_notices WHERE session_id = ?", id).Scan(&s.notice); err != nil {
			return err
		}
		s.poked, s.step, s.stepAt = dispatch, stallPoked, time.Time{}
		s.tried = []string{"poke"}
		a.waiters.wake(id)
		return nil
	}
	if s.stepAt.IsZero() {
		// A message still queued does not count as unanswered.
		var delivered bool
		if s.notice == 0 {
			return nil // the monitor has not reported the action yet
		}
		if err := a.storage.db().QueryRowContext(bg, "SELECT notified_at IS NOT NULL FROM agent_notices WHERE id = ?", s.notice).Scan(&delivered); err != nil && err != sql.ErrNoRows {
			return err
		}
		if delivered {
			s.stepAt = now
		}
		return nil
	}
	if s.active.After(s.stepAt) {
		since = s.active
	} else {
		since = s.stepAt
	}
	if now.Sub(since) < quiet {
		return nil
	}
	switch {
	case s.step == stallPoked && s.can.Rescue:
		a.stallAct(id, s, "rescue", texts.StallRescue, now)
	case s.step == stallRescued && s.can.Reopen:
		a.stallAct(id, s, "reopen", texts.StallRescue, now)
	default:
		a.stallReport(id, s, now)
	}
	return nil
}

// stallAct asks the monitor to poke, interrupt or reopen the session; its result starts the next wait.
func (a *Agents) stallAct(id string, s *stallSession, kind, text string, now time.Time) {
	switch kind {
	case "say":
		s.step = stallPoked
	case "rescue":
		s.step = stallRescued
	case "reopen":
		s.step = stallReopened
	}
	s.tried = append(s.tried, map[string]string{"say": "poke", "rescue": "interrupt", "reopen": "reopen"}[kind])
	s.stepAt, s.notice = time.Time{}, 0
	s.actions = append(s.actions, map[string]any{"id": kind, "type": kind, "text": text, "turnId": a.stallTurn(id)})
}

func (a *Agents) stallReport(id string, s *stallSession, now time.Time) {
	s.step, s.notice = stallReported, 0
	a.addStall(id, stallSilentKind, "blocked", "", "", s.active, a.o.Contract.Hook.Texts.StallSilentCall)
}

// stallResults takes what the monitor reports about the actions it carried out (mu held).
func (a *Agents) stallResults(id string, input map[string]any) {
	results, _ := input["results"].([]any)
	for _, raw := range results {
		r, _ := raw.(map[string]any)
		action, _ := r["id"].(string)
		ok, _ := r["ok"].(bool)
		problem, _ := r["error"].(string)
		s := a.stallOf(id)
		now := a.o.Clock.Now()
		switch action {
		case "say", "rescue", "reopen":
			switch {
			case s.step == stallQuiet || s.step == stallReported:
			case ok:
				s.stepAt = now
			default:
				a.stallReport(id, s, now)
			}
		default:
			items, err := a.stallItems("t.id = ? AND t.session_id = ?", action, id)
			a.logErr("stall", err)
			if len(items) == 0 {
				continue
			}
			switch {
			case !ok:
				_, err := a.storage.db().ExecContext(bg, "UPDATE stalls SET state = 'open', error = ? WHERE id = ?", oneLine(problem), action)
				a.logErr("stall", err)
				a.publishStall(action)
			case items[0].Kind == stallCommandKind:
				i := items[0]
				delete(s.commands, i.commandID)
				a.dropStalls("id = ?", action)
				// A Codex session is told by the monitor, which can say it now.
				if !strings.HasPrefix(i.commandID, "terminal:") {
					text := fmt.Sprintf(a.o.Contract.Hook.Texts.StallStopped, i.Command, int(now.Sub(time.UnixMilli(i.since)).Minutes()))
					a.logErr("stall", a.storage.addNotice(a.storage.db(), id, text, api.NoticeData{Type: api.NoticeStall}, now))
				}
			default:
				// The replacement runs. Its item stays until it takes the handoff over.
			}
		}
	}
}

// replacement saves what the host knows of the stalled work as a handoff and
// returns the action that stops the old session and starts the new one.
func (a *Agents) replacement(i stallItem) (map[string]any, error) {
	old, err := getSession(a.storage.db(), i.Session)
	if err != nil || old == nil {
		return nil, cmp.Or(err, sql.ErrNoRows)
	}
	project, err := a.storage.projectOf(old.ID)
	if err != nil {
		return nil, err
	}
	project = cmp.Or(project, path.Base(strings.ReplaceAll(old.Cwd, "\\", "/")))
	var b strings.Builder
	name := cmp.Or(old.Title, old.Name)
	fmt.Fprintf(&b, "Written by the host: %s (%s) stopped responding and could not write this itself.\n\nDirectory: %s\nMachine: %s\n", name, old.ID, old.Cwd, old.Hostname)
	rows, err := a.storage.db().QueryContext(bg, `SELECT t.id || ': ' || d.brief FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.assignee_id = ? AND d.status IN ('assigned','accepted','blocked') AND t.status IN ('pending','running') ORDER BY d.seq`, old.ID)
	tasks, err := store.Append([]string{}, rows, err, store.ScanString)
	if err != nil {
		return nil, err
	}
	if len(tasks) > 0 {
		b.WriteString("\n## Assigned tasks (assigned to you again once you take this handoff over)\n" + strings.Join(tasks, "\n\n") + "\n")
	}
	rows, err = a.storage.db().QueryContext(bg, `SELECT text FROM (SELECT seq, json_extract(payload,'$.prompt.text') AS text FROM chat_events
		WHERE session_id = ? AND json_extract(payload,'$.prompt.text') IS NOT NULL ORDER BY seq DESC LIMIT 5) ORDER BY seq`, old.ID)
	words, err := store.Append([]string{}, rows, err, store.ScanString)
	if err != nil {
		return nil, err
	}
	if len(words) > 0 {
		b.WriteString("\n## The user's recent words to it\n- " + strings.Join(words, "\n- ") + "\n")
	}
	if s := a.stalls.sessions[old.ID]; s != nil && len(s.commands) > 0 {
		b.WriteString("\n## Commands that had not finished\n")
		for _, c := range s.commands {
			b.WriteString("- " + c.text + "\n")
		}
	}
	_, clientSession, _ := strings.Cut(old.ID, ":")
	fmt.Fprintf(&b, "\n## What else to read\nIts transcript, on that machine: the %s session %s (Claude Code: ~/.claude/projects/*/<id>.jsonl; Codex: ~/.codex/sessions/**/rollout-*<id>.jsonl). "+
		"Its uncommitted work: git status and git diff in the directory. Go on in this directory and on its branch; do not create a worktree or a branch.\n", old.Client, clientSession)
	saved, err := a.storage.saveHandoff(old, saveHandoffArgs{Content: b.String()}, project, "Replace "+old.Name+" ("+i.ID[:8]+")", a.o.Clock.Now())
	if err != nil {
		return nil, err
	}
	if _, err := a.storage.db().ExecContext(bg, "UPDATE stalls SET handoff_id = ? WHERE id = ?", saved.ID, i.ID); err != nil {
		return nil, err
	}
	return map[string]any{"id": i.ID, "type": "replace", "cwd": old.Cwd, "turnId": a.stallTurn(old.ID),
		"text": fmt.Sprintf(a.o.Contract.Hook.Texts.StallReplace, name, saved.ID)}, nil
}

// replacementTook: the new session took the handoff over, so the tasks of the
// old one are dispatched to it under their IDs (mu held).
func (a *Agents) replacementTook(self *session, handoff string) error {
	var stall, old string
	err := a.storage.db().QueryRowContext(bg, "SELECT id, session_id FROM stalls WHERE handoff_id = ? AND state = 'replacing'", handoff).Scan(&stall, &old)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	type task struct{ id, dispatch, owner, brief string }
	rows, err := a.storage.db().QueryContext(bg, `SELECT t.id, d.id, d.owner_id, d.brief FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
		WHERE d.assignee_id = ? AND d.status IN ('assigned','accepted','blocked') AND t.status IN ('pending','running') ORDER BY d.seq`, old)
	tasks, err := store.Append([]task{}, rows, err, func(rows *sql.Rows) (task, error) {
		var t task
		return t, rows.Scan(&t.id, &t.dispatch, &t.owner, &t.brief)
	})
	if err != nil {
		return err
	}
	now := a.o.Clock.Now()
	for _, t := range tasks {
		owner, err := getSession(a.storage.db(), t.owner)
		if err != nil {
			return err
		}
		if owner == nil || owner.ID == self.ID {
			continue
		}
		// The work goes on where it was, so nothing it writes is new.
		scope, err := a.storage.scopeOf(a.storage.db(), t.id, now)
		if err != nil {
			return err
		}
		var checked []string
		for _, r := range scope.related {
			checked = append(checked, r.TaskID)
		}
		_, wake, err := a.storage.assignTask(owner, self, assignTaskArgs{TaskID: t.id, ExpectedDispatchID: t.dispatch, To: self.ID, Brief: t.brief, CheckedTaskIDs: checked}, "", now, nil)
		if err != nil {
			return err
		}
		a.waiters.wake(wake...)
	}
	if _, err := a.storage.db().ExecContext(bg, "UPDATE OR IGNORE call_done SET session_id=? WHERE session_id=?", self.ID, old); err != nil {
		return err
	}
	a.dropStalls("id = ?", stall)
	delete(a.stalls.sessions, old)
	return nil
}
