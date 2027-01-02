// Package protocol loads the embedded contract (contract/*.json): the tool
// definitions with their compiled input and output schemas, and the hook
// constants shared with the TypeScript clients.
package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"nexus/contract"
)

// Tool is one entry of contract/tools.json.
type Tool struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Meta is for the client. Claude Code shows a model a tool's description only when it looks for the tool,
	// unless anthropic/alwaysLoad says that the model has to know it before.
	Meta                map[string]any `json:"_meta"`
	Annotations         map[string]any `json:"annotations"`
	InputSchema         map[string]any `json:"inputSchema"`
	OutputSchema        map[string]any `json:"outputSchema"`
	PublishOutputSchema bool           `json:"publishOutputSchema"`

	input  *jsonschema.Schema
	output *jsonschema.Schema
}

// Definition is the tool as GET /api/tools lists it.
func (t *Tool) Definition() map[string]any {
	def := map[string]any{
		"name":        t.Name,
		"title":       t.Title,
		"description": t.Description,
		"inputSchema": t.InputSchema,
		"annotations": t.Annotations,
	}
	if t.Meta != nil {
		def["_meta"] = t.Meta
	}
	if t.PublishOutputSchema {
		def["outputSchema"] = t.OutputSchema
	}
	return def
}

// ValidateArgs checks call arguments against the input schema; the error text is for the caller.
func (t *Tool) ValidateArgs(args json.RawMessage) error {
	return validate(t.input, args)
}

// ValidateResult checks a handler result against the output schema; a failure is a host defect.
func (t *Tool) ValidateResult(result json.RawMessage) error {
	return validate(t.output, result)
}

func validate(schema *jsonschema.Schema, raw json.RawMessage) error {
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if err := schema.Validate(value); err != nil {
		var verr *jsonschema.ValidationError
		if errors.As(err, &verr) {
			// Drop the "jsonschema validation failed with '<schema url>'" header; keep the "- at '/x': ..." lines.
			lines := strings.Split(strings.TrimSpace(verr.Error()), "\n")
			if len(lines) > 1 {
				lines = lines[1:]
			}
			for i, line := range lines {
				lines[i] = strings.TrimPrefix(strings.TrimSpace(line), "- ")
			}
			return fmt.Errorf("%s", strings.Join(lines, "; "))
		}
		return err
	}
	return nil
}

// Contract is the loaded contract.
type Contract struct {
	Version int
	Tools   []*Tool
	byName  map[string]*Tool
	Hook    Hook
}

// Tool returns the named tool, or nil.
func (c *Contract) Tool(name string) *Tool { return c.byName[name] }

// DiscoveryDatagram is the LAN discovery query as sent: discoveryQuery padded
// with spaces to discoveryQueryBytes, so that no reply is longer than it.
func (h Hook) DiscoveryDatagram() string {
	return h.DiscoveryQuery + strings.Repeat(" ", max(0, h.DiscoveryQueryBytes-len(h.DiscoveryQuery)))
}

// ClientName: name has the form of a client name (schemas.clientName).
func (h *Hook) ClientName(name string) bool { return h.clientName.MatchString(name) }

// DirectClient: name is that of a direct client, a program that calls the host
// itself: any client name but those of the hook clients.
func (h *Hook) DirectClient(name string) bool {
	return h.ClientName(name) && !slices.Contains(h.Clients, name)
}

