// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// session/request_permission, shared by the ACP drivers. Observed OpenCode v1.18.30 options:
//
//	once / allow_once, always / allow_always, reject / reject_once.
//
// allow_always maps to directory-scoped permission.reply persistence, which is
// not proved no broader than Olivares SessionScope. Never select it, including
// when SessionScope is true.

type acpToolCall struct {
	ToolCallID string `json:"toolCallId"`
	Kind       string `json:"kind"`
	facts      codexApprovalFacts
	// title is the call's title as the agent sent it, trimmed: OpenCode's names the tool
	// (acpSessionTool). It is never shown; fallbackTitle is the display copy.
	title string
	// metaToolName is the toolCall's _meta.toolName: Qwen Code names there the tool it
	// registered (qwenSessionMCPCall). It is never shown.
	metaToolName string
	// vibeToolName and vibeEffectKind are the toolCall's _meta.tool_name and
	// _meta.effect_kind: Mistral Vibe names there the tool an effect runs and its kind
	// (vibeSessionMCPCall). They are never shown.
	vibeToolName    string
	vibeEffectKind  string
	securityWarning string
	questionPrompt  string
	fallbackTitle   string
	// searchesSessionFolder is set for OpenCode's glob or grep given no folder, which
	// searches the session folder (openCodeFolderSearch,).
	searchesSessionFolder bool
	// commandsDisagree is set when the input names two different commands across the
	// supported command keys (command, CommandLine, command_line, commandLine, cmd).
	// A driver whose tool's executed key was measured reads that key (OpenCode runs
	// command); for any other, which one runs is unknown and the request is refused.
	commandsDisagree bool
	// keysRepeat is set when one object of the call gives a key twice, or two keys that
	// differ only in case (jsonKeysRepeat): the facts read here may then not be the input
	// the tool runs, and the request is refused whatever the driver.
	keysRepeat bool
}

type acpRequestPermissionParams struct {
	SessionID string                     `json:"sessionId"`
	ToolCall  acpToolCall                `json:"toolCall"`
	Options   []acpPermissionOption      `json:"options"`
	Meta      map[string]json.RawMessage `json:"_meta"`
}

func isACPInteractionOption(opt acpPermissionOption) bool {
	return strings.HasPrefix(opt.Kind, "interaction_") || strings.HasPrefix(opt.OptionID, "interaction_")
}

func acpKnownPermissionKind(kind string) bool {
	switch kind {
	case acpPermissionAllowOnce, acpPermissionAllowAlways, acpPermissionRejectOnce:
		return true
	default:
		return strings.HasPrefix(kind, "interaction_")
	}
}

func acpSelectGrant(options []acpPermissionOption, dec ProviderApprovalDecision) (string, bool) {
	granted := make(map[string]bool, len(dec.Granted))
	for _, id := range dec.Granted {
		granted[id] = true
	}
	if dec.SelectedOption != "" {
		if !granted[dec.SelectedOption] {
			return "", false
		}
		for _, opt := range options {
			if opt.OptionID == dec.SelectedOption && (opt.Kind == acpPermissionAllowOnce || isACPInteractionOption(opt)) {
				return opt.OptionID, true
			}
		}
		return "", false
	}
	for _, opt := range options {
		if isACPInteractionOption(opt) {
			return "", false
		}
	}
	for _, opt := range options {
		if !granted[opt.OptionID] {
			continue
		}
		if opt.Kind == acpPermissionAllowOnce {
			return opt.OptionID, true
		}
	}
	return "", false
}

func acpInteractionOptions(options []acpPermissionOption) []ProviderApprovalOption {
	var out []ProviderApprovalOption
	for _, opt := range options {
		if !isACPInteractionOption(opt) || len(out) >= 32 {
			continue
		}
		label := cleanACPDisplayText(opt.Name, 500)
		if label == "" {
			label = cleanACPDisplayText(opt.OptionID, 128)
		}
		out = append(out, ProviderApprovalOption{ID: opt.OptionID, Label: label})
	}
	return out
}

