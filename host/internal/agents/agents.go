// Package agents implements the conversations: agent sessions created by the
// client hooks (POST /api/hook), the direct-message tools (peers, send, read,
// reply, set_profile), the background-wait state machine and their tables (store/migrations/0002_agents.sql).
//
// Agents coordinates session activity, deliveries, approvals and waits
// under one mutex. Whoever stores a message or notice checks waiting hooks
// synchronously before releasing the lock.
package agents

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/attachments"
	"nexus/host/internal/clock"
	"nexus/host/internal/protocol"
	"nexus/host/internal/store"
)

// Options configure the agents.
type Options struct {
	Store *store.Store
	// Attachments keeps the images a turn links to.
	Attachments *attachments.Store
	Clock       clock.Clock
	Contract    *protocol.Contract
	Logger      *log.Logger
	// ListenWait is how long one background-wait round is held open.
	ListenWait time.Duration
	// MaxAutoTurns limits automatic turns between user prompts; 0 = no limit.
	MaxAutoTurns int
	// RetentionDays: read or expired direct messages, delivered notices,
	// sessions offline and adapter instances not seen are kept this long.
	RetentionDays int
}

// Agents is the conversation state of one host.
type Agents struct {
	o       Options
	storage conversationStore
	// One stale interval for subscribers' targets to reconnect after startup.
	started time.Time

	mu        sync.Mutex
	closed    bool
	closing   chan struct{}
	waiters   waitQueue
	delivery  deliveryState
	approvals approvalState
	// The current prompt or turn of each session whose client names it.
	prompts map[string]string
	// A dropped background connection may be a killed client or just a
	// network break. Any new activity cancels its shorter idle deadline.
	disconnected map[string]time.Time
	monitors     map[string]*sessionMonitor
	// A disconnected owner may resume only its own monitor. A nil entry
	// fences an ended session until a new offer; absent after host restart.
	monitorOwners map[string]*sessionMonitor
	// goingOffline: sessions that called go_offline; their next Stop ends them as SessionEnd does.
	goingOffline map[string]bool
	// heldStop: sessions whose running turn goes on because its Stop was held.
	heldStop map[string]bool
	// inEvent is the session whose own hook event runs now: its background waits,
	// which an Antigravity event leaves open, deliver nothing meanwhile.
	inEvent   string
	launchers map[string]*api.Watch
	launches  map[string]*projectLaunch
	peers     peerWatches
	events    eventQueue
	stalls    stallState
	// receipts: for a message that a link sent or asked about, what tells that link how it ends.
	receipts map[string][]func(state string)
	usage    usageState
	// turns: the links that watch what sessions say at the end of a turn.
	chat  map[*api.Watch]bool
	turns map[*api.Watch]bool
	// frames: for each session with a link, the frame of its last SessionStart there, or the link alone (late).
	frames map[string]api.Frame
}

// New starts with offline profiles. Only fresh client activity establishes presence.
// It undoes first what the last host could not (undoKept) and knows which turns the user stopped.
func New(o Options) (*Agents, error) {
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Logger == nil {
		o.Logger = log.Default()
	}
	a := &Agents{
		o:             o,
		started:       o.Clock.Now(),
		storage:       conversationStore{store: o.Store, hook: &o.Contract.Hook, logger: o.Logger},
		closing:       make(chan struct{}),
		waiters:       waitQueue{},
		frames:        map[string]api.Frame{},
		prompts:       map[string]string{},
		disconnected:  map[string]time.Time{},
		monitors:      map[string]*sessionMonitor{},
		monitorOwners: map[string]*sessionMonitor{},
		goingOffline:  map[string]bool{},
		chat:          map[*api.Watch]bool{},
		turns:         map[*api.Watch]bool{},
		heldStop:      map[string]bool{},
		receipts:      map[string][]func(string){},
	}
	a.approvals = newApprovalState(&a.o, &a.storage)
	a.approvals.changed = a.approvalChanged
	a.delivery = newDeliveryState(&a.o, &a.storage)
	// What they wait for was only in memory.
	a.dropStalls(goneEnded, "state != 'replacing'")
	if err := a.delivery.undoKept(); err != nil {
		return nil, err
	}
	if err := a.approvals.restoreQuestions(); err != nil {
		return nil, err
	}
	if err := a.restoreEvents(); err != nil {
		return nil, err
	}
	if err := a.startUsage(); err != nil {
		return nil, err
	}
	if err := a.delivery.restoreInterruptions(); err != nil {
		return nil, err
	}
	a.notifyEvents()
	return a, nil
}