// Hook mirrors contract/hook.json.
type Hook struct {
	ContractVersion int `json:"contractVersion"`
	// Clients are the hook clients: other programs, connected through their hooks and the npm adapter.
	Clients []string `json:"clients"`
	// WebExtensionID is the Chrome extension that may open /api/link from a browser.
	WebExtensionID      string `json:"webExtensionId"`
	MCPServerName       string `json:"mcpServerName"`
	DiscoveryQuery      string `json:"discoveryQuery"`
	DiscoveryQueryBytes int    `json:"discoveryQueryBytes"`
	BackgroundWaitEvent string `json:"backgroundWaitEvent"`
	WakeResultEvent     string `json:"wakeResultEvent"`
	Timing              struct {
		ListenWaitMs          int64 `json:"listenWaitMs"`
		HookTimeoutSec        int64 `json:"hookTimeoutSec"`
		WaitHookTimeoutSec    int64 `json:"waitHookTimeoutSec"`
		WakePromptWindowMs    int64 `json:"wakePromptWindowMs"`
		ToolUseBindingTtlMs   int64 `json:"toolUseBindingTtlMs"`
		MessageTtlMs          int64 `json:"messageTtlMs"`
		IdleSubscriptionTtlMs int64 `json:"idleSubscriptionTtlMs"`
		SessionExpiryMs       int64 `json:"sessionExpiryMs"`
		StaleSessionMs        int64 `json:"staleSessionMs"`
		AssignmentAcceptMs    int64 `json:"assignmentAcceptMs"`
		StallQuietMs          int64 `json:"stallQuietMs"`
		CallRunningMs         int64 `json:"callRunningMs"`
	} `json:"timing"`
	Limits struct {
		MaxMessageChars  int `json:"maxMessageChars"`
		MaxTurnTextChars int `json:"maxTurnTextChars"`
		MaxNoteChars     int `json:"maxNoteChars"`
		MaxTitleChars    int `json:"maxTitleChars"`
		PreviewChars     int `json:"previewChars"`
		NotifyListLimit  int `json:"notifyListLimit"`
		NotifyTextChars  int `json:"notifyTextChars"`
		MaxHostnameChars int `json:"maxHostnameChars"`
	} `json:"limits"`
	Texts struct {
		NoticePrefix            string `json:"noticePrefix"`
		StatusNote              string `json:"statusNote"`
		WebInstructions         string `json:"webInstructions"`
		SessionStartClosing     string `json:"sessionStartClosing"`
		CollaborationRules      string `json:"collaborationRules"`
		HandoffsWaiting         string `json:"handoffsWaiting"`
		MessageTrustNote        string `json:"messageTrustNote"`
		TaskAssignmentNote      string `json:"taskAssignmentNote"`
		PeersHint               string `json:"peersHint"`
		AssignedNotListening    string `json:"assignedNotListening"`
		AssignmentNotAccepted   string `json:"assignmentNotAccepted"`
		TaskCancelled           string `json:"taskCancelled"`
		TaskReassigned          string `json:"taskReassigned"`
		TaskExpired             string `json:"taskExpired"`
		MessageHeader           string `json:"messageHeader"`
		MessageEnd              string `json:"messageEnd"`
		MessageReplyTo          string `json:"messageReplyTo"`
		MessageReplyToBroadcast string `json:"messageReplyToBroadcast"`
		BroadcastHeader         string `json:"broadcastHeader"`
		BroadcastToAll          string `json:"broadcastToAll"`
		BroadcastToProject      string `json:"broadcastToProject"`
		MessageCut              string `json:"messageCut"`
		WindowReplyInstruction  string `json:"windowReplyInstruction"`
		ReplyInstruction        string `json:"replyInstruction"`
		ReadRest                string `json:"readRest"`
		ReplyTool               string `json:"replyTool"`
		NoReplyMark             string `json:"noReplyMark"`
		BriefMessages           string `json:"briefMessages"`
		BriefMeeting            string `json:"briefMeeting"`
		BriefNotices            string `json:"briefNotices"`
		BriefWake               string `json:"briefWake"`
		BriefHold               string `json:"briefHold"`
		EarlierUnread           string `json:"earlierUnread"`
		MeetingNews             string `json:"meetingNews"`
		MeetingMessageHeader    string `json:"meetingMessageHeader"`
		MeetingMessageEnd       string `json:"meetingMessageEnd"`
		MeetingNotShown         string `json:"meetingNotShown"`
		MeetingEarlierUnread    string `json:"meetingEarlierUnread"`
		MeetingReadRest         string `json:"meetingReadRest"`
		MeetingClosing          string `json:"meetingClosing"`
		SentWithUnread          string `json:"sentWithUnread"`
		MeetingEnded            string `json:"meetingEnded"`
		StanceNotice            string `json:"stanceNotice"`
		ApproversChanged        string `json:"approversChanged"`
		ConsensusDecision       string `json:"consensusDecision"`
		SeatSender              string `json:"seatSender"`
		SeatTaken               string `json:"seatTaken"`
		SeatMoved               string `json:"seatMoved"`
		SeatDecision            string `json:"seatDecision"`
		SeatOpenObjections      string `json:"seatOpenObjections"`
		SeatVeto                string `json:"seatVeto"`
		AiConsensus             string `json:"aiConsensus"`
		AiConsensusLost         string `json:"aiConsensusLost"`
		ProposedEnd             string `json:"proposedEnd"`
		StanceReminder          string `json:"stanceReminder"`
		StanceWaiting           string `json:"stanceWaiting"`
		NoAgentSessionError     string `json:"noAgentSessionError"`
		SubagentError           string `json:"subagentError"`
		ApprovalDenied          string `json:"approvalDenied"`
		ApprovalDeniedWith      string `json:"approvalDeniedWith"`
		CallUserSent            string `json:"callUserSent"`
		CallUserOptions         string `json:"callUserOptions"`
		CallUserOneOption       string `json:"callUserOneOption"`
		CallUserNoOptions       string `json:"callUserNoOptions"`
		CallUserAlready         string `json:"callUserAlready"`
		CallUserRegistered      string `json:"callUserRegistered"`
		CallUserForTask         string `json:"callUserForTask"`
		CallUserInMeeting       string `json:"callUserInMeeting"`
		CallDoneNoText          string `json:"callDoneNoText"`
		CallUserChecked         string `json:"callUserChecked"`
		CallNoPhone             string `json:"callNoPhone"`
		CallDnd                 string `json:"callDnd"`
		CallAboutWork           string `json:"callAboutWork"`
		CallUnreachable         string `json:"callUnreachable"`
		CallReceived            string `json:"callReceived"`
		CallAnswered            string `json:"callAnswered"`
		CallBusy                string `json:"callBusy"`
		CallMissed              string `json:"callMissed"`
		CallDeclined            string `json:"callDeclined"`
		CallUserDone            string `json:"callUserDone"`
		CallUserNotAsked        string `json:"callUserNotAsked"`
		CallWaitsFor            string `json:"callWaitsFor"`
		CallUndecided           string `json:"callUndecided"`
		CallUnnamed             string `json:"callUnnamed"`
		CallSessionExited       string `json:"callSessionExited"`
		StallPoke               string `json:"stallPoke"`
		StallRescue             string `json:"stallRescue"`
		StallStopped            string `json:"stallStopped"`
		StallReplace            string `json:"stallReplace"`
		StallApprovalCall       string `json:"stallApprovalCall"`
		StallQuotaCall          string `json:"stallQuotaCall"`
		StallQuotaResetCall     string `json:"stallQuotaResetCall"`
		StallCommandCall        string `json:"stallCommandCall"`
		StallSilentCall         string `json:"stallSilentCall"`
		WaiterReminder          string `json:"waiterReminder"`
	} `json:"texts"`
	Schemas struct {
		ClientName struct {
			Pattern string `json:"pattern"`
		} `json:"clientName"`
	} `json:"schemas"`
	clientName *regexp.Regexp
}