// serveRequest runs one agent→client request handler off the pump. What the agent sends is
// the agent's choice, so a handler that fails, however it fails, is that request's failure and
// never the engine's: it is answered (a permission request with the canceled outcome, which
// refuses it; any other with an internal error) and the session goes on.
func (s *acpSession) serveRequest(id json.RawMessage, req *acpServerRequest, handle func()) {
	go func() {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			s.warn("sessions: a provider request could not be handled and was answered with an error",
				"run_ref", s.cfg.RunRef, "cause", clipCause(fmt.Sprint(p)))
			if req != nil {
				s.answer(req, acpCancelledOutcome())
				return
			}
			_ = s.conn.respondError(context.Background(), id, acpErrInternal, "this client could not handle the request")
		}()
		handle()
	}()
}

func (s *acpSession) onServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	if method == acpReqWriteTextFile && s.cfg.files != nil {
		s.serveRequest(id, nil, func() { s.writeTextFile(id, params) })
		return
	}
	if method == acpReqReadTextFile && s.advertisesReadTextFile() {
		s.serveRequest(id, nil, func() { s.readTextFile(id, params) })
		return
	}
	if method != acpReqRequestPermission {
		s.serveRequest(id, nil, func() {
			_ = s.conn.respondError(context.Background(), id, acpErrMethodNotSupported,
				"this client does not implement "+method)
		})
		return
	}
	req := newACPServerRequest(id, method)
	key := string(id)
	// OpenCode names a call's file only in its tool_call_update (observeToolCall).
	// Take that update's facts here, in the pump's order, before a later update or
	// turn can replace them.
	var call struct {
		ToolCall struct {
			ToolCallID string          `json:"toolCallId"`
			Kind       *string         `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
			Locations  json.RawMessage `json:"locations"`
		} `json:"toolCall"`
	}
	if s.driver == providerDriverOpenCode || acpGenericDriver(s.driver) {
		_ = json.Unmarshal(params, &call) // an unreadable request is refused below
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.pending[key] = req
	session, turn := s.sessionID, s.promptID
	cancellingAtArrival := turn != "" && s.cancelledTurn == turn
	recorded, hasRecorded := s.toolFacts[call.ToolCall.ToolCallID]
	// A registry agent's recorded facts stand for a request only when the request names its
	// call and nothing else: no kind, no input, no locations. A request that carries any of
	// them, even partial or unreadable, is judged on what it carries.
	if acpGenericDriver(s.driver) && (call.ToolCall.Kind != nil || len(call.ToolCall.RawInput) > 0 || len(call.ToolCall.Locations) > 0) {
		hasRecorded = false
	}
	s.mu.Unlock()
	s.serveRequest(id, req, func() {
		s.resolveServerRequest(req, key, params, session, turn, cancellingAtArrival, recorded, hasRecorded)
	})
}

func (s *acpSession) resolveServerRequest(req *acpServerRequest, key string, raw json.RawMessage, session, turn string, cancellingAtArrival bool, recorded acpToolCall, hasRecorded bool) {
	defer s.forgetServerRequest(key)

	var params acpRequestPermissionParams
	if err := json.Unmarshal(raw, &params); err != nil {
		s.warn("sessions: a provider permission request could not be read and was refused",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.answer(req, acpCancelledOutcome())
		return
	}
	for i := range params.Options {
		if params.Options[i].Kind == "" && strings.HasPrefix(params.Options[i].OptionID, "interaction_") {
			params.Options[i].Kind = params.Options[i].OptionID
		}
	}
	if why, ok := acpValidPermissionRequest(params.SessionID, params.Options, acpKnownPermissionKind); !ok {
		s.warn("sessions: a provider permission request was malformed and was refused",
			"run_ref", s.cfg.RunRef, "method", req.method, "why", why)
		s.answer(req, acpCancelledOutcome())
		return
	}
	if session == "" || params.SessionID != session {
		s.warn("sessions: a provider permission request named a foreign conversation and was refused",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.answer(req, acpCancelledOutcome())
		return
	}
	if turn == "" {
		s.warn("sessions: a provider permission request arrived with no active turn and was refused",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.answer(req, acpCancelledOutcome())
		return
	}
	if cancellingAtArrival {
		s.warn("sessions: a provider permission arrived on a turn that was already being canceled; refusing it without consulting the authority",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.refuse(req, params.Options)
		return
	}
	if s.driver == providerDriverOpenCode && !params.ToolCall.facts.Complete &&
		strings.TrimSpace(params.ToolCall.facts.CommandLine) == "" && len(params.ToolCall.facts.FilePaths) == 0 {
		// Only from an update of the same kind of tool call.
		if hasRecorded && recorded.ToolCallID == params.ToolCall.ToolCallID && recorded.Kind == params.ToolCall.Kind {
			params.ToolCall.facts = recorded.facts
		}
		// A glob or grep given no path searches the session folder (measured on 1.19.4):
		// that is the folder it reads.
		if params.ToolCall.searchesSessionFolder && len(params.ToolCall.facts.FilePaths) == 0 &&
			strings.TrimSpace(params.ToolCall.facts.CommandLine) == "" {
			params.ToolCall.facts = codexApprovalFacts{FilePaths: []string{s.workDir()}, Complete: true}
		}
	}
	// A registry agent may name only the call's id in its request (Mistral Vibe 3.1.1): the
	// tool_call update that named the call carried its kind and facts. They are joined only
	// to a request that names nothing but the call (onServerRequest), and only for that call.
	// Kimi Code's request names its tool too (kimiStreamedCall): the facts of a call under
	// another name are not this call's.
	if acpGenericDriver(s.driver) && hasRecorded && recorded.ToolCallID == params.ToolCall.ToolCallID &&
		(s.driver != providerDriverKimi || recorded.title == params.ToolCall.title) {
		params.ToolCall.Kind, params.ToolCall.facts, params.ToolCall.commandsDisagree = recorded.Kind, recorded.facts, recorded.commandsDisagree
		params.ToolCall.keysRepeat = params.ToolCall.keysRepeat || recorded.keysRepeat
		params.ToolCall.vibeToolName, params.ToolCall.vibeEffectKind = recorded.vibeToolName, recorded.vibeEffectKind
	}
	interactionOpts := acpInteractionOptions(params.Options)
	isQuestion := s.driver == providerDriverAntigravity && len(interactionOpts) > 0 &&
		params.ToolCall.Kind == "other" && !params.ToolCall.commandsDisagree && !params.ToolCall.keysRepeat &&
		strings.TrimSpace(params.ToolCall.facts.CommandLine) == "" && len(params.ToolCall.facts.FilePaths) == 0
	if params.ToolCall.keysRepeat || (acpRefusesWithoutFacts(s.driver, params.ToolCall, s.cfg.ownMCPOnly) && !isQuestion) {
		s.warn("sessions: a provider permission carried no command or path for the policy to review and was refused",
			"run_ref", s.cfg.RunRef, "method", req.method, "tool_kind", params.ToolCall.Kind,
			"tool", clipCause(strings.SplitN(params.ToolCall.ToolCallID, "__", 2)[0]), "session_mcp_configured", len(s.cfg.sessionMCP) > 0, "own_mcp_only", s.cfg.ownMCPOnly)
		s.refuse(req, params.Options)
		return
	}
	if req.answered.Load() {
		s.warn("sessions: a provider permission was already answered by a cancellation; not consulting the authority for it",
			"run_ref", s.cfg.RunRef, "method", req.method)
		return
	}
	deadline := s.cfg.ApprovalDeadline
	if deadline <= 0 {
		deadline = defaultDriverApprovalDeadline
	}
	ctx, cancel := context.WithTimeout(req.wait, deadline)
	defer cancel()

	offered := acpOfferedOptionIDs(params.Options)
	question := ""
	if len(interactionOpts) > 0 {
		question = params.ToolCall.questionPrompt
		if question == "" {
			question = params.ToolCall.fallbackTitle
		}
	}
	securityWarning := params.ToolCall.securityWarning
	if securityWarning == "" {
		securityWarning = extractAGYSecurityWarning(params.Meta)
	}
	reqKind := acpKindToolCallPermission
	if isQuestion {
		reqKind = acpKindQuestion
	}
	dec := ProviderApprovalDecision{}
	if s.cfg.Approve != nil {
		got, err := s.cfg.Approve(ctx, ProviderApprovalRequest{
			Driver: s.driver, RunRef: s.cfg.RunRef, ProfileRef: s.cfg.ProfileRef,
			ConversationID: session, TurnID: turn,
			Method: req.method, Kind: reqKind, ToolKind: clipToolKind(params.ToolCall.Kind),
			SessionTool: acpSessionTool(s.driver, params.ToolCall, s.cfg.ownMCPOnly),
			Requested:   offered,
			CommandLine: params.ToolCall.facts.CommandLine, FilePaths: params.ToolCall.facts.FilePaths,
			FactsComplete:        params.ToolCall.facts.Complete,
			SecurityWarning:      securityWarning,
			Question:             question,
			Options:              interactionOpts,
			EffectiveCommandLine: params.ToolCall.facts.EffectiveCommandLine,
			EffectiveFilePaths:   params.ToolCall.facts.EffectiveFilePaths,
		})
		if req.wait.Err() != nil {
			// An interrupt or stop answered the request, or its session closed: that
			// ended the wait, and the request has nothing left to answer.
			return
		}
		if err != nil {
			s.warn("sessions: the provider approval authority failed; refusing deny-closed",
				"run_ref", s.cfg.RunRef, "method", req.method, "cause", errorCause(err, "unavailable"))
			s.refuse(req, params.Options)
			return
		}
		dec = got
	}
	if ctx.Err() != nil {
		s.refuse(req, params.Options)
		return
	}
	if !dec.Allow {
		s.refuse(req, params.Options)
		return
	}
	if s.turnCancelled(turn) {
		s.warn("sessions: a provider permission's turn was canceled while the authority decided; refusing it",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.refuse(req, params.Options)
		return
	}
	if turn != s.ActiveTurn() {
		s.warn("sessions: a provider permission was authorized after its turn ended; refusing it",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.answer(req, acpCancelledOutcome())
		return
	}
	if s.cfg.AuthorityCheck != nil {
		if err := s.cfg.AuthorityCheck(ctx); err != nil {
			s.warn("sessions: a provider permission lost its launch authority before the grant; refusing it",
				"run_ref", s.cfg.RunRef, "method", req.method)
			s.answer(req, acpCancelledOutcome())
			return
		}
	}
	optionID, ok := acpSelectGrant(params.Options, dec)
	if !ok {
		s.warn("sessions: an authorized provider permission named no selectable offered option; refusing it",
			"run_ref", s.cfg.RunRef, "method", req.method)
		s.refuse(req, params.Options)
		return
	}
	if isACPWriteToolKind(params.ToolCall.Kind) {
		singleUse := optionID == acpPermissionAllowOnce || acpOptionKind(params.Options, optionID) == acpPermissionAllowOnce
		s.recordApprovedWritePaths(turn, singleUse, params.ToolCall.facts.FilePaths, params.ToolCall.facts.EffectiveFilePaths)
	}
	s.answer(req, acpSelectedOutcome(optionID))
}

// isACPWriteToolKind reports whether an ACP permission tool kind explicitly
// authorizes filesystem writes. Only explicit write kinds may record prior
// write-path grants; read, execute, other, and empty kinds never do.
func isACPWriteToolKind(kind string) bool {
	switch kind {
	case "edit", "write", "delete", "move":
		return true
	}
	return false
}

func acpOptionKind(options []acpPermissionOption, optionID string) string {
	for _, opt := range options {
		if opt.OptionID == optionID {
			return opt.Kind
		}
	}
	return ""
}

// acpRefusesWithoutFacts reports whether a driver's permission request must be
// refused for lack of facts. Cursor CLI is held to the same rule: its permission request was
// never measured, so a request that names nothing the policy can review is refused. So is every
// agent of the generic ACP driver (driver_acp.go), whose request shapes differ by agent. Gemini CLI
// names a command only in a title and a
// file only in its locations, and a title is a description, not a fact. A request
// that is not a plain read, search or thought, and gave the live policy nothing
// to review, would be allowed blind by a preset that allows, and shown to a person
// as option ids only.
//
// One request is the exception, and only when the launch proved the session MCP
// server is the only MCP server the CLI can start (DriverSessionConfig.ownMCPOnly):
// a call to a tool of that server. It carries no command or path either, but the
// CLI registers the tool as mcp_<server>_<tool> and builds the call id from that
// name, so with one server the id's prefix names it. The request's title is not
// read: for an MCP tool the CLI builds it from the call's own arguments, which the
// model controls. Such a call goes to the authority like any other tool request,
// and the call itself reaches the session MCP edge under the session's policy.
func acpRefusesWithoutFacts(driver string, call acpToolCall, ownMCPOnly bool) bool {
	if call.keysRepeat {
		return true
	}
	if acpGenericDriver(driver) {
		// A registry agent's executed command key was not measured: an input naming two
		// different commands would show the approver one while the tool may run the other.
		if call.commandsDisagree {
			return true
		}
		if driver == providerDriverAntigravity && call.Kind == "think" {
			return false
		}
		if driver == providerDriverQwen && ownMCPOnly && call.facts.CommandLine == "" && len(call.facts.FilePaths) == 0 {
			if _, ok := qwenSessionMCPCall(call); ok {
				return false
			}
		}
		if driver == providerDriverKimi && ownMCPOnly && call.facts.CommandLine == "" && len(call.facts.FilePaths) == 0 {
			if _, ok := kimiSessionMCPCall(call); ok {
				return false
			}
		}
		if driver == providerDriverVibe && ownMCPOnly && call.facts.CommandLine == "" && len(call.facts.FilePaths) == 0 {
			if _, ok := vibeSessionMCPCall(call); ok {
				return false
			}
		}
		return !call.facts.Complete
	}
	if driver != providerDriverOpenCode && call.commandsDisagree {
		return true
	}
	if (driver != providerDriverGemini && driver != providerDriverCursor) || call.facts.Complete {
		return false
	}
	if driver == providerDriverCursor {
		// Cursor's request shape was never measured: not even a plain read, search or thought
		// is allowed without something the policy can review.
		return true
	}
	switch call.Kind {
	case "read", "search", "think":
		return false
	}
	return driver != providerDriverGemini || !ownMCPOnly || !geminiSessionMCPCall(call)
}

// geminiSessionMCPCall reports whether call is a call to a tool of the server named
// olivares. Gemini builds every MCP tool as kind "other". Its name is qualified
// with the server's, and a built-in tool's never starts so. The prefix proves the
// server only when no other server exists (see launchOwnMCPOnly): the CLI turns
// every character outside [a-zA-Z0-9_.:-] in a server name into "_", so a server
// named olivares/x registers as olivares_x and a text test cannot tell it from ours.
func geminiSessionMCPCall(call acpToolCall) bool {
	return call.Kind == "other" && strings.HasPrefix(call.ToolCallID, "mcp_"+sessionMCPServerName+"_")
}

// acpSessionTool names the tool of the session MCP server (olivares) a permission request
// is for, from what the agent's own code builds for a call to an MCP tool, or "" when the
// request does not prove one:
//   - OpenCode (1.19.6, measured on the real program): kind "other", no input and no
//     location, and a title that is the tool's key, <server>_<tool>. The call id is the
//     model's and is never read. A title another configured MCP server copies earns that
//     server's tool nothing a command in the session folder could not already do: the
//     session's credential travels only to its own server, and the session tool edge decides
//     every call to it.
//   - Gemini CLI: the call id it builds from the name it registered the tool under
//     (geminiSessionMCPCall), only when the launch proved the session MCP server is the only
//     one it can start. A name the CLI cut short ("...") names no tool.
//   - Qwen Code and Kimi Code: the name they registered the tool under (qwenSessionMCPCall,
//     kimiSessionMCPCall), only when the launch proved the session MCP server is the only
//     one they can start.
//   - Mistral Vibe: the name its effect runs the tool under (vibeSessionMCPCall), from the
//     tool_call update joined to its request, under the same proof.
//
// Every other agent's request for an MCP tool was not measured, and names none.
func acpSessionTool(driver string, call acpToolCall, ownMCPOnly bool) string {
	if call.commandsDisagree || call.facts.CommandLine != "" || len(call.facts.FilePaths) > 0 {
		return ""
	}
	if driver == providerDriverQwen {
		if !ownMCPOnly {
			return ""
		}
		name, _ := qwenSessionMCPCall(call)
		return name
	}
	if driver == providerDriverKimi {
		if !ownMCPOnly {
			return ""
		}
		name, _ := kimiSessionMCPCall(call)
		return name
	}
	if driver == providerDriverVibe {
		if !ownMCPOnly {
			return ""
		}
		name, _ := vibeSessionMCPCall(call)
		return name
	}
	if call.Kind != "other" {
		return ""
	}
	var name string
	switch driver {
	case providerDriverOpenCode:
		name, _ = strings.CutPrefix(call.title, sessionMCPServerName+"_")
		if name == call.title {
			return ""
		}
	case providerDriverGemini:
		if !ownMCPOnly || !geminiSessionMCPCall(call) {
			return ""
		}
		name, _, _ = strings.Cut(strings.TrimPrefix(call.ToolCallID, "mcp_"+sessionMCPServerName+"_"), "__")
	default:
		return ""
	}
	if !sessionToolName(name) {
		return ""
	}
	return name
}

// qwenSessionMCPCall names the tool of the server named olivares that a Qwen Code
// permission request is for. Qwen Code 0.28.4 puts in the request's _meta.toolName the
// name it registered the tool under, mcp__<server>__<tool>, built from the server's name
// and the tool's own name (DiscoveredMCPTool), and never from the call's arguments; its
// kind is read for a tool the server marks read-only and other otherwise. A tool name
// with a double underscore is not taken: it could be another server's prefix. The
// prefix proves the server only when no other server can start (launchOwnMCPOnly),
// which the callers check.
func qwenSessionMCPCall(call acpToolCall) (string, bool) {
	if call.Kind != "read" && call.Kind != "other" {
		return "", false
	}
	name, ok := strings.CutPrefix(call.metaToolName, "mcp__"+sessionMCPServerName+"__")
	if !ok || strings.Contains(name, "__") || !sessionToolName(name) {
		return "", false
	}
	return name, true
}

// sessionToolName reports whether name can be a tool of the session MCP server: lower-case
// letters, digits and underscores, starting with a letter, at most 64 bytes.
func sessionToolName(name string) bool {
	if name == "" || len(name) > 64 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// clipToolKind bounds the agent's tool kind; ACP's kinds are short words.
func clipToolKind(kind string) string {
	if len(kind) > 32 {
		return "other"
	}
	return kind
}

// kimiSessionMCPCall names the tool of the server named olivares that a Kimi Code
// permission request is for. Kimi Code 2.7.3 titles the request with the name the call
// runs under (buildPermissionToolCallUpdate: req.toolName), for an MCP tool
// mcp__<server>__<tool> with every character outside [a-zA-Z0-9_-] of each part turned
// into "_" and runs of "_" made one (qualifyMcpToolName); the request names no kind, and
// the streamed call's kind is other (inferToolKind). The server named in the session's
// ACP setup is the one that answers to its name (MergedMcpConnectionView). A tool name
// with a double underscore is not taken, and the prefix proves the server only when no
// other server can start (launchOwnMCPOnly).
func kimiSessionMCPCall(call acpToolCall) (string, bool) {
	if call.Kind != "" && call.Kind != "other" {
		return "", false
	}
	name, ok := strings.CutPrefix(call.title, "mcp__"+sessionMCPServerName+"__")
	if !ok || strings.Contains(name, "__") || !sessionToolName(name) {
		return "", false
	}
	return name, true
}

// vibeSessionMCPCall names the tool of the server named olivares that a Mistral Vibe call
// is for. Vibe 3.1.1 runs an MCP tool from its TypeScript runtime as an effect of kind
// tool (ACP kind other) whose _meta.tool_name is <group>.<tool>, the name the runtime
// calls it by (measured on Debian 13: mcp_olivares.olivares_work_list). The group of a
// server is mcp_<its name> only when no other server's name gives the same group, and a
// suffixed name otherwise (mcp-naming v1); its servers are merged by name, and the one
// named olivares is the engine's (VIBE_MCP_SERVERS, above the user and project files).
// A tool name with a dot, or outside the session tools' names, is not taken. The prefix
// proves the server only when no other source can define one (launchOwnMCPOnly), which
// the callers check.
func vibeSessionMCPCall(call acpToolCall) (string, bool) {
	if call.Kind != "other" || call.vibeEffectKind != "tool" {
		return "", false
	}
	name, ok := strings.CutPrefix(call.vibeToolName, "mcp_"+sessionMCPServerName+".")
	if !ok || !sessionToolName(name) {
		return "", false
	}
	return name, true
}