// Register adds the direct-message tools and the hook handler to srv.
func (a *Agents) Register(srv *api.Server) {
	srv.Register("peers", a.locked(api.Tool(peersArgs{}, a.toolPeers)))
	srv.Register("send", a.locked(api.Tool(sendArgs{ExpectsReply: true}, a.toolSend)))
	srv.Register("read", a.locked(api.Tool(readArgs{Count: 10}, a.toolRead)))
	srv.Register("reply", a.locked(api.Tool(replyArgs{ExpectsReply: true}, a.toolReply)))
	srv.Register("broadcast", a.locked(api.Tool(broadcastArgs{}, a.toolBroadcast)))
	srv.Register("set_profile", a.locked(api.Tool(profileArgs{}, a.toolSetProfile)))
	srv.Register("go_offline", a.locked(api.Tool(goOfflineArgs{}, a.toolGoOffline)))
	srv.Register("assign_task", a.locked(api.Tool(assignTaskArgs{}, a.toolAssignTask)))
	srv.Register("report_task", a.locked(api.Tool(reportTaskArgs{}, a.toolReportTask)))
	srv.Register("save_handoff", a.locked(api.Tool(saveHandoffArgs{}, a.toolSaveHandoff)))
	srv.Register("read_handoff", a.locked(api.Tool(readHandoffArgs{}, a.toolReadHandoff)))
	srv.Register("call_user", a.locked(api.Tool(callUserArgs{}, a.toolCallUser)))
	srv.SetHook(a.Hook)
	srv.SetPeerWatch(a.watchPeers)
	srv.SetProjects(a)
	srv.SetChatWatch(a.watchChat)
	srv.SetRecovery(a.chatHistory, a.requestStates)
	srv.SetEventWatch(a.watchEvents)
	srv.SetInterrupt(a.interruptTurn)
	srv.SetTurnWatch(a.watchTurns)
	srv.SetApprovalWatch(a.watchApprovals)
	srv.SetApprove(a.approve)
	srv.SetStallWatch(a.watchStalls)
	srv.SetAnswerStall(a.answerStall)
	srv.SetUsage(a.usageOf)
}

func (a *Agents) locked(fn api.ToolFunc) api.ToolFunc {
	return func(c api.Call) (any, error) {
		a.mu.Lock()
		defer a.unlockAndNotifyPeers()
		return fn(c)
	}
}

// OnlineSessions counts the sessions that are not offline; an idle or working
// session without activity past the stale limit counts as offline, as the next
// hook would mark it.
func (a *Agents) OnlineSessions() (int, error) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	now := a.o.Clock.Now()
	if err := a.expireMonitors(now); err != nil {
		return 0, err
	}
	where, args := a.sessionExpiry(now).Condition()
	var n int
	err := a.storage.db().QueryRowContext(bg, "SELECT COUNT(*) FROM session_runtime WHERE status != 'offline' AND NOT ("+where+")", args...).Scan(&n)
	return n, err
}

// Health is the agents' part of GET /health: {"sessions": {"online": n}}.
func (a *Agents) Health() map[string]any {
	n, err := a.OnlineSessions()
	if err != nil {
		a.o.Logger.Printf("health: count sessions: %v", err)
		return nil
	}
	return map[string]any{"sessions": map[string]any{"online": n}}
}

// Close ends every held wait (host shutting down); later waits end at once.
func (a *Agents) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.closed {
		a.peers.stopTimer()
		a.events.stopTimer()
		for _, p := range a.launches {
			p.timer.Stop()
		}
		a.closed = true
		for id := range a.monitors {
			a.forgetMonitor(id)
		}
		close(a.closing)
	}
}

func (a *Agents) logErr(what string, err error) {
	if err != nil {
		a.o.Logger.Printf("agents: %s: %v", what, err)
	}
}

// introduce: the SessionStart introduction, who this session is and which other sessions are online now.
func (a *Agents) introduce(sessionID string, compacted bool) (string, error) {
	h := a.o.Contract.Hook
	self, err := getSession(a.storage.db(), sessionID)
	if err != nil {
		return "", err
	}
	online, err := a.storage.listPeers(sessionID)
	if err != nil {
		return "", err
	}
	lines := []string{fmt.Sprintf("%s This conversation is %s (%s) on n2n-nexus, where AI sessions can message each other.", h.Texts.NoticePrefix, self.Name, self.ID)}
	if n := len(online); n == 0 {
		lines = append(lines, "No other AI sessions are online.")
	} else {
		verb := "s are"
		if n == 1 {
			verb = " is"
		}
		lines = append(lines, fmt.Sprintf("%d other AI session%s online:", n, verb))
		for i, p := range online {
			if i == h.Limits.NotifyListLimit {
				break
			}
			line := fmt.Sprintf("- %s (%s), %s, %s", displayName(p.Name, p.machineName(), p.Title), p.ID, p.Client, p.Status)
			if p.Cwd != "" {
				line += ", " + p.Cwd
			}
			if p.Note != "" {
				line += ": " + p.Note
			}
			lines = append(lines, line)
		}
		if n > h.Limits.NotifyListLimit {
			lines = append(lines, fmt.Sprintf("- ...and %d more", n-h.Limits.NotifyListLimit))
		}
		lines = append(lines, h.Texts.StatusNote)
	}
	if self.Client == web {
		lines = append(lines, h.Texts.WebInstructions)
	} else {
		lines = append(lines, h.Texts.SessionStartClosing, h.Texts.CollaborationRules)
		// A compacted conversation has told its user already.
		if !compacted {
			waiting, err := a.storage.waitingHandoffs(sessionID)
			if err != nil {
				return "", err
			}
			if waiting != "" {
				lines = append(lines, waiting)
			}
		}
	}
	return strings.Join(lines, "\n"), nil
}

// contextOutput is what a hook prints to add text to the conversation: Antigravity
// injects it as a system message step, the other clients read additionalContext.
func contextOutput(client, event, text string) map[string]any {
	if text == "" {
		return nil
	}
	if client == "antigravity" {
		return map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]any{"systemMessage": text}}}}
	}
	return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": text}}
}

// blockOutput is what a Stop hook prints to continue the turn with reason.
func blockOutput(client, reason string) map[string]any {
	if client == "antigravity" {
		return map[string]any{"decision": "continue", "reason": reason}
	}
	return map[string]any{"decision": "block", "reason": reason}
}
