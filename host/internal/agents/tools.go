package agents

import (
	"database/sql"
	"slices"
	"strings"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

type profile struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	Client       string `json:"client"`
	Cwd          string `json:"cwd"`
	Hostname     string `json:"hostname"`
	Platform     string `json:"platform"`
	Environment  string `json:"environment"`
	UTCOffset    int    `json:"utcOffset"`
	Label        string `json:"label"`
	Note         string `json:"note"`
	Status       string `json:"status"`
	LastActiveAt string `json:"lastActiveAt"`
	TasksOnly    bool   `json:"tasksOnly,omitempty"`
	// Only peers reports whether a working Claude session has pending permissions.
	WaitingForApproval bool `json:"waitingForApproval,omitempty"`
	PendingApprovals   *int `json:"pendingApprovals,omitempty"`
	// Tasks: in peers only, the open tasks assigned to the session.
	Tasks *[]openTask `json:"tasks,omitempty"`
}

// openTask is a task assigned to a session and not done yet, as peers lists it.
type openTask struct {
	TaskID string `json:"taskId"`
	Title  string `json:"title"`
}

func profileOf(s *session) profile {
	return profile{TasksOnly: s.TasksOnly, ID: s.ID, Name: s.Name, Title: s.Title, Client: s.Client, Cwd: s.Cwd, Hostname: s.Hostname, Platform: s.Platform, Environment: s.Environment, UTCOffset: s.UTCOffset, Label: s.Label, Note: s.Note, Status: s.Status, LastActiveAt: store.Local(s.LastActiveAt)}
}

type recipient struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// resolveConversation is resolve for the tools that take what is addressed to
// the conversation (read, reply): a sub-agent's call is refused, so the message
// stays unread for the conversation itself.
func (a *Agents) resolveConversation(c api.Call) (*session, error) {
	if _, subagent, err := a.callerAgent(c, false); err != nil {
		return nil, err
	} else if subagent {
		return nil, api.Errorf("%s", a.o.Contract.Hook.Texts.SubagentError)
	}
	return a.resolve(c)
}

type sent struct {
	MessageID string    `json:"messageId"`
	To        recipient `json:"to"`
}

// resolve returns the agent session behind a direct-message tool call: Claude
// through the toolUseId its PreToolUse hook bound, Codex through its session id.
func (a *Agents) resolve(c api.Call) (*session, error) {
	now := a.o.Clock.Now()
	id, err := a.callerSession(c, true)
	if err != nil {
		return nil, err
	}
	noSession := api.Errorf("%s", a.o.Contract.Hook.Texts.NoAgentSessionError)
	if id == "" {
		return nil, noSession
	}
	s, err := getSession(a.storage.db(), id)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, noSession
	}
	if err := a.storage.refresh(s, now); err != nil {
		return nil, err
	}
	delete(a.disconnected, id)
	if err := a.expireAll(now); err != nil {
		return nil, err
	}
	if err := a.revive(id); err != nil {
		return nil, err
	}
	return getSession(a.storage.db(), id)
}

// deliver stores a direct message and wakes its recipient: a direct message may
// wake it or hold its Stop, whether or not it expects a reply, except a notice
// (no reply wanted, not a reply) from a session that holds an unfinished task the
// recipient assigned to it, which waits for the recipient's next prompt, tool
// call or wake. requestID is the one of send, "" for none.
func (a *Agents) deliver(from, to *session, text, requestID string, replyTo *message, notifyWhenIdle, expectsReply bool, extra messageExtra) (any, error) {
	if to.ID == from.ID {
		return nil, api.Errorf("You cannot send a message to yourself.")
	}
	now := a.o.Clock.Now()
	wake := true
	if !expectsReply && replyTo == nil && !extra.window {
		held, err := a.storage.holdsTaskFrom(from.ID, to.ID, now)
		if err != nil {
			return nil, err
		}
		wake = !held
	}
	var err error
	if extra.turn, err = a.turnOfMessage(from, to); err != nil {
		return nil, err
	}
	id, err := a.storage.addMessage(from.ID, to.ID, text, requestID, replyTo, expectsReply, wake, extra, now)
	if err != nil {
		return nil, err
	}
	if notifyWhenIdle {
		if err := a.storage.subscribeIdle(from.ID, to.ID, now); err != nil {
			return nil, err
		}
	}
	if wake {
		a.waiters.wake(to.ID)
	}
	return sent{MessageID: id, To: recipient{ID: to.ID, Name: to.Name, Status: to.Status}}, nil
}

