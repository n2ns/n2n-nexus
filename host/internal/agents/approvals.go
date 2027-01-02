package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// approvalState tracks both the tool batches counted by peers and the
// individual requests shown to watchers. All changes run under Agents.mu.
type approvalState struct {
	storage *conversationStore
	o       *Options
	batches map[string]approvalBatch
	calls   map[string]map[string]toolCall
	asked   []*approval // oldest first
	watches map[*api.Watch]bool
	// Answers given between a hook's timeout and its next request.
	outputs map[string]map[string]any
	// changed is told of each approval that opens, changes or, with a reason, closes.
	changed func(p *approval, reason string)
}

func newApprovalState(o *Options, storage *conversationStore) approvalState {
	return approvalState{
		storage: storage,
		o:       o,
		batches: map[string]approvalBatch{},
		calls:   map[string]map[string]toolCall{},
		watches: map[*api.Watch]bool{},
		outputs: map[string]map[string]any{},
	}
}

func (a *approvalState) endBatch(id string) { delete(a.batches, id) }

// Claude omits the call ID from PermissionRequest. A fingerprint identifies
// a request only if a single call is in flight when it arrives.
type approvalKey struct{ tool, digest string }
type approvalGroup struct {
	calls     map[string]bool
	pending   int
	ambiguous bool // once a pending request is ambiguous, wait for PostToolBatch
}
type approvalBatch map[approvalKey]*approvalGroup

func (a *approvalState) count(id string) int {
	total := 0
	for _, group := range a.batches[id] {
		total += group.pending
	}
	return total
}

func (a *approvalState) observeTool(id, event string, input map[string]any) {
	name, _ := input["tool_name"].(string)
	call, _ := input["tool_use_id"].(string)
	batch := a.batches[id]
	switch event {
	case "PostToolBatch":
		a.endBatch(id)
		return
	case "PostToolUse", "PostToolUseFailure":
		// An approval may edit the arguments. Match the original call ID.
		if call != "" {
			for key, group := range batch {
				if group.calls[call] && (name == "" || name == key.tool) {
					delete(group.calls, call)
					if len(group.calls) == 0 && !group.ambiguous {
						delete(batch, key)
					}
					break
				}
			}
		}
		return
	}
	digest, _ := input["tool_input_digest"].(string)
	if len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" {
		digest = ""
	}
	key := approvalKey{name, digest}
	if batch == nil {
		batch = approvalBatch{}
		a.batches[id] = batch
	}
	group := batch[key]
	if group == nil {
		group = &approvalGroup{calls: make(map[string]bool)}
		batch[key] = group
	}
	if event == "PreToolUse" {
		group.calls[call] = true
	} else if event == "PermissionRequest" {
		group.pending++
	}
	if group.pending > 0 && (group.pending > 1 || len(group.calls) != 1 || group.calls[""] || name == "" || digest == "") {
		group.ambiguous = true
	}
}

// Why an approval is no longer open (watchApprovals in contract/errors.json).
const (
	goneAnswered = "answered"
	goneComputer = "computer"
	goneExpired  = "expired"
	gone         = "gone"
)

const (
	// approvalGrace is how long a hook whose request ran out has to ask again before it counts as gone.
	approvalGrace = time.Minute
	// hookEnd: a hook ends its last request this long before the limit of its client, or a little earlier.
	hookEnd = 20 * time.Second
)

// approval is what a session asks its user (Approval in contract/errors.json). The links that
// watch encode it later, so what they were given is never changed.
type approval struct {
	ID        string      `json:"id"`
	Session   string      `json:"session"`
	Name      string      `json:"name"`
	Title     string      `json:"title"`
	Machine   turnMachine `json:"machine"`
	Cwd       string      `json:"cwd"`
	AskedAt   string      `json:"askedAt"`
	Kind      string      `json:"kind"`
	Via       string      `json:"via"`
	Tool      string      `json:"tool"`
	Input     any         `json:"input,omitempty"`
	Truncated bool        `json:"truncated"`
	Questions []question  `json:"questions,omitempty"`

	asked time.Time
	call  toolCall
	// callID is the tool call of a question that is answered with a message.
	callID string
	// hook is the request that waits for the answer; nil for such a question.
	hook *waiter
}

type question struct {
	Question    string           `json:"question"`
	Header      string           `json:"header"`
	Options     []questionOption `json:"options"`
	MultiSelect bool             `json:"multiSelect"`
	number      int
}

type questionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// toolCall tells the calls of a session apart as far as a PermissionRequest does, which has no call ID.
type toolCall struct{ agent, tool, digest string }

