package agents

import (
	"context"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

func sessionKey(client, clientSessionID string) string { return client + ":" + clientSessionID }

// isDirect: client is a program that calls the host itself, on a link of its
// own, without the hooks and the npm adapter (protocol.Hook.DirectClient).
func (a *Agents) isDirect(client string) bool { return a.o.Contract.Hook.DirectClient(client) }

// expireAll expires overdue messages (waking the senders that got a
// notice), sets stale sessions offline, telling their idle subscribers as
// SessionEnd would, and tells owners of assignments not accepted in time (mu held).
func (a *Agents) expireAll(now time.Time) error {
	if _, err := a.expireConversations(now); err != nil {
		return err
	}
	return a.remindUnaccepted(now)
}

// revive: an offline session that makes a tool call or runs PreToolUse is
// working again (mu held); BackgroundWait does not call this.
func (a *Agents) revive(id string) error {
	s, err := getSession(a.storage.db(), id)
	if err != nil || s == nil || s.Status != "offline" {
		return err
	}
	return a.storage.setStatus(id, "working")
}

// machineOf reads where the session runs from a hook event's input: every
// event of the conversation carries machine {hostname, platform, environment, utcOffset}.
func (a *Agents) machineOf(input map[string]any) (*machine, error) {
	raw, _ := input["machine"].(map[string]any)
	hostname, _ := raw["hostname"].(string)
	hostname = oneLine(hostname)
	platform, _ := raw["platform"].(string)
	environment, hasEnvironment := raw["environment"].(string)
	environment = oneLine(environment)
	offset, isNumber := raw["utcOffset"].(float64)
	if hostname == "" || !knownPlatform(platform) || !hasEnvironment || !isNumber || offset != float64(int(offset)) || offset < -1440 || offset > 1440 {
		return nil, api.Errorf("Invalid hook request: input.machine must be {hostname, platform: darwin | linux | wsl | win32, environment, utcOffset: minutes from UTC}; upgrade n2n-nexus to the host's version")
	}
	if r := []rune(environment); len(r) > a.o.Contract.Hook.Limits.MaxHostnameChars {
		environment = string(r[:a.o.Contract.Hook.Limits.MaxHostnameChars])
	}
	if r := []rune(hostname); len(r) > a.o.Contract.Hook.Limits.MaxHostnameChars {
		hostname = string(r[:a.o.Contract.Hook.Limits.MaxHostnameChars])
	}
	return &machine{Hostname: hostname, Platform: platform, Environment: environment, UTCOffset: int(offset)}, nil
}

// piMachineKey is the machine a pi process ID belongs to (process IDs are per machine, and per
// WSL distribution), from the hook's input.machine or a pi caller's machine, cut and joined
// the same way as machineOf, so that both give the same key.
func (a *Agents) piMachineKey(hostname, platform, environment string) string {
	limit := a.o.Contract.Hook.Limits.MaxHostnameChars
	clip := func(s string) string {
		s = oneLine(s)
		if r := []rune(s); len(r) > limit {
			s = string(r[:limit])
		}
		return s
	}
	return clip(hostname) + "\n" + platform + "\n" + clip(environment)
}

// Hook handles one client hook event (POST /api/hook); it returns what the hook prints, or nil.
func (a *Agents) Hook(ctx context.Context, client string, input map[string]any) (map[string]any, error) {
	if images := a.publishImages(ctx, client, input); images != nil {
		input["images"] = images
	}
	a.mu.Lock()
	if input["hook_event_name"] == "UsageReport" {
		defer a.mu.Unlock()
		return a.takeUsage(client, input)
	}
	if input["hook_event_name"] == "SessionPulse" {
		session, _ := input["session_id"].(string)
		id := sessionKey(client, session)
		// Before the pulse: an action may have ended the session and its monitor.
		a.stallResults(id, input)
		out, err := a.pulse(id, input, a.o.Clock.Now())
		if err == nil && out["active"] == true {
			err = a.stallPulse(id, input, out)
		}
		a.unlockAndNotifyPeers()
		return out, err
	}
	if err := a.expireMonitors(a.o.Clock.Now()); err != nil {
		a.unlockAndNotifyPeers()
		return nil, err
	}
	out, w, err := a.hook(ctx, client, input)
	if err == nil {
		a.stallEvent(client, input)
		session, _ := input["session_id"].(string)
		a.windowEvent(sessionKey(client, session))
	}
	if err == nil && w == nil {
		out = a.offerMonitor(client, input, out)
	}
	a.unlockAndNotifyPeers()
	if err != nil || w == nil {
		return out, err
	}
	return a.await(ctx, w), nil
}

// hook runs an event with mu held; a returned waiter is a hook to hold open.
func (a *Agents) hook(ctx context.Context, client string, input map[string]any) (map[string]any, *waiter, error) {
	clientSession, _ := input["session_id"].(string)
	if clientSession == "" {
		return nil, nil, nil
	}
	id := sessionKey(client, clientSession)
	event, _ := input["hook_event_name"].(string)
	// Claude Code and Codex name the sub-agent a tool event fires in; "" is the conversation itself.
	agentID, _ := input["agent_id"].(string)
	now := a.o.Clock.Now()
	frame := api.FrameOf(ctx)
	if a.late(id, frame) {
		return nil, nil, nil
	}
	a.follows(id, event, frame)
	a.learnPhone(id, client, frame)
	if event == a.o.Contract.Hook.BackgroundWaitEvent {
		return a.openBackgroundWait(ctx, client, id, input, now)
	}
	if event == a.o.Contract.Hook.WakeResultEvent {
		// A report from the background wait's client, not activity of the conversation.
		dispatchID, _ := input["dispatch_id"].(string)
		ok, _ := input["ok"].(bool)
		return nil, nil, a.wakeResult(id, dispatchID, ok)
	}
	if client == "claude" {
		a.approvals.settle(id, agentID, event, input)
		if event == "PermissionRequest" && input["approval"] != nil {
			return a.permission(ctx, id, agentID, input, now)
		}
	}
	// Approval-only events must not consume messages, cancel waiters or revive a stopped turn.
	tool, _ := input["tool_name"].(string)
	nexusTool := strings.HasPrefix(tool, "mcp__"+a.o.Contract.Hook.MCPServerName+"__")
	if client == "claude" && ((event == "PreToolUse" && !nexusTool) || event == "PermissionRequest" || event == "PostToolUseFailure" || event == "PostToolBatch") {
		if agentID != "" {
			return nil, nil, nil
		}
		s, err := getSession(a.storage.db(), id)
		if err != nil || s == nil || (s.Status != "working" && (s.HasRuntime || event != "PreToolUse")) {
			return nil, nil, err
		}
		if _, err := a.machineOf(input); err != nil {
			return nil, nil, err
		}
		if err := a.storage.refresh(s, now); err != nil {
			return nil, nil, err
		}
		if !s.HasRuntime {
			if err := a.storage.setStatus(id, "working"); err != nil {
				return nil, nil, err
			}
		}
		a.approvals.observeTool(id, event, input)
		return nil, nil, nil
	}
	// A turn may finish while its client is shutting down. An explicit exit
	// wins over a delayed Stop; a prompt or SessionStart can still resume it.
	if event == "Stop" {
		s, err := getSession(a.storage.db(), id)
		if err != nil || (s != nil && s.HasRuntime && s.Status == "offline" && s.StaleFrom == "") {
			return nil, nil, err
		}
	}
	promptID, _ := input["prompt_id"].(string)
	piInterrupt := client == "pi" && event == "Interrupt"
	// The extension opens the wait after an interrupt only when the host says that it holds what waited.
	var holds map[string]any
	if piInterrupt {
		holds = map[string]any{"holds": true}
	}
	interrupted := piInterrupt || (client == "claude" && (event == "Interrupt" || event == "StopFailure")) || (client == "codex" && event == "Interrupt")
	if interrupted {
		if agentID != "" {
			return holds, nil, nil
		}
		// Pi always supplies a turn ID. A late interrupt cannot end another turn or a reloaded session (whose
		// entry is ""). Without an entry this host has not seen the turn begin: it started in the middle of it.
		if current, known := a.prompts[id]; piInterrupt && (promptID == "" || known && current != promptID) {
			return holds, nil, nil
		}
		// Interrupt runs without blocking Claude. It may arrive after SessionEnd
		// or after the next prompt, whose turn must go on.
		if current := a.prompts[id]; current != "" && promptID != "" && promptID != current {
			return holds, nil, nil
		}
		s, err := getSession(a.storage.db(), id)
		if err != nil || s == nil || (s.HasRuntime && s.Status == "offline" && s.StaleFrom != "working") {
			return holds, nil, err
		}
	}
	// A sub-agent that the turn left running in the background works on after the Stop: the conversation
	// itself still waits, and its wait must go on.
	if agentID != "" && (event == "PreToolUse" || event == "PostToolUse") {
		s, err := getSession(a.storage.db(), id)
		if err != nil {
			return nil, nil, err
		}
		waits := s != nil && (s.Status == "idle" || s.Status == "listening")
		if s != nil && (!s.HasRuntime || s.Status == "offline") {
			// After a restart of the host or a lost connection only the record of the turn tells.
			if waits, err = a.storage.turnEnded(id); err != nil {
				return nil, nil, err
			}
			if waits && (!s.HasRuntime || s.StaleFrom != "") {
				if err := a.storage.setStatus(id, "idle"); err != nil {
					return nil, nil, err
				}
			}
		}
		if waits {
			if toolUseID, _ := input["tool_use_id"].(string); client == "claude" && event == "PreToolUse" && toolUseID != "" {
				if err := a.storage.bindToolUse(toolUseID, id, agentID, now); err != nil {
					return nil, nil, err
				}
			}
			return nil, nil, a.storage.touch(id, client, "", nil, nil, now)
		}
	}
	source, _ := input["source"].(string)
	compacted := event == "SessionStart" && source == "compact"
	unconfirmed, answer := a.delivery.beforeEvent(ctx, id, event, a.isDirect(client), input)
	m, err := a.machineOf(input)
	if err != nil {
		return nil, nil, err
	}
	// The program is taken off its computer: the session does not come back.
	leaves, _ := input["leaves"].(bool)
	leaves = leaves && event == "SessionEnd"
	if leaves {
		if s, err := getSession(a.storage.db(), id); err != nil || s == nil {
			return nil, nil, err // nothing to forget
		}
	}
	cwd, _ := input["cwd"].(string)
	cwd = oneLine(cwd)
	var tasksOnly *bool
	if event == "SessionStart" {
		flag, _ := input["tasks_only"].(bool)
		tasksOnly = &flag
	}
	if err := a.storage.touch(id, client, cwd, m, tasksOnly, now); err != nil {
		return nil, nil, err
	}
	// The conversation can go on in another directory. A tool event only names the one a command ran in.
	if cwd != "" && agentID == "" && (event == "SessionStart" || event == "UserPromptSubmit") {
		if err := a.storage.setCwd(id, cwd); err != nil {
			return nil, nil, err
		}
	}
	delete(a.disconnected, id)
	if event == "SessionStart" {
		project, _ := input["project"].(string)
		if err := a.storage.setProject(id, oneLine(project)); err != nil {
			return nil, nil, err
		}
		for _, w := range a.waiters[id] {
			w.superseded = true
		}
	}
	// A pi process names its own process ID with each event: tool calls it makes later are attributed by it.
	if client == "pi" {
		if pid, _ := input["client_pid"].(float64); pid >= 1 && pid == float64(int(pid)) {
			if _, err := a.storage.db().ExecContext(bg, "INSERT OR REPLACE INTO pi_client_pids (machine, client_pid, session_id, updated_at) VALUES (?, ?, ?, ?)",
				a.piMachineKey(m.Hostname, m.Platform, m.Environment), int(pid), id, store.ISO(now)); err != nil {
				return nil, nil, err
			}
		}
	}
	// Before the expiry check: what that finds for this session reaches the event itself,
	// not a background wait that the event ends anyway. An Antigravity waiter outlives
	// turns: its waits stay open and deliver nothing while the session is working.
	// SessionEnd leaves them to endSession, which tells them the session went offline.
	// Claude Code compacts an idle conversation on its own (SessionStart, source compact)
	// with no Stop after it to start a new wait: that is not activity of the conversation.
	if event == "SessionStart" && !compacted {
		delete(a.delivery.runs, id)
		delete(a.delivery.meetingTurns, id)
		if err := a.delivery.clearInterruption(id); err != nil {
			return nil, nil, err
		}
	}
	if agentID == "" && client != "antigravity" {
		if event == "UserPromptSubmit" {
			a.prompts[id] = promptID
		} else if event == "SessionStart" && !compacted {
			a.prompts[id] = ""
			delete(a.heldStop, id)
			a.approvals.dropApprovals(id)
		}
	}
	if client == "claude" && agentID == "" {
		switch event {
		case "UserPromptSubmit", "Stop", "SessionStart":
			if !compacted {
				a.approvals.endBatch(id)
			}
		case "PostToolUse", "PreToolUse":
			a.approvals.observeTool(id, event, input)
		}
	}
	if event != "Stop" && (!interrupted || piInterrupt) && event != "SessionEnd" && client != "antigravity" && !compacted {
		a.waiters.cancel(id, event != "SessionStart")
		if m := a.monitors[id]; m != nil && (event == "PreToolUse" || event == "PostToolUse") {
			m.postTurnWait = false
		}
	}
	// The waits left open do not deliver until the event is handled: what it finds is its own.
	if event != "Stop" {
		a.inEvent = id
		defer func() { a.inEvent = "" }()
	}
	// The waits of the old link have ended above, so none of them takes it again.
	if err := a.undeliver(id, unconfirmed); err != nil {
		return nil, nil, err
	}
	if err := a.expireAll(now); err != nil {
		return nil, nil, err
	}
	if interrupted {
		// No Stop will follow. Keep the prompt's standby wait but do not
		// restart work the user stopped or repeat a failed API request.
		if err := a.delivery.resetInterruption(id); err != nil {
			return nil, nil, err
		}
		a.approvals.endBatch(id)
		if piInterrupt {
			a.prompts[id] = ""
		}
		if err := a.delivery.interrupt(id); err != nil {
			return nil, nil, err
		}
		if event == "StopFailure" {
			a.endTurn(client, id, input, turnFailed, false)
		}
		if s := a.stalls.sessions[id]; event == "Interrupt" && (s == nil || s.step < stallRescued) {
			a.dropRequest(id, "the user stopped the turn")
		}
		a.logErr("words of the user", a.storage.keepUserTurn(id, a.delivery.runs[id]))
		delete(a.delivery.runs, id)
		delete(a.delivery.meetingTurns, id)
		a.inEvent = ""
		return holds, nil, a.idle(id, now)
	}
	// The client reports the conversation's title with these events only;
	// Antigravity's is the first prompt of its SessionStart, set once.
	if client == "antigravity" {
		if title, _ := input["title"].(string); title != "" && event == "SessionStart" {
			if err := a.storage.setClientTitleOnce(id, title); err != nil {
				return nil, nil, err
			}
		}
	} else if event == "SessionStart" || event == "UserPromptSubmit" || event == "Stop" {
		if title, _ := input["title"].(string); title != "" {
			if err := a.storage.setClientTitle(id, title); err != nil {
				return nil, nil, err
			}
		}
	}

	switch event {
	case "SessionStart":
		a.requestBack(id)
		// An Antigravity waiter's wait outlives the event: the session stays reachable.
		status := "idle"
		if a.hasActiveWait(id) {
			status = "listening"
		}
		if client == "claude" && compacted {
			s, err := getSession(a.storage.db(), id)
			if err != nil {
				return nil, nil, err
			}
			if s != nil && s.Status == "working" {
				status = "working"
			}
		}
		if err := a.storage.setStatus(id, status); err != nil {
			return nil, nil, err
		}
		text, err := a.introduce(id, compacted)
		return contextOutput(client, "SessionStart", text), nil, err
	case "UserPromptSubmit":
		a.setHeldStop(id, false)
		delete(a.goingOffline, id)
		userText, _ := input["user_prompt"].(string)
		background, _ := input["background_prompt"].(bool)
		if agentID == "" && strings.HasPrefix(userText, launchPrompt) && a.receiveLaunch(strings.TrimPrefix(userText, launchPrompt), id, client, m) {
			userText, background = "", true
		}
		if userText != "" {
			delete(a.delivery.wokenAt, id)
		}
		woken, wake := a.delivery.userPrompted(id, background, now)
		if err := a.approvals.answeredAtComputer(id, woken || background, input); err != nil {
			return nil, nil, err
		}
		if !woken && agentID == "" && slices.Contains(a.o.Contract.Hook.Clients, client) {
			if err := a.desktopPrompt(id, userText); err != nil {
				return nil, nil, err
			}
		}
		if background && !woken {
			r := a.delivery.run(id)
			r.source("system")
			r.check = false
		}
		if err := a.beginTurn(client, id, woken || background, now); err != nil {
			return nil, nil, err
		}
		if err := a.delivery.resume(id, woken || background); err != nil {
			return nil, nil, err
		}
		if err := a.storage.setStatus(id, "working"); err != nil {
			return nil, nil, err
		}
		// The prompt of a web conversation is already sent: nothing can be added to it.
		// What is unread stays unannounced and wakes the conversation after the turn.
		if client == web {
			return nil, nil, nil
		}
		// The turn a wake began got the announcement as its prompt: only what arrived since.
		// A brief client's wake announced nothing: its messages come here and drive the turn.
		// What a direct client confirms is shown to it as a wake is.
		mark := markNoReply
		if answer != nil || woken && briefClient(client) {
			mark = markShown
		}
		var text string
		var err error
		if woken {
			text, err = a.delivery.notifyFresh(id, wake, mark, answer)
		} else {
			text, err = a.delivery.notifyAll(id, mark, answer)
		}
		// An Antigravity conversation is woken only by the waiter the model starts: say when
		// none is open. A turn a wake began needs no reminder: its waiter delivered the wake.
		if err == nil && client == "antigravity" && !woken && len(a.waiters[id]) == 0 {
			text = strings.TrimLeft(text+"\n"+a.o.Contract.Hook.Texts.WaiterReminder, "\n")
		}
		return a.delivery.handOver(id, answer, contextOutput(client, "UserPromptSubmit", text)), nil, err
	case "PreToolUse":
		if toolUseID, _ := input["tool_use_id"].(string); client == "claude" && nexusTool && toolUseID != "" {
			if err := a.storage.bindToolUse(toolUseID, id, agentID, now); err != nil {
				return nil, nil, err
			}
		}
		if client == "codex" && agentID == "" && input["approval"] != nil {
			if err := a.approvals.ask(id, input); err != nil {
				return nil, nil, err
			}
		}
		return nil, nil, a.revive(id)
	case "PostToolUse":
		if err := a.storage.setStatus(id, "working"); err != nil {
			return nil, nil, err
		}
		// A sub-agent's tool call: what is addressed to the conversation is not shown to it
		// and stays new for the conversation's own next event. The extension sends the event
		// during a long answer only to keep the turn alive: nothing can be added to that either.
		if agentID != "" || client == web {
			return nil, nil, nil
		}
		// A client that does not name its sub-agents: the call can still be one's, whose
		// context the conversation never sees, so nothing is marked read. pi has no
		// sub-agents sharing a session and skips nested calls, so a message it shows
		// whole there reaches the conversation: one that needs no reply is done.
		mark := markNone
		if client == "pi" {
			mark = markToolNoReply
		} else if answer != nil {
			mark = markShown
		}
		text, err := a.delivery.notifyFresh(id, wakeMark{}, mark, answer)
		return a.delivery.handOver(id, answer, contextOutput(client, "PostToolUse", text)), nil, err
	case "Stop":
		// go_offline: the turn ends here and so does the session, as with SessionEnd.
		if a.goingOffline[id] {
			a.endTurn(client, id, input, turnStopped, false)
			return nil, nil, a.endSession(client, id, now)
		}
		a.setHeldStop(id, false)
		if input["ended_by"] == "user" {
			a.dropRequest(id, "the user stopped the turn")
		}
		a.takeQuota(client, id, input)
		if ctx.Err() != nil && !a.isDirect(client) || input["ended_by"] != nil {
			// The hook is gone: nobody would get what holds the turn, so the background wait delivers it.
			// A turn that failed or that the user stopped is not held either.
			input["stop_hook_active"] = true
		}
		out, err := a.stop(client, id, input, answer)
		// Codex can report the same turn as interrupted after its Stop has ended it here and the
		// wait has begun another: that Interrupt must match no turn. One after a held Stop still does.
		if client == "codex" && out == nil && promptID != "" && a.prompts[id] == promptID {
			a.prompts[id] = promptID + " ended"
		}
		return a.delivery.handOver(id, answer, out), nil, err
	case "SessionEnd":
		if input["reason"] == "clear" {
			a.dropRequest(id, "the user cleared the conversation")
			a.dropQuestions(id)
		}
		if err := a.endSession(client, id, now); err != nil || !leaves {
			return nil, nil, err
		}
		_, err := a.storage.db().ExecContext(bg, "UPDATE agent_sessions SET gone = 1 WHERE id = ?", id)
		return nil, nil, err
	}
	return nil, nil, nil
}

// endSession sets a session offline as its SessionEnd does: its waits end and
// those subscribed to it are told it went offline (mu held).
func (a *Agents) endSession(client, id string, now time.Time) error {
	a.requestExited(id)
	a.forgetMonitor(id)
	a.stallEnded(id)
	delete(a.disconnected, id)
	a.delivery.takeAnnouncements(id)
	delete(a.goingOffline, id)
	if err := a.delivery.clearInterruption(id); err != nil {
		return err
	}
	delete(a.prompts, id)
	delete(a.heldStop, id)
	delete(a.delivery.runs, id)
	delete(a.delivery.meetingTurns, id)
	a.approvals.dropApprovals(id)
	if client == "pi" {
		if _, err := a.storage.db().ExecContext(bg, "DELETE FROM pi_client_pids WHERE session_id = ?", id); err != nil {
			return err
		}
	}
	if err := a.storage.setStatus(id, "offline"); err != nil {
		return err
	}
	subscribers, err := a.storage.fireIdle(id, "offline", now)
	a.waiters.wake(append([]string{id}, subscribers...)...)
	return err
}

// stop handles a Stop; answer is what a direct client confirms, or nil.
func (a *Agents) stop(client, id string, input map[string]any, answer *dispatch) (map[string]any, error) {
	now := a.o.Clock.Now()
	announced := a.delivery.takeAnnouncements(id)
	// An interrupted Codex turn does not go on, so its Stop holds nothing: the wait delivers what came since.
	stopped := client == "codex" && a.delivery.armed(id)
	if !stopped && input["ended_by"] == nil {
		a.settleQuestions(id)
	}
	if active, _ := input["stop_hook_active"].(bool); !active && !stopped {
		// Past the automatic-turn limit, direct messages wait for the user; meeting news still holds the Stop.
		b, err := a.delivery.gatherWork(id, true, !a.delivery.autoTurnAllowed(id), true)
		if err != nil {
			return nil, err
		}
		if b.wakes() {
			role, err := a.delivery.meetingRole(client, id, b)
			if err != nil {
				return nil, err
			}
			text, err := a.delivery.holdWith(client, id, b, "unread", answer)
			if err != nil {
				return nil, err
			}
			if err := a.storage.setStatus(id, "working"); err != nil {
				return nil, err
			}
			// What another phone wants done does not go on with the work of this turn.
			other, err := a.storage.otherWork(id, slices.Concat(b.earlier, b.messages), false)
			if err != nil {
				return nil, err
			}
			// A held Stop continues without a new prompt. Record each segment
			// before delivering the next set of inputs.
			a.endTurn(client, id, input, turnStopped, len(other) == 0)
			if err := a.beginTurn(client, id, true, now); err != nil {
				return nil, err
			}
			if role != "" {
				a.delivery.meetingTurns[id] = role
			}
			a.delivery.observe(id, b)
			a.setHeldStop(id, true)
			return blockOutput(client, text), nil
		}
	} else if len(announced.messages) > 0 || len(announced.meetings) > 0 {
		// The Stop of a continued turn holds nothing, so the messages that only tool calls or the brief
		// Stop that continued it announced and that are still unread count as not announced: the background
		// wait delivers them, once (that announcement is not a tool call's).
		if err := a.storage.unmarkUnread(id, announced.messages, announced.meetings); err != nil {
			return nil, err
		}
	}
	// A blocked Stop continues without a new prompt. Retire its fallback
	// only once the turn really ends.
	a.waiters.endTurnWait(id)
	if !stopped {
		outcome := turnStopped
		if input["ended_by"] == "error" {
			outcome = turnFailed
		}
		a.endTurn(client, id, input, outcome, false)
	}
	return nil, a.idle(id, now)
}

func (a *Agents) idle(id string, now time.Time) error {
	// A background wait keeps the session reachable: it counts as listening, and the wake lets it check now.
	status := "idle"
	if a.hasActiveWait(id) {
		status = "listening"
	}
	if err := a.storage.setStatus(id, status); err != nil {
		return err
	}
	subscribers, err := a.storage.fireIdle(id, "idle", now)
	a.waiters.wake(append([]string{id}, subscribers...)...)
	return err
}
