// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The session coordination tools: a session finds its person's other sessions, reads them,
// messages them (waking an idle one, steering a busy one, queueing for later), starts new
// ones in any tool, account, model and folder its launcher may use, waits for them and
// stops them. Each act is its launcher's own, through the same routes the console uses, so
// a session does nothing its launcher could not; the sessions module adds the reach rule
// (a person's own sessions; one the calling session did not start once the person approves,
// agentCall.reach), the start bounds and the lineage (session_agent_reach.go,
// session_delegation.go), and every act is sealed in the audit ledger as the session's.

// The editions the session tools follow, one constant each: a person's own
// sessions are coordinated in every edition; channels and work items between agents are
// Engineer; another person's sessions (oversight) and remote nodes are Business.
const (
	OwnSessionMCPMinEdition       = license.EditionCommunity
	TeamSessionMCPMinEdition      = license.EditionEngineer
	CrossUserSessionMCPMinEdition = license.EditionBusiness
)

const (
	sessionsRunsPath = "/v1/m/sessions/runs"
	// agentWaitDefault and agentWaitMax bound one wait.
	agentWaitDefault = 2 * time.Minute
	agentWaitMax     = 15 * time.Minute
	// agentWaitPoll is how often a wait looks at the session besides its events.
	agentWaitPoll = 2 * time.Second
	// agentModelsMax bounds the accounts whose model catalogs one capabilities read fetches.
	agentModelsMax = 10
	// agentPromptMax bounds a start's first message, in bytes.
	agentPromptMax = 256 << 10
)

// sessionAgentModule is the sessions module's side of the tools.
type sessionAgentModule interface {
	AgentSessions(context.Context, model.TenantID, auth.Principal, auth.Principal, sessions.AgentSessionFilter) (sessions.AgentSessionPage, error)
	AgentSession(context.Context, model.TenantID, auth.Principal, auth.Principal, string, bool) (sessions.AgentSession, error)
	AgentMessages(context.Context, model.TenantID, auth.Principal, auth.Principal, string, int, int, int) (any, error)
	AgentRecipient(context.Context, model.TenantID, auth.Principal, auth.Principal, string) (string, string, error)
	AgentDeliver(context.Context, model.TenantID, auth.Principal, auth.Principal, string, string, string, bool) (sessions.AgentDelivery, error)
	AdmitAgentStart(context.Context, model.TenantID, auth.Principal, auth.Principal) (sessions.AgentStartGrant, error)
	RecordAgentStart(context.Context, model.TenantID, auth.Principal, sessions.AgentStartGrant, string, string) error
	AgentStartLimits(context.Context, model.TenantID, auth.Principal, auth.Principal) (int, int, error)
	AgentOriginCommit(context.Context, model.TenantID, auth.Principal, auth.Principal, string) (string, error)
	AuditAgentAct(context.Context, model.TenantID, auth.Principal, string, string, map[string]any) error
	CancelAgentTree(context.Context, model.TenantID, string, string, string) ([]string, error)
}

// sessionAutonomy is what the tools need of the engine.
type sessionAutonomy struct {
	module  sessionAgentModule
	edition func() string
	// serve runs a console route as the session's launcher (api.Server.ServeSession).
	serve func(http.ResponseWriter, *http.Request, auth.Principal)
	// launch runs a session start or resume as the launcher's exact credential
	// (api.Server.ServeSessionLaunch), which minting returns for the live session.
	launch    func(http.ResponseWriter, *http.Request, auth.Principal, model.TenantID)
	minting   func(context.Context, auth.Principal) (auth.Principal, error)
	beginCall func(context.Context, auth.Principal) (context.Context, func(), error)
	// ask holds a call until the launching person answers it (engine.askPerson).
	ask   func(context.Context, auth.Principal, sessionAsk) error
	watch func(model.TenantID, string) (<-chan sessions.AgentEvent, func())
	// channelTools are the channel and handoff tools (Olivares AI Engineer, K3): built by
	// sessionChannelSurface where the build carries them, empty elsewhere.
	channelTools []agentTool
}

// sessionChannelSurface builds the channel and handoff tools for an engine. The Engineer build
// sets it (sessionmcp_channels.go); a build without it leaves it nil, and those tools answer
// the edition's refusal.
var sessionChannelSurface func(*engine, *sessionAutonomy) []agentTool

// agentChannelToolNames are the channel and handoff tools, known to every build so that one
// without them answers which edition holds them rather than that they do not exist.
var agentChannelToolNames = []string{
	"olivares_channel_list", "olivares_channel_read", "olivares_channel_post", "olivares_channel_ack",
	"olivares_handoff_create", "olivares_handoff_accept", "olivares_handoff_reject", "olivares_handoff_complete",
}

// errSessionChannelsEdition is the refusal of a channel or handoff session tool below its edition:
// 403 edition_required naming Engineer, as every edition gate answers.
var errSessionChannelsEdition = agentEditionRefusal(TeamSessionMCPMinEdition, "Channels and handoffs between sessions and people are part of Olivares AI Engineer.")

// channelToolsOn reports whether a's channel tools are served: built here, in an edition that
// holds them.
func (a *sessionAutonomy) channelToolsOn() bool {
	return len(a.channelTools) > 0 && license.EditionCovers(a.edition(), TeamSessionMCPMinEdition)
}

// sessionAutonomy returns the tools' engine side when every part runs on this node, else
// nil, so no tool is listed.
func (e *engine) sessionAutonomy() *sessionAutonomy {
	if e == nil || e.api == nil || e.sessionsMod == nil || e.sessionHooks == nil || e.sessionHooks.SessionCredentials == nil {
		return nil
	}
	a := &sessionAutonomy{
		module: e.sessionsMod, edition: e.api.RunningEdition, serve: e.api.ServeSession, launch: e.api.ServeSessionLaunch,
		minting: e.sessionHooks.LauncherForRun, beginCall: e.sessionsMod.BeginSessionCall, ask: e.askPerson, watch: sessions.WatchAgentSession,
	}
	if sessionChannelSurface != nil {
		a.channelTools = sessionChannelSurface(e, a)
	}
	return a
}

// autonomySurface is the tools' engine side for this edge: only for issued session
// credentials, whose launcher the issuer resolves, in an edition that holds them.
func (h *sessionMCPHandler) autonomySurface() *sessionAutonomy {
	if !h.issuedSessionOnly {
		return nil
	}
	if _, ok := h.authr.(sessionLauncherAuthenticator); !ok {
		return nil
	}
	a := h.autonomy
	if a == nil {
		if source, ok := h.configurer.(interface{ sessionAutonomy() *sessionAutonomy }); ok {
			a = source.sessionAutonomy()
		}
	}
	if a == nil || a.module == nil || a.edition == nil || !license.EditionCovers(a.edition(), OwnSessionMCPMinEdition) {
		return nil
	}
	return a
}

type sessionCapabilitiesArgs struct {
	IncludeModels bool `json:"include_models,omitempty"`
}

type sessionListArgs struct {
	Workspace        string `json:"workspace,omitempty"`
	Status           string `json:"status,omitempty"`
	Branch           string `json:"branch,omitempty"`
	TitleContains    string `json:"title_contains,omitempty"`
	All              bool   `json:"all,omitempty"`
	IncludeDelegated bool   `json:"include_delegated,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Cursor           string `json:"cursor,omitempty"`
}

type sessionSearchArgs struct {
	Query            string `json:"query"`
	InMessages       bool   `json:"in_messages,omitempty"`
	Workspace        string `json:"workspace,omitempty"`
	Status           string `json:"status,omitempty"`
	Branch           string `json:"branch,omitempty"`
	All              bool   `json:"all,omitempty"`
	IncludeDelegated bool   `json:"include_delegated,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Cursor           string `json:"cursor,omitempty"`
}