func toolCallOf(agent string, input map[string]any) toolCall {
	tool, _ := input["tool_name"].(string)
	digest, _ := input["tool_input_digest"].(string)
	return toolCall{agent, tool, digest}
}

// watchApprovals sends what is open, then each change to it. Agents.mu orders both.
func (a *Agents) watchApprovals(w *api.Watch) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	open := make([]approval, len(a.approvals.asked))
	for i, p := range a.approvals.asked {
		open[i] = *p
	}
	w.Snapshot(map[string]any{"approvals": open})
	a.approvals.watches[w] = true
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.approvals.watches, w)
	}, nil
}

func (a *approvalState) publishApproval(p *approval, reason string) {
	change := map[string]any{"upsert": []approval{}, "removed": []any{}}
	if reason == "" {
		change["upsert"] = []approval{*p}
	} else {
		change["removed"] = []any{map[string]any{"id": p.ID, "reason": reason}}
	}
	for w := range a.watches {
		w.Delta(change)
	}
	a.changed(p, reason)
}

// openApproval makes what a hook brought in input.approval an open approval of s (mu held).
func (a *approvalState) openApproval(s *session, id string, input map[string]any, call toolCall) (*approval, error) {
	p := &approval{}
	raw, err := json.Marshal(input["approval"])
	if err == nil {
		err = json.Unmarshal(raw, p)
	}
	if err != nil || p.Kind == "" || p.Tool == "" {
		return nil, api.Errorf("Invalid hook request: input.approval must be as schemas.approval in hook.json")
	}
	if id == "" {
		id = uuid.NewString()
	}
	for i := range p.Questions {
		p.Questions[i].number = i
	}
	p.asked = a.o.Clock.Now()
	p.ID, p.Session, p.Name, p.Title, p.Cwd = id, s.ID, s.Name, s.Title, s.Cwd
	p.Machine = turnMachine{s.Hostname, s.Platform, s.Environment}
	p.AskedAt = store.Local(store.ISO(p.asked))
	p.call = call
	a.asked = append(a.asked, p)
	a.publishApproval(p, "")
	return p, nil
}

func (a *approvalState) findApproval(id string) *approval {
	if i := slices.IndexFunc(a.asked, func(p *approval) bool { return p.ID == id }); i >= 0 {
		return a.asked[i]
	}
	return nil
}

// closeApproval takes p back everywhere and gives out to its hook. One that is about to ask
// again finds it in outputs (mu held).
func (a *approvalState) closeApproval(p *approval, reason string, out map[string]any) {
	a.asked = slices.DeleteFunc(a.asked, func(x *approval) bool { return x == p })
	if p.hook == nil {
		_, err := a.storage.db().ExecContext(bg, "DELETE FROM open_questions WHERE id = ?", p.ID)
		if err != nil {
			a.o.Logger.Printf("agents: open question: %v", err)
		}
	}
	a.publishApproval(p, reason)
	if p.hook != nil && !p.hook.finish(out) {
		a.outputs[p.ID] = out
	}
}

func (a *approvalState) closeApprovals(reason string, match func(*approval) bool) {
	for _, p := range slices.Clone(a.asked) {
		if match(p) {
			a.closeApproval(p, reason, map[string]any{"gone": true})
		}
	}
}

// dropApprovals: the session has ended or is not there any more (mu held).
func (a *approvalState) dropApprovals(id string) {
	a.endBatch(id)
	delete(a.calls, id)
	a.closeApprovals(gone, func(p *approval) bool { return p.Session == id })
}

// permission holds a PermissionRequest of Claude Code until the user answers on a phone, or an
// event shows that the user answered at the computer (mu held).
func (a *Agents) permission(ctx context.Context, id, agentID string, input map[string]any, now time.Time) (map[string]any, *waiter, error) {
	s, err := getSession(a.storage.db(), id)
	if err != nil || s == nil {
		return nil, nil, err
	}
	if s.HasRuntime && s.Status == "offline" && s.StaleFrom == "" {
		return map[string]any{"gone": true}, nil, nil
	}
	if _, err := a.machineOf(input); err != nil {
		return nil, nil, err
	}
	if err := a.storage.refresh(s, now); err != nil {
		return nil, nil, err
	}
	// Its dialog is open, so it works, also when this host started only now.
	if agentID == "" && (!s.HasRuntime || s.Status == "offline") {
		if err := a.storage.setStatus(id, "working"); err != nil {
			return nil, nil, err
		}
	}
	approvalID, _ := input["approval_id"].(string)
	if out, ok := a.approvals.outputs[approvalID]; ok {
		delete(a.approvals.outputs, approvalID)
		return out, nil, nil
	}
	p := a.approvals.findApproval(approvalID)
	if p == nil {
		if agentID == "" {
			a.approvals.observeTool(id, "PermissionRequest", input)
		}
		if p, err = a.approvals.openApproval(s, approvalID, input, toolCallOf(agentID, input)); err != nil {
			return nil, nil, err
		}
	}
	return nil, a.holdPermission(ctx, p), nil
}