// Load parses and compiles the embedded contract.
func Load() (*Contract, error) {
	var tools struct {
		ContractVersion int     `json:"contractVersion"`
		Tools           []*Tool `json:"tools"`
	}
	if err := json.Unmarshal(contract.ToolsJSON, &tools); err != nil {
		return nil, fmt.Errorf("contract/tools.json: %w", err)
	}
	c := &Contract{Version: tools.ContractVersion, Tools: tools.Tools, byName: map[string]*Tool{}}
	if err := json.Unmarshal(contract.HookJSON, &c.Hook); err != nil {
		return nil, fmt.Errorf("contract/hook.json: %w", err)
	}
	if c.Hook.ContractVersion != c.Version {
		return nil, fmt.Errorf("contract version mismatch: tools.json %d, hook.json %d", c.Version, c.Hook.ContractVersion)
	}
	compiler := jsonschema.NewCompiler()
	for _, t := range c.Tools {
		var err error
		if t.input, err = compile(compiler, t.Name+"/input", t.InputSchema); err != nil {
			return nil, err
		}
		if t.output, err = compile(compiler, t.Name+"/output", t.OutputSchema); err != nil {
			return nil, err
		}
		c.byName[t.Name] = t
	}
	var err error
	if c.Hook.clientName, err = regexp.Compile(c.Hook.Schemas.ClientName.Pattern); err != nil {
		return nil, fmt.Errorf("contract/hook.json: %w", err)
	}
	return c, nil
}

func compile(compiler *jsonschema.Compiler, id string, schema map[string]any) (*jsonschema.Schema, error) {
	url := "contract:///" + id + ".json"
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if err := compiler.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("schema %s: %w", id, err)
	}
	s, err := compiler.Compile(url)
	if err != nil {
		return nil, fmt.Errorf("schema %s: %w", id, err)
	}
	return s, nil
}

// StripArgs drops object keys the input schema does not declare, at every
// level, as zod strips unknown keys. Objects whose schema sets
// additionalProperties (strict objects, records) are left for validation.
// Without this, Go's case-insensitive JSON decoding would let an undeclared
// "Name" or "NewId" fill a declared field.
func (t *Tool) StripArgs(raw json.RawMessage) (json.RawMessage, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return json.Marshal(strip(t.InputSchema, value))
}

func strip(schema map[string]any, value any) any {
	switch v := value.(type) {
	case map[string]any:
		props, hasProps := schema["properties"].(map[string]any)
		_, hasAdditional := schema["additionalProperties"]
		for key, item := range v {
			sub, declared := props[key].(map[string]any)
			if hasProps && !declared && !hasAdditional {
				delete(v, key)
				continue
			}
			if declared {
				v[key] = strip(sub, item)
			}
		}
		return v
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				v[i] = strip(items, item)
			}
		}
		return v
	}
	return value
}