type sessionReadArgs struct {
	RunRef    string `json:"run_ref"`
	View      string `json:"view,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	BeforeSeq int    `json:"before_seq,omitempty"`
	AfterSeq  int    `json:"after_seq,omitempty"`
}

type sessionRefArgs struct {
	RunRef string `json:"run_ref"`
}

type sessionAgentSendArgs struct {
	RunRef         string `json:"run_ref"`
	Text           string `json:"text"`
	Mode           string `json:"mode,omitempty"`
	FreshContext   bool   `json:"fresh_context,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type sessionStartArgs struct {
	Prompt          string `json:"prompt"`
	Tool            string `json:"tool,omitempty"`
	Account         string `json:"account,omitempty"`
	Model           string `json:"model,omitempty"`
	Effort          string `json:"effort,omitempty"`
	PermissionMode  string `json:"permission_mode,omitempty"`
	Isolation       string `json:"isolation,omitempty"`
	BaseRef         string `json:"base_ref,omitempty"`
	StartFromOrigin bool   `json:"start_from_origin,omitempty"`
	Workspace       string `json:"workspace,omitempty"`
	RunOn           string `json:"run_on,omitempty"`
	Title           string `json:"title,omitempty"`
	Mode            string `json:"mode,omitempty"`
	TimeoutMS       int    `json:"timeout_ms,omitempty"`
}