func (a *Agents) holdPermission(ctx context.Context, p *approval) *waiter {
	if p.hook != nil {
		p.hook.finish(nil) // the hook asks anew after a broken connection
	}
	w := &waiter{session: p.Session, done: make(chan struct{})}
	p.hook = w
	leave := func(reason string) {
		if p.hook == w && a.approvals.findApproval(p.ID) == p {
			a.approvals.closeApproval(p, reason, nil)
			delete(a.approvals.outputs, p.ID)
		}
	}
	w.onTimeout = func() {
		w.finish(map[string]any{"approval_id": p.ID, "timeout": true})
		time.AfterFunc(approvalGrace, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			leave(gone)
			if p.hook == w {
				delete(a.approvals.outputs, p.ID)
			}
		})
	}
	// Claude Code ended the hook: the user refused at the computer or stopped the turn, or its time is over.
	w.onAbort = func() {
		w.finish(nil)
		limit := time.Duration(a.o.Contract.Hook.Timing.WaitHookTimeoutSec)*time.Second - hookEnd
		if a.o.Clock.Now().Sub(p.asked) >= limit {
			leave(goneExpired)
		} else {
			leave(gone)
		}
	}
	if ctx.Err() != nil {
		w.onAbort()
	} else if a.closed {
		w.onTimeout()
	}
	return w
}

// settle takes back the approvals that an event of Claude Code shows as answered at the
// computer: the call has run, its batch is over, or the turn has ended (mu held).
func (a *approvalState) settle(id, agentID, event string, input map[string]any) {
	callID, _ := input["tool_use_id"].(string)
	calls := a.calls[id]
	switch event {
	case "PreToolUse":
		if callID == "" {
			return
		}
		if calls == nil {
			calls = map[string]toolCall{}
			a.calls[id] = calls
		}
		calls[callID] = toolCallOf(agentID, input)
	case "PostToolUse", "PostToolUseFailure":
		call, ok := calls[callID]
		if !ok {
			return
		}
		delete(calls, callID)
		if i := slices.IndexFunc(a.asked, func(p *approval) bool { return p.Session == id && p.call == call }); i >= 0 {
			a.closeApproval(a.asked[i], goneComputer, map[string]any{"gone": true})
		}
	case "PostToolBatch", "Stop":
		for callID, call := range calls {
			if call.agent == agentID {
				delete(calls, callID)
			}
		}
		a.closeApprovals(goneComputer, func(p *approval) bool { return p.Session == id && p.call.agent == agentID })
	}
}

// approve answers an approval from a link (approve in contract/errors.json).
func (a *Agents) approve(phone bool, id string, allow bool, message string, answers map[string]string) (int, any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	refuse := func(status int, text string) (int, any) {
		return status, map[string]any{"ok": false, "error": text}
	}
	p := a.approvals.findApproval(id)
	switch {
	case p == nil:
		return refuse(410, "This request is answered, withdrawn, expired or unknown")
	case p.Via != "approve":
		return refuse(400, "Answer this question with send to its session")
	case p.Kind == "question" && allow && len(answers) == 0:
		return refuse(400, "A question needs answers")
	}
	if phone {
		a.usedPhone()
	}
	// The session sees it as the result of its call, so it has to say who refused and whose words these are.
	if !allow && message != "" {
		message = fmt.Sprintf(a.o.Contract.Hook.Texts.ApprovalDeniedWith, message)
	} else if !allow {
		message = a.o.Contract.Hook.Texts.ApprovalDenied
	}
	answer := map[string]any{"allow": allow}
	if message != "" {
		answer["message"] = message
	}
	if len(answers) > 0 {
		answer["answers"] = answers
	}
	a.approvals.closeApproval(p, goneAnswered, map[string]any{"approval": answer})
	return 200, map[string]any{"ok": true}
}

// ask opens the questions of a Codex tool call, which goes on without the answers (mu held).
func (a *approvalState) ask(id string, input map[string]any) error {
	s, err := getSession(a.storage.db(), id)
	if err != nil || s == nil {
		return err
	}
	p, err := a.openApproval(s, "", input, toolCall{})
	if err != nil {
		return err
	}
	p.callID, _ = input["tool_use_id"].(string)
	return a.keepQuestion(p)
}