type peersArgs struct {
	IDs     []string `json:"ids"`
	Clients []string `json:"clients"`
}

func (a *Agents) toolPeers(c api.Call, args peersArgs) (any, error) {
	self, err := a.resolve(c)
	if err != nil {
		return nil, err
	}
	list, err := a.storage.listPeers(self.ID)
	if err != nil {
		return nil, err
	}
	open, err := a.storage.openTasks(a.o.Clock.Now())
	if err != nil {
		return nil, err
	}
	withTasks := func(s *session) profile {
		p := profileOf(s)
		count := 0
		if s.Status == "working" {
			count = a.approvals.count(s.ID)
		}
		p.PendingApprovals = &count
		p.WaitingForApproval = count > 0
		tasks := open[s.ID]
		if tasks == nil {
			tasks = []openTask{}
		}
		p.Tasks = &tasks
		return p
	}
	peers := []profile{}
	for _, p := range list {
		peers = append(peers, withTasks(p))
	}
	result := map[string]any{"self": withTasks(self), "peers": peers, "hint": a.o.Contract.Hook.Texts.PeersHint}
	if args.IDs != nil || args.Clients != nil {
		known := []profile{}
		for _, id := range args.IDs {
			s, err := a.storage.knownSession(id)
			if err != nil {
				return nil, err
			}
			if s != nil {
				known = append(known, withTasks(s))
			}
		}
		theirs, err := a.storage.sessionsOf(args.Clients)
		if err != nil {
			return nil, err
		}
		for _, s := range theirs {
			if !slices.Contains(args.IDs, s.ID) {
				known = append(known, withTasks(s))
			}
		}
		result["known"] = known
	}
	return result, nil
}

type sendArgs struct {
	ReplyInWindow  bool     `json:"replyInWindow"`
	Said           *howSaid `json:"said"`
	KeepQuestions  bool     `json:"keepQuestions"`
	To             string   `json:"to"`
	Text           string   `json:"text"`
	RequestID      string   `json:"requestId"`
	NotifyWhenIdle bool     `json:"notifyWhenIdle"`
	ExpectsReply   bool     `json:"expectsReply"`
}

func (a *Agents) toolSend(c api.Call, args sendArgs) (any, error) {
	self, err := a.resolve(c)
	if err != nil {
		return nil, err
	}
	if args.ReplyInWindow && (!a.isDirect(self.Client) || args.RequestID == "") {
		return nil, api.Errorf("replyInWindow requires a direct client and requestId.")
	}
	if args.Said != nil && !a.isDirect(self.Client) {
		return nil, api.Errorf("said requires a direct client.")
	}
	if args.RequestID != "" {
		// Every tool call here holds a.mu, so of two that arrive together the second finds the message.
		if first, err := a.storage.requestedMessage(self.ID, args.RequestID); first != nil || err != nil {
			if err == nil {
				err = a.followMessage(c, *first)
			}
			return first, err
		}
	}
	to, err := a.storage.findRecipient(args.To)
	if err != nil {
		return nil, err
	}
	if to == nil {
		return nil, noRecipient(args.To, "Unknown recipient '"+args.To+"'. Call peers for session ids and names.")
	}
	window := args.ReplyInWindow && slices.Contains(a.o.Contract.Hook.Clients, to.Client)
	out, err := a.deliver(self, to, args.Text, args.RequestID, nil, args.NotifyWhenIdle, args.ExpectsReply && !window, messageExtra{window: window, said: args.Said})
	if s, ok := out.(sent); ok && err == nil {
		a.logErr("receipt", a.followMessage(c, s))
	}
	if err == nil && api.FrameOf(c.Ctx).Phone {
		a.usedPhone()
	}
	if err == nil && !args.KeepQuestions {
		a.approvals.saidTo(self, to.ID)
		if a.isDirect(self.Client) && self.Client != web {
			answers := ""
			if args.Said != nil {
				answers = args.Said.Answers
			}
			a.userSpoke(to.ID, answers)
		}
	}
	return out, err
}

// followMessage tells the link that sent a message how it ends (receipt in contract/errors.json).
func (a *Agents) followMessage(c api.Call, m sent) error {
	follow := api.Follow(c.Ctx)
	if follow == nil {
		return nil
	}
	tell := func(state string) {
		follow(map[string]any{"receipt": map[string]string{"messageId": m.MessageID, "state": state}})
	}
	state, err := a.messageState(m.MessageID)
	if err != nil {
		return err
	}
	if state != "waiting" {
		tell(state)
		return nil
	}
	if m.To.Status == "working" {
		tell(state)
	}
	a.receipts[m.MessageID] = append(a.receipts[m.MessageID], tell)
	return nil
}