type sessionWaitArgs struct {
	RunRef    string `json:"run_ref"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

type sessionCancelArgs struct {
	RunRef       string `json:"run_ref"`
	KeepChildren bool   `json:"keep_children,omitempty"`
}

type sessionQueueArgs struct {
	RunRef string   `json:"run_ref"`
	Action string   `json:"action"`
	ID     string   `json:"id,omitempty"`
	Text   string   `json:"text,omitempty"`
	IDs    []string `json:"ids,omitempty"`
}

// agentTool is one coordination tool: its catalog entry and its call.
type agentTool struct {
	name, description string
	input             any
	required          []string
	read              bool
	enums             map[string][]string
	run               func(*agentCall, json.RawMessage)
}

const agentReachNote = " A session is named by its run_ref, its sid or the reference the console's Copy reference gives. Reaches only your launcher's own sessions (and, for a send under Olivares AI Business oversight, a session your launcher named as a peer): this one, those started from it and, once a person approves the call in this session, the others. A message to the session that started this one asks nobody, unless it interrupts a running turn or clears the conversation. Runs with your launcher's own rights, so a refusal is the console's: never retry with other authority."

var agentTools = []agentTool{
	{name: "olivares_session_capabilities", read: true, input: sessionCapabilitiesArgs{}, run: (*agentCall).capabilities,
		description: "What this session can start: the AI tools installed and ready, the tool accounts your launcher may use (own, shared and assigned), with each one's models when include_models is true, the effort levels, the permission modes up to this session's own, the folder isolation choices, whether sessions may run on another node, and the delegation bounds (depth and live children)."},
	{name: "olivares_session_list", read: true, input: sessionListArgs{}, run: (*agentCall).list,
		enums:       map[string][]string{"status": agentStatusEnum},
		description: "List this session (self) and the sessions started from it, newest first: run_ref, sid, title, tool, model, status, queue_hold, branch, worktree_path, workspace, parent_run_ref, delegation_depth and console_path. all lists every session of your launcher's instead, once a person approves it, and include_delegated then adds the sessions other sessions delegated. Filter by workspace, status (active, ended or a state), branch and title_contains. limit 1..100; pass next as cursor for the next page." + agentReachNote},
	{name: "olivares_session_search", read: true, input: sessionSearchArgs{}, required: []string{"query"}, run: (*agentCall).search,
		enums:       map[string][]string{"status": agentStatusEnum},
		description: "Find, among the sessions olivares_session_list lists, those whose title, branch, folder, tool, model, run_ref or sid contains query; in_messages also searches the conversation of the newest sessions. Same answer and filters as olivares_session_list, all included." + agentReachNote},
	{name: "olivares_session_read", read: true, input: sessionReadArgs{}, required: []string{"run_ref"}, run: (*agentCall).read,
		enums:       map[string][]string{"view": {"summary", "messages", "activity"}},
		description: "Read one session. view summary (default): its state, metadata and queue. messages: its conversation, secrets redacted, newest first in pages of limit; before_seq reads older ones, after_seq newer ones (seq is each message's id). activity: its agents, background tasks, changed files, task list and context." + agentReachNote},
	{name: "olivares_session_status", read: true, input: sessionRefArgs{}, required: []string{"run_ref"}, run: (*agentCall).status,
		description: "The state of one session: status, queue_hold (what keeps a message from going now), can_steer, branch and lineage." + agentReachNote},
	{name: "olivares_session_send", input: sessionAgentSendArgs{}, required: []string{"run_ref", "text"}, run: (*agentCall).send,
		enums:       map[string][]string{"mode": {sessions.AgentSendAuto, sessions.AgentSendQueue, sessions.AgentSendSteer, sessions.AgentSendRestart, sessions.AgentSendInbox}},
		description: "Send a message into another session's conversation. mode auto (default) wakes it: it goes at once when the session is idle, into its running turn when its tool takes that (steer) or after it otherwise, and a stopped session is resumed for it, only within this session's permission mode and the one it ran in, with no vault secret this session does not hold. queue sends after the running turn; steer only into the running turn; restart interrupts the turn and sends; inbox leaves a work item instead (Olivares AI Engineer, same workspace; idempotency_key keeps a retry single). fresh_context starts a fresh conversation first where the tool has a command for it (Claude Code). A message to a session this one did not start waits for a person's approval." + agentReachNote},
	{name: "olivares_session_delegate", input: sessionStartArgs{}, required: []string{"prompt"}, run: (*agentCall).delegate,
		enums:       agentStartEnums,
		description: "Start a child session for a task and get its answer back without polling: when its turn ends, it waits for a person, or it stops, the event (child_run_ref, sid, status, summary, branch, head_sha) is sent to this session; mode wait instead returns it here, within timeout_ms (default 120000, at most 900000). Choose tool (claude, codex, antigravity, opencode, grok, gemini, cursor, or another installed tool), account, model, effort, permission_mode (at most this session's; read only when this session's is none of the product's), isolation shared (this folder) or worktree (a branch of its own from base_ref, or from origin with start_from_origin), workspace, run_on (Olivares AI Business) and title. It runs as your launcher's own session, within your launcher's accounts, folders, approvals and limits, and receives no vault secret this session does not hold; at most 3 levels of delegation and 8 live children. In a folder that is not this session's (workspace) it starts once a person approves it: until then its status is waiting_approval." + agentReachNote},
	{name: "olivares_session_launch", input: sessionStartArgs{}, required: []string{"prompt"}, run: (*agentCall).launchSibling,
		enums:       agentStartEnums,
		description: "Start a new session beside this one, with the same choices as olivares_session_delegate, that does not report back: follow it with olivares_session_status, olivares_session_wait and olivares_session_read. It is bounded like a delegated session, waits for a person's approval in a folder that is not this session's, and is stopped with this session's tree." + agentReachNote},
	{name: "olivares_session_wait", read: true, input: sessionWaitArgs{}, required: []string{"run_ref"}, run: (*agentCall).wait,
		description: "Wait until a session is not working: its turn ended, it waits for a person, or it stopped; or until timeout_ms (default 120000, at most 900000). Answers its state and, when its turn ended, the event with its last answer. A delegated session's event is then not sent to you again." + agentReachNote},
	{name: "olivares_session_interrupt", input: sessionRefArgs{}, required: []string{"run_ref"}, run: (*agentCall).interrupt,
		description: "Interrupt the running turn of a session without stopping it; it keeps its conversation and takes the next message." + agentReachNote},
	{name: "olivares_session_cancel", input: sessionCancelArgs{}, required: []string{"run_ref"}, run: (*agentCall).cancel,
		description: "Stop a session, and every session agents started below it unless keep_children. A stopped session keeps its conversation and can be resumed by a send in mode auto." + agentReachNote},
	{name: "olivares_session_queue", input: sessionQueueArgs{}, required: []string{"run_ref", "action"}, run: (*agentCall).queue,
		enums:       map[string][]string{"action": {"list", "read", "edit", "reorder", "cancel", "promote_to_steer"}},
		description: "The messages lined up for a session's next turns: list them, read one (id), edit its text, reorder them (ids, every queued id once), cancel one, or promote_to_steer one into the running turn." + agentReachNote},
}

var agentStatusEnum = []string{"active", "ended", "pending", "running", "idle", "waiting_approval", "stopped", "failed", "cleaned", "declined", "expired"}

var agentStartEnums = map[string][]string{
	"isolation":       {"shared", "worktree"},
	"mode":            {"async", "wait"},
	"effort":          {"low", "medium", "high", "xhigh", "max"},
	"permission_mode": agentPermissionModes,
}

// agentPermissionModes are the permission modes, least permissive first, in the server's own
// order (sessions.PermissionModes): a started session runs in a mode at most as permissive as
// the session that starts it (sessions.AgentStartGrant.StartTerms).
var agentPermissionModes = sessions.PermissionModes()

// agentToolAliases maps a tool's common name to its driver key.
var agentToolAliases = map[string]string{"gemini": "gemini-cli", "claude-code": "claude", "claude code": "claude"}

// agentToolSuccessors names the tool a vendor replaced another with: Google's official tool is
// Antigravity, and Gemini CLI runs only where it is still installed (driverfacts NotOffered).
var agentToolSuccessors = map[string]string{"gemini-cli": "antigravity"}

func (t agentTool) catalog() mcpc.Tool {
	tool := sessionTool(t.name, t.description, t.input, t.required, t.read)
	var schema map[string]any
	if json.Unmarshal(tool.InputSchema, &schema) != nil {
		return tool
	}
	properties, _ := schema["properties"].(map[string]any)
	for field, values := range t.enums {
		if property, ok := properties[field].(map[string]any); ok {
			property["enum"] = values
		}
	}
	if limit, ok := properties["limit"].(map[string]any); ok && (t.name == "olivares_session_list" || t.name == "olivares_session_search") {
		limit["maximum"] = 100
	}
	for _, field := range []string{"timeout_ms"} {
		if property, ok := properties[field].(map[string]any); ok {
			property["minimum"], property["maximum"] = 0, int(agentWaitMax/time.Millisecond)
		}
	}
	if raw, err := json.Marshal(schema); err == nil {
		tool.InputSchema = raw
	}
	return tool
}

// autonomyTools lists the coordination tools this edge offers.
func (h *sessionMCPHandler) autonomyTools() []mcpc.Tool {
	a := h.autonomySurface()
	if a == nil {
		return nil
	}
	tools := make([]mcpc.Tool, 0, len(agentTools)+len(a.channelTools))
	for _, t := range agentTools {
		tools = append(tools, t.catalog())
	}
	if a.channelToolsOn() {
		for _, t := range a.channelTools {
			tools = append(tools, t.catalog())
		}
	}
	return tools
}

// agentCall is one call of a coordination tool.
type agentCall struct {
	h        *sessionMCPHandler
	a        *sessionAutonomy
	w        http.ResponseWriter
	r        *http.Request
	session  auth.Principal
	launcher auth.Principal
	tenant   model.TenantID
	id       json.RawMessage
	bearer   string
	tool     string
}

// callAutonomyTool serves a call to a coordination tool and reports whether it did; any
// other name is left to the tools after it, and so is olivares_peer_send in its inbox mode.
func (h *sessionMCPHandler) callAutonomyTool(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, id json.RawMessage, name string, arguments json.RawMessage, bearer string) bool {
	a := h.autonomySurface()
	if a == nil {
		return false
	}
	var run func(*agentCall, json.RawMessage)
	for _, t := range agentTools {
		if t.name == name {
			run = t.run
		}
	}
	if slices.Contains(agentChannelToolNames, name) {
		run = func(c *agentCall, _ json.RawMessage) { c.fail(errSessionChannelsEdition) }
		if a.channelToolsOn() {
			for _, t := range a.channelTools {
				if t.name == name {
					run = t.run
				}
			}
		}
	}
	if name == "olivares_peer_send" {
		// The wake rides on the tool as this credential is offered it, or not at all.
		if !peerSendWakes(arguments) || !offered(sessionMCPTools(p, h.issuedSessionOnly, h.issuedWriter(r.Context(), p)), name) {
			return false
		}
		run = (*agentCall).peerSend
	}
	if run == nil {
		return false
	}
	launcher, err := h.authr.(sessionLauncherAuthenticator).AuthenticateLauncher(r.Context(), bearer)
	if err != nil {
		sessionRPCError(w, id, -31001, "The session turn has ended")
		return true
	}
	ctx, end, err := a.beginCall(r.Context(), p)
	if err != nil {
		sessionRPCError(w, id, -31001, "The session turn has ended")
		return true
	}
	defer end()
	run(&agentCall{h: h, a: a, w: w, r: r.WithContext(ctx), session: p, launcher: launcher, tenant: tenant, id: id, bearer: bearer, tool: name}, arguments)
	return true
}

func offered(tools []mcpc.Tool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func (c *agentCall) ctx() context.Context { return c.r.Context() }

// decode reads the call's arguments strictly into v.
func (c *agentCall) decode(raw json.RawMessage, v any) bool {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = []byte(`{}`)
	}
	if strictSessionJSON(bytes.NewReader(raw), v) != nil {
		sessionRPCError(c.w, c.id, -32602, "Invalid arguments; use the schema from tools/list")
		return false
	}
	return true
}

// invalid answers a refused argument.
func (c *agentCall) invalid(message string) {
	sessionRPCError(c.w, c.id, -32602, message)
}

// ok answers v as the tool's result.
func (c *agentCall) ok(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		c.fail(err)
		return
	}
	sessionToolResult(c.w, c.id, http.StatusOK, raw, nil)
}

// fail answers a refusal with its status and words; an ended turn is the protocol error the
// other session tools answer.
func (c *agentCall) fail(err error) {
	status, message := sessions.AgentStatusCode(err)
	if status == http.StatusUnauthorized {
		sessionRPCError(c.w, c.id, -31001, message)
		return
	}
	body := map[string]any{"error": map[string]any{"code": agentErrorCode(status), "message": message}}
	var refusal *agentRefusal
	if errors.As(err, &refusal) && refusal.edition != "" {
		body = api.EditionRequiredBody(refusal.edition, message)
	}
	raw, _ := json.Marshal(body)
	var header http.Header
	if seconds, busy := sessions.RetryAfter(err); busy {
		header = http.Header{"Retry-After": {strconv.Itoa(seconds)}}
	}
	sessionToolResult(c.w, c.id, status, raw, header)
}

func agentErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusTooManyRequests:
		return "limit_reached"
	case http.StatusNotImplemented:
		return "edition_required"
	}
	return "unavailable"
}

// route runs one console route as the session's launcher and answers its response.
func (c *agentCall) route(method, path string, body any) *sessionAPIResponse {
	return c.routeAs(method, path, body, nil, func(w http.ResponseWriter, r *http.Request) { c.a.serve(w, r, c.launcher) })
}

// routeAs runs one route through serve with body and header, and answers its response.
func (c *agentCall) routeAs(method, path string, body any, header http.Header, serve func(http.ResponseWriter, *http.Request)) *sessionAPIResponse {
	return c.routeIn(c.ctx(), method, path, body, header, serve)
}

// routeIn is routeAs on a request in ctx, which the server's own launch reads (a pinned
// template revision, sessions.WithAgentStart).
func (c *agentCall) routeIn(ctx context.Context, method, path string, body any, header http.Header, serve func(http.ResponseWriter, *http.Request)) *sessionAPIResponse {
	response := &sessionAPIResponse{header: make(http.Header)}
	// A server request always has a body; one with nothing to send has an empty one.
	var reader io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			response.WriteHeader(http.StatusInternalServerError)
			return response
		}
		reader = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, path, reader)
	if err != nil {
		response.WriteHeader(http.StatusInternalServerError)
		return response
	}
	r.RemoteAddr = c.r.RemoteAddr
	for name, values := range header {
		r.Header[name] = values
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	serve(response, r)
	return response
}

// answer returns a route's response as the tool's result, without the session's bearer.
func (c *agentCall) answer(response *sessionAPIResponse) {
	writeSessionAPIResult(c.w, c.id, response, c.bearer)
}

// answerJSON writes v through a sessionAPIResponse so the same 1 MiB cap and session
// bearer scrubbing apply as on a routed console response.
func (c *agentCall) answerJSON(status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		c.fail(err)
		return
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	response.WriteHeader(status)
	_, _ = response.Write(raw)
	c.answer(response)
}

// body decodes a route's JSON answer, without the session's bearer.
func (c *agentCall) body(response *sessionAPIResponse) any {
	var v any
	raw := bytes.ReplaceAll(response.body.Bytes(), []byte(c.bearer), []byte("[redacted]"))
	if response.overflow || json.Unmarshal(raw, &v) != nil {
		return map[string]any{"code": "invalid_api_response"}
	}
	return v
}

func succeeded(response *sessionAPIResponse) bool {
	return response.status >= 200 && response.status < 300 && !response.overflow
}

func runPath(ref string, rest ...string) string {
	return sessionsRunsPath + "/" + url.PathEscape(ref) + strings.Join(rest, "")
}

// audit seals one act in the ledger; the module logs one it could not record.
func (c *agentCall) audit(action, target string, meta map[string]any) {
	_ = c.a.module.AuditAgentAct(c.ctx(), c.tenant, c.session, action, target, meta)
}

func (c *agentCall) capabilities(raw json.RawMessage) {
	var args sessionCapabilitiesArgs
	if !c.decode(raw, &args) {
		return
	}
	self, err := c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, c.session.SessionRunRef, false)
	if err != nil {
		c.fail(err)
		return
	}
	depth, live, err := c.a.module.AgentStartLimits(c.ctx(), c.tenant, c.session, c.launcher)
	if err != nil {
		c.fail(err)
		return
	}
	edition := c.a.edition()
	out := map[string]any{
		"edition":      edition,
		"this_session": self,
		"tools":        c.body(c.route(http.MethodGet, "/v1/m/sessions/provider-profiles/readiness", nil)),
		"efforts":      agentStartEnums["effort"],
		"isolation":    agentStartEnums["isolation"],
		"delegation": map[string]any{
			"max_depth": sessions.MaxDelegationDepth, "next_depth": depth,
			"max_live_children": sessions.MaxDelegatedChildren, "live_children": live,
		},
	}
	// The modes a start takes: at most this session's own, read only alone when its stored
	// mode is none of the product's.
	out["permission_modes"] = sessions.AgentStartModes(self.PermissionMode)
	accounts := c.route(http.MethodGet, "/v1/m/sessions/provider-profiles", nil)
	out["accounts"] = c.body(accounts)
	if args.IncludeModels && succeeded(accounts) {
		models := map[string]any{}
		for i, ref := range profileRefs(c.body(accounts)) {
			if i == agentModelsMax {
				break
			}
			models[ref] = c.body(c.route(http.MethodGet, "/v1/m/sessions/provider-profiles/"+url.PathEscape(ref)+"/models", nil))
		}
		out["models"] = models
	}
	business := license.EditionCovers(edition, CrossUserSessionMCPMinEdition)
	runOn := map[string]any{"available": business}
	if business {
		runOn["nodes"] = "the organization's enrolled nodes; the start checks the one named"
	} else {
		runOn["refusal"] = "Running a session on a remote node requires Olivares AI Business."
	}
	out["run_on"] = runOn
	c.ok(out)
}

// profileRefs lists the profile_ref of each account in a profile list answer.
func profileRefs(body any) []string {
	doc, _ := body.(map[string]any)
	items, _ := doc["items"].([]any)
	var refs []string
	for _, item := range items {
		if row, ok := item.(map[string]any); ok {
			if ref, _ := row["profile_ref"].(string); ref != "" {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

func (c *agentCall) list(raw json.RawMessage) {
	var args sessionListArgs
	if !c.decode(raw, &args) {
		return
	}
	c.page(sessions.AgentSessionFilter{Workspace: args.Workspace, Status: args.Status, Branch: args.Branch, TitleContains: args.TitleContains,
		All: args.All, IncludeDelegated: args.IncludeDelegated, Limit: args.Limit, Cursor: args.Cursor})
}

func (c *agentCall) search(raw json.RawMessage) {
	var args sessionSearchArgs
	if !c.decode(raw, &args) {
		return
	}
	if strings.TrimSpace(args.Query) == "" || len(args.Query) > 512 {
		c.invalid("query must name what to find, at most 512 bytes")
		return
	}
	c.page(sessions.AgentSessionFilter{Query: args.Query, InMessages: args.InMessages, Workspace: args.Workspace, Status: args.Status,
		Branch: args.Branch, All: args.All, IncludeDelegated: args.IncludeDelegated, Limit: args.Limit, Cursor: args.Cursor})
}

func (c *agentCall) page(f sessions.AgentSessionFilter) {
	var page sessions.AgentSessionPage
	if err := c.reach(reachAll, func() (err error) {
		page, err = c.a.module.AgentSessions(c.ctx(), c.tenant, c.session, c.launcher, f)
		return err
	}); err != nil {
		c.fail(err)
		return
	}
	c.ok(page)
}

// agentReachAsk is what the person reads when a call reaches a session of theirs that the
// calling one did not start (agentCall.reach). act asks for what an act on it needs. covers
// names the calls an approval for the rest of the session covers, reads or messages; empty is
// an act they approve each time.
type agentReachAsk struct {
	act    bool
	covers string
	why    string
	// more is what the call brings with it, on one line after what names the session: the
	// message it sends, or the change of the queue.
	more string
}

var (
	reachRead      = agentReachAsk{covers: "read", why: "This session reads another session of yours, which it did not start: its messages, activity, queue and state. Approved for the session, it may read that one until it stops."}
	reachAll       = agentReachAsk{covers: "read", why: "This session lists all your sessions, not only those it started, and may search their messages. Approved for the session, it may do so until it stops."}
	reachInterrupt = agentReachAsk{act: true, why: "This session interrupts the running turn of another session of yours, which it did not start."}
	reachMessage   = agentReachAsk{act: true, covers: "message", why: "This session sends a message to another session of yours, which it did not start. That session works on it with its own rights, and starts again for it if it stopped. Approved for the session, it may send that one messages until it stops."}
	reachFresh     = agentReachAsk{act: true, why: "This session clears the conversation of another session of yours, which it did not start, and sends it a message."}
	reachRestart   = agentReachAsk{act: true, why: "This session interrupts the running turn of another session of yours, which it did not start, to send it a message."}
	reachCancel    = agentReachAsk{act: true, why: "This session stops another session of yours, which it did not start, and the sessions started from that one."}
	reachQueue     = agentReachAsk{act: true, why: "This session changes the messages queued for another session of yours, which it did not start."}
)

// reach runs do, which reaches one session of the launching person or lists them. When that
// waits for the person (sessions.AgentReachApproval) it asks them, once, and runs do again as
// the launcher is then.
func (c *agentCall) reach(ask agentReachAsk, do func() error) error {
	err := do()
	var refused *sessions.AgentReachApproval
	if c.a.ask == nil || !errors.As(err, &refused) {
		return err
	}
	covers := ""
	if ask.covers != "" {
		covers = ask.covers + " " + refused.Target.RunRef
	}
	if err := c.a.ask(c.ctx(), c.session, sessionAsk{
		tool: c.tool, why: ask.why, facts: reachFacts(refused.Target, ask.more), covers: covers,
		recheck: func(ctx context.Context) (err error) {
			c.launcher, err = c.h.authr.(sessionLauncherAuthenticator).AuthenticateLauncher(ctx, c.bearer)
			return err
		},
	}); err != nil {
		return err
	}
	c.r = c.r.WithContext(sessions.WithAgentReachApproved(c.ctx(), refused))
	return do()
}

// reachFacts names s to the person asked about it, one fact a line, then says more; with no
// session, all of theirs. The title may hold anything its work gave it, and more anything the
// asking session wrote, so neither starts a line of its own.
func reachFacts(s sessions.AgentSession, more string) string {
	if s.RunRef == "" {
		return "sessions: all of yours"
	}
	facts := "session: " + firstNonEmptyStr(oneLineCut(s.Title, 80), "untitled") + "\nrun_ref: " + s.RunRef
	if folder := firstNonEmptyStr(s.WorktreePath, s.WorkspaceRef); folder != "" {
		facts += "\nfolder: " + folder
	}
	if more != "" {
		facts += "\n" + oneLineCut(more, 16<<10)
	}
	return redact.Clean(facts)
}

// oneLineCut is text on one line of at most atMost bytes, marked when it was cut. Secrets are
// masked before the cut, which could leave a part of one that is no longer known for a secret.
func oneLineCut(text string, atMost int) string {
	line := oneLine(redact.Clean(text))
	if cut := approvalcore.ClampStr(line, atMost); cut != line {
		return cut + " (cut)"
	}
	return line
}

// target reads the session a call names, as ask says it is used.
func (c *agentCall) target(ref string, ask agentReachAsk) (s sessions.AgentSession, ok bool) {
	ref = strings.TrimSpace(ref)
	if !c.validRef(ref) {
		return s, false
	}
	if err := c.reach(ask, func() (err error) {
		s, err = c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, ref, ask.act)
		return err
	}); err != nil {
		c.fail(err)
		return s, false
	}
	return s, true
}

// validRef refuses, before the module reads anything, a ref no session can be named by.
func (c *agentCall) validRef(ref string) bool {
	if ref == "" || len(ref) > 128 {
		c.invalid("run_ref must name a session by its run_ref, its sid or the reference the console's Copy reference gives")
		return false
	}
	return true
}

func (c *agentCall) read(raw json.RawMessage) {
	var args sessionReadArgs
	if !c.decode(raw, &args) {
		return
	}
	if args.Limit < 0 || args.Limit > 200 || args.BeforeSeq < 0 || args.AfterSeq < 0 || (args.BeforeSeq > 0 && args.AfterSeq > 0) {
		c.invalid("limit is 1..200, and before_seq and after_seq are positive and not both given")
		return
	}
	if !slices.Contains([]string{"", "summary", "messages", "activity"}, args.View) {
		c.invalid("view must be summary, messages or activity")
		return
	}
	s, ok := c.target(args.RunRef, reachRead)
	if !ok {
		return
	}
	switch args.View {
	case "", "summary":
		c.audit("read", s.RunRef, map[string]any{"view": "summary"})
		queue := c.route(http.MethodGet, runPath(s.RunRef, "/queue"), nil)
		out := map[string]any{"session": s}
		if succeeded(queue) {
			out["queue"] = c.body(queue)
		}
		c.ok(out)
	case "messages":
		q := url.Values{"role": {"all"}, "text": {"1"}}
		if args.Limit > 0 {
			q.Set("limit", strconv.Itoa(args.Limit))
		}
		switch {
		case args.AfterSeq > 0:
			q.Set("cursor", strconv.Itoa(args.AfterSeq))
		case args.BeforeSeq > 0:
			q.Set("order", "desc")
			q.Set("cursor", strconv.Itoa(args.BeforeSeq))
		default:
			q.Set("order", "desc")
		}
		c.audit("read", s.RunRef, map[string]any{"view": "messages"})
		resp := c.route(http.MethodGet, runPath(s.RunRef, "/messages?"+q.Encode()), nil)
		if resp.status == http.StatusUnprocessableEntity {
			dto, err := c.a.module.AgentMessages(c.ctx(), c.tenant, c.session, c.launcher, s.RunRef, args.Limit, args.BeforeSeq, args.AfterSeq)
			if err == nil {
				c.answerJSON(http.StatusOK, dto)
				return
			}
			// Surface typed refusals (such as 409 secret-bearing on a stopped ACP child)
			// instead of masking them behind the route's generic 422.
			if status, _ := sessions.AgentStatusCode(err); status != http.StatusUnprocessableEntity {
				c.fail(err)
				return
			}
		}
		c.answer(resp)
	case "activity":
		c.audit("read", s.RunRef, map[string]any{"view": "activity"})
		c.answer(c.route(http.MethodGet, runPath(s.RunRef, "/activity"), nil))
	}
}

func (c *agentCall) status(raw json.RawMessage) {
	var args sessionRefArgs
	if !c.decode(raw, &args) {
		return
	}
	if s, ok := c.target(args.RunRef, reachRead); ok {
		c.ok(s)
	}
}

func (c *agentCall) send(raw json.RawMessage) {
	var args sessionAgentSendArgs
	if !c.decode(raw, &args) {
		return
	}
	if args.Mode != "" && !sessions.ValidAgentSendMode(args.Mode) {
		c.invalid("mode must be auto, queue, steer, restart or inbox")
		return
	}
	if strings.TrimSpace(args.Text) == "" {
		c.invalid("text must hold the message")
		return
	}
	if args.Mode == sessions.AgentSendInbox {
		c.sendInbox(args)
		return
	}
	if !c.validRef(strings.TrimSpace(args.RunRef)) {
		return
	}
	delivery, err := c.deliver(args.RunRef, args.Text, args.Mode, args.FreshContext)
	if err != nil {
		c.fail(err)
		return
	}
	c.ok(c.resumeFor(delivery))
}

// deliver sends text to the session ref names, as mode says, once a person approved it where
// it is theirs to approve (mayMessage).
func (c *agentCall) deliver(ref, text, mode string, fresh bool) (delivery sessions.AgentDelivery, err error) {
	ask := reachMessage
	switch {
	case fresh:
		ask = reachFresh
	case mode == sessions.AgentSendRestart:
		ask = reachRestart
	}
	ask.more = "message: " + text
	if fresh && mode == sessions.AgentSendRestart {
		ask.more = "interrupts its running turn, message: " + text
	}
	admitted := false
	err = c.reach(ask, func() (err error) {
		// The second run follows the person's approval, which is of this very message.
		if !admitted {
			admitted = true
			if err := c.mayMessage(strings.TrimSpace(ref), ask, fresh); err != nil {
				return err
			}
		}
		delivery, err = c.a.module.AgentDeliver(c.ctx(), c.tenant, c.session, c.launcher, ref, text, mode, fresh)
		return err
	})
	return delivery, err
}

// mayMessage refuses a message to a session of the person's that this one did not start, until
// they approve it (sessions.AgentReachApproval): it works on what it is told with rights this
// one may not have, and what told this one to write to it may be a text nobody vetted. The
// session that started this one is no such session while the message interrupts and clears
// nothing: it is given this one's answers anyway. A session this one cannot name answers from
// the delivery itself, which also reaches one the person named as a peer (Olivares AI
// Business); the conversation of that one is cleared once they approve it.
func (c *agentCall) mayMessage(ref string, ask agentReachAsk, fresh bool) error {
	_, err := c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, ref, true)
	var refused *sessions.AgentReachApproval
	if errors.As(err, &refused) {
		if ask.covers == "" {
			return err
		}
		self, serr := c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, c.session.SessionRunRef, false)
		if serr != nil {
			return serr
		}
		if self.ParentRunRef != "" && self.ParentRunRef == refused.Target.RunRef {
			return nil
		}
		return err
	}
	if status, _ := sessions.AgentStatusCode(err); err != nil && status == http.StatusNotFound {
		if fresh && license.EditionCovers(c.a.edition(), CrossUserSessionMCPMinEdition) {
			return &sessions.AgentReachApproval{Target: sessions.AgentSession{RunRef: ref}}
		}
		return nil
	}
	return err
}

// resumeFor resumes a stopped session a delivery left its message queued on, as the
// launcher, so the message goes; a refused resume is answered beside the delivery, and
// the message stays first in the session's queue.
func (c *agentCall) resumeFor(delivery sessions.AgentDelivery) map[string]any {
	out := map[string]any{"delivery": delivery}
	if !delivery.Resume {
		return out
	}
	// The resume is held to the delivery's bound: never wider than this session or the resumed
	// one ran, never under a template edited since it ran.
	response, err := c.launchRoute(sessions.WithAgentResume(c.ctx(), delivery), http.MethodPost, runPath(delivery.RunRef, "/resume"), map[string]any{})
	switch {
	case err != nil:
		_, message := sessions.AgentStatusCode(err)
		out["resume"] = map[string]any{"http_status": http.StatusForbidden, "body": map[string]any{"error": map[string]any{"code": "forbidden", "message": message}}}
	default:
		body := c.body(response)
		if run, ok := body.(map[string]any); ok && delivery.Unstarted && succeeded(response) {
			// The rest of the answer is a read of that session, which a person approves.
			body = map[string]any{"run_ref": run["run_ref"], "state": run["state"]}
		}
		out["resume"] = map[string]any{"http_status": response.status, "body": body}
	}
	return out
}

// launchRoute runs a session start or resume as the launcher's exact credential, on a request
// in ctx.
func (c *agentCall) launchRoute(ctx context.Context, method, path string, body any) (*sessionAPIResponse, error) {
	if c.a.minting == nil || c.a.launch == nil {
		return nil, &agentRefusal{status: http.StatusServiceUnavailable, message: "this server cannot start sessions for a session"}
	}
	minting, err := c.a.minting(c.ctx(), c.session)
	if err != nil {
		if errors.Is(err, auth.ErrSessionAccessEnded) {
			return nil, &agentRefusal{status: http.StatusForbidden, message: "your launcher's access changed since this session started; a session it starts now must be started by the person"}
		}
		return nil, err
	}
	return c.routeIn(ctx, method, path, body, nil, func(w http.ResponseWriter, r *http.Request) { c.a.launch(w, r, minting, c.tenant) }), nil
}

// agentRefusal is a refusal of the tools themselves, with its status.
type agentRefusal struct {
	status  int
	message string
	// edition names the edition that holds what was refused; the refusal then answers
	// edition_required with that edition, as the console's routes do.
	edition string
}

// agentEditionRefusal is the refusal of a session tool below the edition that holds it.
func agentEditionRefusal(edition, message string) *agentRefusal {
	return &agentRefusal{status: http.StatusForbidden, message: message, edition: edition}
}

func (e *agentRefusal) Error() string       { return e.message }
func (e *agentRefusal) HTTPStatusCode() int { return e.status }

// sendInbox leaves a work item in the session's inbox: the olivares_peer_send of the target's
// sid, which keeps that tool's rule (same workspace, Engineer).
func (c *agentCall) sendInbox(args sessionAgentSendArgs) {
	ref := strings.TrimSpace(args.RunRef)
	if !c.validRef(ref) {
		return
	}
	runRef, sid, err := c.a.module.AgentRecipient(c.ctx(), c.tenant, c.session, c.launcher, ref)
	if err != nil {
		c.fail(err)
		return
	}
	if !license.EditionCovers(c.a.edition(), TeamSessionMCPMinEdition) || c.h.work == nil {
		c.fail(agentEditionRefusal(TeamSessionMCPMinEdition, "Work items between sessions are part of Olivares AI Engineer."))
		return
	}
	key := args.IdempotencyKey
	if key == "" {
		sum := sha256.Sum256([]byte(runRef + "\x00" + args.Text))
		key = "session-send-" + hex.EncodeToString(sum[:12])
	}
	title, _, _ := strings.Cut(strings.TrimSpace(args.Text), "\n")
	for len(title) > 120 {
		title = string([]rune(title)[:len([]rune(title))-1])
	}
	raw, _ := json.Marshal(sessionPeerSendArgs{ToSID: sid, Title: title, BriefMD: args.Text, IdempotencyKey: key})
	request, err := sessionToolRequest(c.ctx(), c.session, "olivares_peer_send", raw)
	if err != nil {
		c.invalid(err.Error())
		return
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	c.h.work(response, request, c.session, c.tenant)
	c.audit("send", runRef, map[string]any{"mode": sessions.AgentSendInbox})
	c.answer(response)
}

// peerSendWakes reports whether an olivares_peer_send call asks to wake its peer: a mode
// other than inbox.
func peerSendWakes(raw json.RawMessage) bool {
	var args struct {
		Mode string `json:"mode"`
	}
	_ = json.Unmarshal(raw, &args)
	return args.Mode != "" && args.Mode != sessions.AgentSendInbox
}

// peerSend is olivares_peer_send with a wake: the work item as before, then a message that
// tells the peer it is there, delivered as the mode says.
func (c *agentCall) peerSend(raw json.RawMessage) {
	var args sessionPeerSendArgs
	if !c.decode(raw, &args) {
		return
	}
	if !sessions.ValidAgentSendMode(args.Mode) {
		c.invalid("mode must be auto, queue, steer, restart or inbox")
		return
	}
	if c.h.work == nil {
		sessionRPCError(c.w, c.id, -32001, "Session work tools unavailable")
		return
	}
	// The work item is the plain peer send's; the wake is this call's own.
	item := args
	item.Mode, item.FreshContext = "", false
	plain, _ := json.Marshal(item)
	request, err := sessionToolRequest(c.ctx(), c.session, "olivares_peer_send", plain)
	if err != nil {
		c.invalid(err.Error())
		return
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	c.h.work(response, request, c.session, c.tenant)
	if !succeeded(response) {
		c.answer(response)
		return
	}
	created := c.body(response)
	itemID := ""
	if doc, ok := created.(map[string]any); ok {
		itemID, _ = doc["id"].(string)
		if itemID == "" {
			itemID, _ = doc["result_id"].(string)
		}
	}
	text := "A work item from this session is in your inbox: " + args.Title + "\n\n" + args.BriefMD +
		"\n\nRead it with olivares_work_get (id " + itemID + ") or olivares_peer_inbox, and complete it with olivares_work_command."
	out := map[string]any{"work_item": map[string]any{"http_status": response.status, "body": created}}
	delivery, err := c.deliver(args.ToSID, text, args.Mode, args.FreshContext)
	if err != nil {
		status, message := sessions.AgentStatusCode(err)
		out["delivery_error"] = map[string]any{"http_status": status, "message": message}
		c.ok(out)
		return
	}
	for k, v := range c.resumeFor(delivery) {
		out[k] = v
	}
	c.ok(out)
}

func (c *agentCall) delegate(raw json.RawMessage)      { c.start(raw, sessions.AgentRelationChild) }
func (c *agentCall) launchSibling(raw json.RawMessage) { c.start(raw, sessions.AgentRelationSibling) }

// start starts a session for the calling one: admitted against the start bounds, launched as
// the launcher through the console's own route, recorded with its lineage, then given its
// prompt as its first message.
func (c *agentCall) start(raw json.RawMessage, relation string) {
	var args sessionStartArgs
	if !c.decode(raw, &args) {
		return
	}
	if strings.TrimSpace(args.Prompt) == "" || len(args.Prompt) > agentPromptMax {
		c.invalid("prompt must hold the task, at most 256 KiB")
		return
	}
	switch {
	case args.Mode != "" && args.Mode != "async" && args.Mode != "wait":
		c.invalid("mode must be async or wait")
		return
	case args.Isolation != "" && args.Isolation != "shared" && args.Isolation != "worktree":
		c.invalid("isolation must be shared or worktree")
		return
	case args.Isolation != "worktree" && (args.BaseRef != "" || args.StartFromOrigin):
		c.invalid("base_ref and start_from_origin start a worktree: use them with isolation worktree")
		return
	case args.TimeoutMS < 0 || time.Duration(args.TimeoutMS)*time.Millisecond > agentWaitMax:
		c.invalid("timeout_ms must be at most 900000")
		return
	case args.RunOn != "" && !license.EditionCovers(c.a.edition(), CrossUserSessionMCPMinEdition):
		c.fail(agentEditionRefusal(CrossUserSessionMCPMinEdition, "Running a session on a remote node requires Olivares AI Business."))
		return
	}
	grant, err := c.a.module.AdmitAgentStart(c.ctx(), c.tenant, c.session, c.launcher)
	if err != nil {
		c.fail(err)
		return
	}
	released := false
	release := func() {
		if !released && grant.Release != nil {
			released = true
			grant.Release()
		}
	}
	defer release()
	body, err := c.startBody(args, grant)
	if err != nil {
		c.fail(err)
		return
	}
	grant.Ask.Tool, grant.Ask.Prompt = c.tool, args.Prompt
	// The launch holds the start to the grant: no more than this session holds, under the
	// template revision it was admitted under.
	response, err := c.launchRoute(sessions.WithAgentStart(c.ctx(), grant), http.MethodPost, sessionsRunsPath, body)
	if err != nil {
		c.fail(err)
		return
	}
	if !succeeded(response) {
		c.answer(response)
		return
	}
	var started struct {
		RunRef string `json:"run_ref"`
		State  string `json:"state"`
	}
	if json.Unmarshal(response.body.Bytes(), &started) != nil || started.RunRef == "" {
		c.answer(response)
		return
	}
	if err := c.a.module.RecordAgentStart(c.ctx(), c.tenant, c.session, grant, started.RunRef, relation); err != nil {
		c.fail(err)
		return
	}
	release()
	var events <-chan sessions.AgentEvent
	if args.Mode == "wait" && c.a.watch != nil {
		var stop func()
		events, stop = c.a.watch(c.tenant, started.RunRef)
		defer stop()
	}
	out := map[string]any{"relation": relation, "delegation_depth": grant.Depth, "run": c.body(response)}
	delivery, err := c.a.module.AgentDeliver(c.ctx(), c.tenant, c.session, c.launcher, started.RunRef, args.Prompt, sessions.AgentSendQueue, false)
	if err != nil {
		status, message := sessions.AgentStatusCode(err)
		out["prompt_error"] = map[string]any{"http_status": status, "message": message}
		c.ok(out)
		return
	}
	out["prompt"] = delivery
	if args.Mode != "wait" {
		if s, err := c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, started.RunRef, false); err == nil {
			out["session"] = s
		}
		c.ok(out)
		return
	}
	for k, v := range c.awaitEvent(started.RunRef, events, args.TimeoutMS, true) {
		out[k] = v
	}
	c.ok(out)
}

// startBody is the console's start request for args: the calling session's own folder, tool
// account, isolation and permission mode unless args name others, never a permission mode
// above the calling session's.
func (c *agentCall) startBody(args sessionStartArgs, grant sessions.AgentStartGrant) (map[string]any, error) {
	mode, template, err := grant.StartTerms(args.PermissionMode)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	set := func(key, value string) {
		if value != "" {
			body[key] = value
		}
	}
	set("permission_mode", mode)
	// The calling session's template, in its own mode only: without it a template's mode (edits
	// and commands is dontAsk with an allowlist) would start bare, wider than the calling
	// session and held for a person's approval as a critical launch. A narrower mode starts
	// without it, since resuming a session re-applies its template's own mode.
	set("template_id", template)
	set("model", args.Model)
	set("effort", args.Effort)
	set("name", args.Title)
	set("run_on", args.RunOn)
	if args.RunOn == "" {
		set("workspace_ref", firstNonEmptyStr(args.Workspace, grant.WorkspaceRef))
		// The confinement of the session that starts it, never a weaker one.
		set("isolation", grant.Isolation)
	}
	profile, err := c.startProfile(args, grant)
	if err != nil {
		return nil, err
	}
	set("provider_profile_ref", profile)
	if args.Isolation == "worktree" {
		body["worktree"] = true
		from := args.BaseRef
		if args.StartFromOrigin {
			if from, err = c.a.module.AgentOriginCommit(c.ctx(), c.tenant, c.session, c.launcher, args.BaseRef); err != nil {
				return nil, err
			}
		}
		set("worktree_from", from)
	}
	return body, nil
}

// startProfile is the tool account a start runs under: the one named, else this session's
// own when the tool is its own or unnamed, else the first of the launcher's accounts for
// that tool, a ready one first. A tool its vendor replaced, with no account of the launcher's,
// is answered with the tool that replaced it.
func (c *agentCall) startProfile(args sessionStartArgs, grant sessions.AgentStartGrant) (string, error) {
	if args.Account != "" {
		return args.Account, nil
	}
	tool := strings.ToLower(strings.TrimSpace(args.Tool))
	if alias, ok := agentToolAliases[tool]; ok {
		tool = alias
	}
	self, err := c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, c.session.SessionRunRef, false)
	if err != nil {
		return "", err
	}
	if tool == "" || tool == self.Tool {
		return grant.ProfileRef, nil
	}
	response := c.route(http.MethodGet, "/v1/m/sessions/provider-profiles", nil)
	if !succeeded(response) {
		return "", &agentRefusal{status: http.StatusForbidden, message: "your launcher's tool accounts cannot be read; name account"}
	}
	var list struct {
		Items []struct {
			Ref      string `json:"profile_ref"`
			Driver   string `json:"driver"`
			Operable bool   `json:"operable"`
		} `json:"items"`
	}
	if json.Unmarshal(response.body.Bytes(), &list) != nil {
		return "", &agentRefusal{status: http.StatusBadGateway, message: "the tool accounts could not be read; name account"}
	}
	account := func(driver string) string {
		chosen := ""
		for _, item := range list.Items {
			if item.Driver != driver {
				continue
			}
			if item.Operable {
				return item.Ref
			}
			if chosen == "" {
				chosen = item.Ref
			}
		}
		return chosen
	}
	chosen := account(tool)
	if next, ok := agentToolSuccessors[tool]; ok && chosen == "" {
		if next == self.Tool {
			return grant.ProfileRef, nil
		}
		chosen = account(next)
	}
	if chosen == "" {
		return "", &agentRefusal{status: http.StatusNotFound, message: fmt.Sprintf("your launcher has no account for %s; olivares_session_capabilities lists the tools and accounts", tool)}
	}
	return chosen, nil
}

func (c *agentCall) wait(raw json.RawMessage) {
	var args sessionWaitArgs
	if !c.decode(raw, &args) {
		return
	}
	if args.TimeoutMS < 0 || time.Duration(args.TimeoutMS)*time.Millisecond > agentWaitMax {
		c.invalid("timeout_ms must be at most 900000")
		return
	}
	s, ok := c.target(args.RunRef, reachRead)
	if !ok {
		return
	}
	var events <-chan sessions.AgentEvent
	if c.a.watch != nil {
		var stop func()
		events, stop = c.a.watch(c.tenant, s.RunRef)
		defer stop()
	}
	c.ok(c.awaitEvent(s.RunRef, events, args.TimeoutMS, false))
}

// awaitEvent waits for runRef to stop working, for its next event, or for the timeout. fresh
// says the session was just given work, so its state is not read as finished until an event
// says so or the state moves on.
func (c *agentCall) awaitEvent(runRef string, events <-chan sessions.AgentEvent, timeoutMS int, fresh bool) map[string]any {
	timeout := agentWaitDefault
	if timeoutMS > 0 {
		timeout = time.Duration(timeoutMS) * time.Millisecond
	}
	// The call outlives the server's write bound; a writer without deadlines needs none.
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Now().Add(timeout + 30*time.Second))
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(agentWaitPoll)
	defer ticker.Stop()
	read := func() (sessions.AgentSession, bool) {
		s, err := c.a.module.AgentSession(c.ctx(), c.tenant, c.session, c.launcher, runRef, false)
		return s, err == nil
	}
	settled := func(s sessions.AgentSession) bool {
		switch s.Status {
		case "pending", "running":
			return false
		case "idle":
			return !fresh
		}
		return true
	}
	if s, ok := read(); ok && settled(s) {
		return map[string]any{"session": s, "settled": true}
	}
	for {
		select {
		case ev := <-events:
			s, _ := read()
			return map[string]any{"session": s, "event": ev, "settled": true}
		case <-ticker.C:
			s, ok := read()
			if ok && (s.Status == "running" || s.Status == "pending") {
				fresh = false
			}
			if ok && settled(s) {
				return map[string]any{"session": s, "settled": true}
			}
		case <-timer.C:
			s, _ := read()
			return map[string]any{"session": s, "settled": false, "timed_out": true}
		case <-c.ctx().Done():
			s, _ := read()
			return map[string]any{"session": s, "settled": false}
		}
	}
}

func (c *agentCall) interrupt(raw json.RawMessage) {
	var args sessionRefArgs
	if !c.decode(raw, &args) {
		return
	}
	s, ok := c.target(args.RunRef, reachInterrupt)
	if !ok {
		return
	}
	if s.Self {
		c.invalid("a session does not interrupt itself")
		return
	}
	c.audit("interrupt", s.RunRef, nil)
	ctx := sessions.WithAgentActor(c.ctx(), c.session.SessionIdentity)
	c.answer(c.routeIn(ctx, http.MethodPost, runPath(s.RunRef, "/interrupt"), map[string]any{}, nil,
		func(w http.ResponseWriter, r *http.Request) { c.a.serve(w, r, c.launcher) }))
}

func (c *agentCall) cancel(raw json.RawMessage) {
	var args sessionCancelArgs
	if !c.decode(raw, &args) {
		return
	}
	s, ok := c.target(args.RunRef, reachCancel)
	if !ok {
		return
	}
	if s.Self {
		c.invalid("a session does not cancel itself; finish its turn instead")
		return
	}
	response := c.route(http.MethodPost, runPath(s.RunRef, "/stop"), map[string]any{})
	c.audit("cancel", s.RunRef, map[string]any{"keep_children": args.KeepChildren})
	if !succeeded(response) || args.KeepChildren {
		c.answer(response)
		return
	}
	stopped, err := c.a.module.CancelAgentTree(c.ctx(), c.tenant, s.RunRef, "session:"+c.session.SessionIdentity, model.ActorAgent)
	out := map[string]any{"run": c.body(response), "cascade_stopped": stopped}
	if err != nil {
		_, message := sessions.AgentStatusCode(err)
		out["cascade_error"] = message
	}
	c.ok(out)
}

func (c *agentCall) queue(raw json.RawMessage) {
	var args sessionQueueArgs
	if !c.decode(raw, &args) {
		return
	}
	read, use := false, reachQueue
	switch args.Action {
	case "list", "read":
		read, use = true, reachRead
	case "edit", "reorder", "cancel", "promote_to_steer":
		use.more = "queue: " + args.Action + " " + args.ID + " " + args.Text
	default:
		c.invalid("action must be list, read, edit, reorder, cancel or promote_to_steer")
		return
	}
	if args.Action != "list" && args.Action != "reorder" && !validSessionToolID(model.ID(args.ID)) {
		c.invalid("id must be a queued message's id")
		return
	}
	if args.Action == "edit" && strings.TrimSpace(args.Text) == "" {
		c.invalid("edit needs the new text")
		return
	}
	s, ok := c.target(args.RunRef, use)
	if !ok {
		return
	}
	if !read {
		c.audit("queue", s.RunRef, map[string]any{"action": args.Action, "id": args.ID})
	}
	switch args.Action {
	case "list":
		c.answer(c.route(http.MethodGet, runPath(s.RunRef, "/queue"), nil))
	case "read":
		response := c.route(http.MethodGet, runPath(s.RunRef, "/queue"), nil)
		if !succeeded(response) {
			c.answer(response)
			return
		}
		var queue struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.Unmarshal(response.body.Bytes(), &queue)
		for _, item := range queue.Items {
			if item["id"] == args.ID {
				c.ok(item)
				return
			}
		}
		c.fail(&agentRefusal{status: http.StatusNotFound, message: "that message is not in the queue"})
	case "edit":
		c.answer(c.route(http.MethodPatch, runPath(s.RunRef, "/queue/", url.PathEscape(args.ID)), map[string]any{"text": args.Text}))
	case "reorder":
		c.answer(c.route(http.MethodPut, runPath(s.RunRef, "/queue"), map[string]any{"ids": args.IDs}))
	case "cancel":
		c.answer(c.route(http.MethodDelete, runPath(s.RunRef, "/queue/", url.PathEscape(args.ID)), nil))
	case "promote_to_steer":
		c.answer(c.route(http.MethodPost, runPath(s.RunRef, "/queue/", url.PathEscape(args.ID), "/steer"), map[string]any{}))
	}
}