// keepQuestion saves an open question for a restart of the host (mu held).
func (a *approvalState) keepQuestion(p *approval) error {
	numbers := make([]int, len(p.Questions))
	for i, q := range p.Questions {
		numbers[i] = q.number
	}
	var input []byte
	questions, err := json.Marshal(p.Questions)
	if err == nil && p.Input != nil {
		input, err = json.Marshal(p.Input)
	}
	if err != nil {
		return err
	}
	left, err := json.Marshal(numbers)
	if err != nil {
		return err
	}
	_, err = a.storage.db().ExecContext(bg, `
		INSERT INTO open_questions (id, session_id, call_id, asked_at, tool, input, questions, numbers) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
		ON CONFLICT (id) DO UPDATE SET questions = ?7, numbers = ?8`,
		p.ID, p.Session, p.callID, store.ISO(p.asked), p.Tool, string(input), string(questions), string(left))
	return err
}

// restoreQuestions opens again what was open when the host stopped.
func (a *approvalState) restoreQuestions() error {
	rows, err := a.storage.db().QueryContext(bg, `
		SELECT q.id, s.id, s.name, s.title, s.hostname, s.platform, s.environment, s.cwd, q.call_id, q.asked_at, q.tool, q.input, q.questions, q.numbers
		FROM open_questions q JOIN session_states s ON s.id = q.session_id ORDER BY q.asked_at, q.rowid`)
	a.asked, err = store.Append(a.asked, rows, err, func(rows *sql.Rows) (*approval, error) {
		p := &approval{Kind: "question", Via: "say"}
		var input, questions, left string
		if err := rows.Scan(&p.ID, &p.Session, &p.Name, &p.Title, &p.Machine.Hostname, &p.Machine.Platform, &p.Machine.Environment, &p.Cwd, &p.callID, &p.AskedAt, &p.Tool, &input, &questions, &left); err != nil {
			return nil, err
		}
		p.AskedAt = store.Local(p.AskedAt)
		p.Truncated = input == ""
		if !p.Truncated {
			if err := json.Unmarshal([]byte(input), &p.Input); err != nil {
				return nil, err
			}
		}
		var numbers []int
		if err := json.Unmarshal([]byte(left), &numbers); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(questions), &p.Questions); err != nil {
			return nil, err
		}
		for i := range p.Questions {
			p.Questions[i].number = numbers[i]
		}
		return p, nil
	})
	return err
}

// dropLostQuestions: a session that has not been heard of since the host started some time ago
// ended while there was none (mu held).
func (a *approvalState) dropLostQuestions() error {
	for _, p := range slices.Clone(a.asked) {
		s, err := getSession(a.storage.db(), p.Session)
		if err != nil {
			return err
		}
		if s == nil || !s.HasRuntime {
			a.dropApprovals(p.Session)
		}
	}
	return nil
}

// answeredAtComputer takes back the questions that a Codex prompt answers: input.answered_questions
// has the tool call and the number of each. Codex shows them only until the turn ends. After that
// the user answers with an ordinary prompt (mu held).
func (a *approvalState) answeredAtComputer(id string, woken bool, input map[string]any) error {
	answered, _ := input["answered_questions"].([]any)
	if len(answered) == 0 && !woken {
		s, err := getSession(a.storage.db(), id)
		if err != nil {
			return err
		}
		if s != nil && s.Status != "working" {
			a.closeApprovals(goneComputer, func(p *approval) bool { return p.Session == id && p.hook == nil })
		}
	}
	for _, raw := range answered {
		q, _ := raw.(map[string]any)
		callID, _ := q["tool_use_id"].(string)
		number, _ := q["question"].(float64)
		i := slices.IndexFunc(a.asked, func(p *approval) bool { return p.Session == id && p.hook == nil && p.callID == callID })
		if callID == "" || i < 0 {
			continue
		}
		p := a.asked[i]
		left := slices.DeleteFunc(slices.Clone(p.Questions), func(q question) bool { return q.number == int(number) })
		if len(left) == 0 {
			a.closeApproval(p, goneComputer, nil)
		} else if len(left) < len(p.Questions) {
			p.Questions = left
			if err := a.keepQuestion(p); err != nil {
				return err
			}
			a.publishApproval(p, "")
		}
	}
	return nil
}

// saidTo: the user's program sent the session a message, which answers what it asked that way (mu held).
func (a *approvalState) saidTo(from *session, to string) {
	if a.o.Contract.Hook.DirectClient(from.Client) && from.Client != web {
		a.closeApprovals(goneAnswered, func(p *approval) bool { return p.Session == to && p.hook == nil })
	}
}