// tellReceipts tells of the messages that have come to their end since (mu held).
func (a *Agents) tellReceipts() error {
	for id, links := range a.receipts {
		state, err := a.messageState(id)
		if err != nil {
			return err
		}
		if state == "waiting" {
			continue
		}
		delete(a.receipts, id)
		if state == "unknown" {
			continue
		}
		for _, tell := range links {
			tell(state)
		}
	}
	return nil
}

type broadcastArgs struct {
	ReplyInWindow bool     `json:"replyInWindow"`
	Said          *howSaid `json:"said"`
	Text          string   `json:"text"`
	Project       *string  `json:"project"`
	RequestID     string   `json:"requestId"`
	ExpectsReply  bool     `json:"expectsReply"`
}

// inProject: cwd is dir or lies below it (whole path components, either separator).
func inProject(cwd, dir string) bool {
	dir = strings.TrimRight(dir, `/\`)
	return cwd == dir || strings.HasPrefix(cwd, dir+"/") || strings.HasPrefix(cwd, dir+`\`)
}

type broadcastRecipient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type broadcastReceipt struct {
	ID         string               `json:"broadcastId"`
	Recipients []broadcastRecipient `json:"recipients"`
}

// toolBroadcast reports the selected recipients at send time, regardless of when they read it.
// Ordinary broadcasts wake only listening recipients. Window questions also
// hold the Stop of a busy hook session.
func (a *Agents) toolBroadcast(c api.Call, args broadcastArgs) (any, error) {
	self, err := a.resolve(c)
	if err != nil {
		return nil, err
	}
	if args.ReplyInWindow && (!a.isDirect(self.Client) || args.RequestID == "") {
		return nil, api.Errorf("replyInWindow requires a direct client and requestId.")
	}
	if args.Said != nil && !a.isDirect(self.Client) {
		return nil, api.Errorf("said requires a direct client.")
	}
	if args.RequestID != "" {
		// Every tool call here holds a.mu, so of two that arrive together the second finds the broadcast.
		if first, err := a.storage.requestedBroadcast(self.ID, args.RequestID); first != nil || err != nil {
			return first, err
		}
	}
	online, err := a.storage.listPeers(self.ID)
	if err != nil {
		return nil, err
	}
	to := []*session{}
	for _, s := range online {
		if !s.TasksOnly && (args.Project == nil || inProject(s.Cwd, *args.Project)) {
			to = append(to, s)
		}
	}
	turn, err := a.turnOfMessage(self, to...)
	if err != nil {
		return nil, err
	}
	receipt, err := a.storage.addBroadcast(self.ID, to, args.Text, args.Project, args.RequestID, args.ExpectsReply, messageExtra{args.ReplyInWindow, args.Said, turn}, a.o.Clock.Now())
	if err != nil {
		return nil, err
	}
	var listening []string
	for _, s := range to {
		if s.Status == "listening" {
			listening = append(listening, s.ID)
		}
	}
	a.waiters.wake(listening...)
	if api.FrameOf(c.Ctx).Phone {
		a.usedPhone()
	}
	return receipt, nil
}

type replyArgs struct {
	MessageID    string `json:"messageId"`
	Text         string `json:"text"`
	RequestID    string `json:"requestId"`
	ExpectsReply bool   `json:"expectsReply"`
}

// The last allowed turn can still read messages named in a brief wake
// even if its prompt hook has not delivered the texts. Messages shown
// before an interruption stay suspended even when the caller knows the ID.
func (a *deliveryState) deferred(sessionID string, m *message) bool {
	if prior := a.interrupted[sessionID]; prior != nil && prior.Messages[m.ID] {
		return true
	}
	return !a.autoTurnAllowed(sessionID) && m.NotifiedAt == nil && !slices.Contains(a.wokenAt[sessionID].messageIDs, m.ID)
}

func (a *Agents) toolReply(c api.Call, args replyArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	if args.RequestID != "" {
		// Every tool call here holds a.mu, so of two that arrive together the second finds the reply.
		if first, err := a.storage.requestedMessage(self.ID, args.RequestID); first != nil || err != nil {
			return first, err
		}
	}
	original, err := a.storage.getMessage(args.MessageID, self.ID)
	if err != nil {
		return nil, err
	}
	if original == nil {
		return nil, api.Errorf("Message '%s' not found or not sent to you; use a messageId from a notification or read.", args.MessageID)
	}
	if original.Status == "unread" && a.delivery.deferred(self.ID, original) {
		return nil, api.Errorf("This message is waiting for your user's next prompt.")
	}
	sender, err := getSession(a.storage.db(), original.FromID)
	if err != nil {
		return nil, err
	}
	out, err := a.deliver(self, sender, args.Text, args.RequestID, original, false, args.ExpectsReply, messageExtra{})
	if err != nil {
		return nil, err
	}
	a.delivery.observe(self.ID, batch{messages: []*message{original}})
	delete(a.delivery.meetingTurns, self.ID)
	// Answered: a message shown in a notification needs no read, and Stop no longer holds the turn for it.
	at := store.ISO(a.o.Clock.Now())
	if err := updateItem(a.storage.db(), self.ID, original.ID, "status = 'read', read_at = ?, notified_at = COALESCE(notified_at, ?)", "status = 'unread'", at, at); err != nil {
		return nil, err
	}
	return out, nil
}

type readArgs struct {
	Count int `json:"count"`
}

func (a *Agents) toolRead(c api.Call, args readArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	if a.late(self.ID, api.FrameOf(c.Ctx)) {
		return nil, lateError(self.ID)
	}
	var answer *dispatch
	var keep func(*sql.Tx, []*message) error
	if c.Confirm && a.isDirect(self.Client) {
		answer = newAnswer(c.Ctx)
		keep = func(tx *sql.Tx, read []*message) error {
			if len(read) == 0 {
				answer = nil
				return nil
			}
			answer.takes(batch{messages: read})
			return a.delivery.keep(tx, self.ID, answer)
		}
	}
	messages, remaining, err := a.storage.readUnread(self.ID, args.Count, a.o.Clock.Now(), func(m *message) bool {
		return a.delivery.deferred(self.ID, m)
	}, keep)
	if err != nil {
		return nil, err
	}
	if len(messages) > 0 {
		a.delivery.observe(self.ID, batch{messages: messages})
		delete(a.delivery.meetingTurns, self.ID)
	}
	type from struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	type item struct {
		ReplyInWindow bool    `json:"replyInWindow,omitempty"`
		MessageID     string  `json:"messageId"`
		Kind          string  `json:"kind"`
		From          from    `json:"from"`
		Scope         *string `json:"scope"`
		ReplyTo       *string `json:"replyTo"`
		ReplyToKind   *string `json:"replyToKind"`
		Text          string  `json:"text"`
		CreatedAt     string  `json:"createdAt"`
		ExpectsReply  bool    `json:"expectsReply"`
	}
	items := []item{}
	for _, m := range messages {
		items = append(items, item{ReplyInWindow: m.ReplyInWindow, MessageID: m.ID, Kind: m.Kind, From: from{m.FromID, m.FromName}, Scope: m.Scope, ReplyTo: m.ReplyTo, ReplyToKind: m.ReplyKind,
			Text: m.Text, CreatedAt: store.Local(m.CreatedAt), ExpectsReply: m.ExpectsReply})
	}
	return a.delivery.handOver(self.ID, answer, map[string]any{"messages": items, "remaining": remaining}), nil
}

type goOfflineArgs struct{}

// toolGoOffline (go_offline): the conversation leaves peers when its current
// turn ends; its Stop is handled as its SessionEnd. Any later activity brings it
// back online as usual.
func (a *Agents) toolGoOffline(c api.Call, _ goOfflineArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	a.goingOffline[self.ID] = true
	return map[string]any{"offlineAtTurnEnd": true}, nil
}

type profileArgs struct {
	Name  *string `json:"name"`
	Note  *string `json:"note"`
	Title *string `json:"title"`
	Label *string `json:"label"`
}

func (a *Agents) toolSetProfile(c api.Call, args profileArgs) (any, error) {
	if args.Name == nil && args.Note == nil && args.Title == nil && args.Label == nil {
		return nil, api.Errorf("Invalid arguments for set_profile: Pass at least one of name, note, title and label")
	}
	self, err := a.resolve(c)
	if err != nil {
		return nil, err
	}
	s, err := a.storage.updateProfile(self.ID, args.Name, args.Note, args.Title, args.Label)
	if err != nil {
		return nil, err
	}
	return map[string]any{"profile": profileOf(s)}, nil
}
