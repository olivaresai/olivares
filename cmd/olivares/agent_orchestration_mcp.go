// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/loopback"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

const (
	// agentOrchestrationMCPPath is the governed agent-facing sessions orchestration MCP endpoint.
	agentOrchestrationMCPPath = "/mcp/sessions"

	orchToolSessionCreate    = "session_create"
	orchToolSessionSend      = "session_send"
	orchToolSessionWait      = "session_wait"
	orchToolSessionRead      = "session_read"
	orchToolSessionList      = "session_list"
	orchToolSessionInterrupt = "session_interrupt"

	orchWaitDefault                 = 30 * time.Second
	orchWaitMax                     = 15 * time.Minute
	orchWaitPollInterval            = agentWaitPoll
	orchMaxConcurrentWaitsPerCaller = 8
)

var validOrchRunRefRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type orchSessionCreateArgs struct {
	WorkspaceRef       string `json:"workspace_ref,omitempty"`
	ProviderProfileRef string `json:"provider_profile_ref,omitempty"`
	TemplateID         string `json:"template_id,omitempty"`
	PermissionMode     string `json:"permission_mode,omitempty"`
	Transport          string `json:"transport,omitempty"`
	Isolation          string `json:"isolation,omitempty"`
	Model              string `json:"model,omitempty"`
	Effort             string `json:"effort,omitempty"`
	Name               string `json:"name,omitempty"`
	Worktree           bool   `json:"worktree,omitempty"`
	WorktreeFrom       string `json:"worktree_from,omitempty"`
	Prompt             string `json:"prompt,omitempty"`
	IdempotencyKey     string `json:"idempotency_key,omitempty"`
}

type orchSessionSendArgs struct {
	RunRef string `json:"run_ref"`
	Text   string `json:"text"`
	Mode   string `json:"mode,omitempty"` // auto | input | queue | steer
}

type orchSessionWaitArgs struct {
	RunRef    string `json:"run_ref"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

type orchSessionReadArgs struct {
	RunRef string `json:"run_ref"`
	View   string `json:"view,omitempty"` // summary | messages | events | activity
	Limit  int    `json:"limit,omitempty"`
}

type orchSessionListArgs struct {
	State              string `json:"state,omitempty"`
	ProviderProfileRef string `json:"provider_profile_ref,omitempty"`
	Archived           *bool  `json:"archived,omitempty"`
	Limit              int    `json:"limit,omitempty"`
	Cursor             string `json:"cursor,omitempty"`
}

type orchSessionInterruptArgs struct {
	RunRef string `json:"run_ref"`
}

type orchCaller struct {
	principal  auth.Principal
	tenant     model.TenantID
	bearer     string
	callerKind string
}

// agentOrchestrationMCPHandler serves the governed agent-facing sessions orchestration
// MCP endpoint (/mcp/sessions) for accountable user and agent API bearer credentials.
// Confined sessions inside Olivares coordinate through /session/mcp over their loopback
// listener instead. When session tools are enabled on the agent gateway listener,
// /mcp/sessions is mounted alongside /session/mcp and is the path on that listener that
// accepts user and agent API bearer tokens. Every request enforces the tenant's
// session-tools switch, routes through the engine's real authorization, launch,
// approval, step-up, and output-redaction gates, and seals every tool invocation in
// the tenant's signed audit ledger.
type agentOrchestrationMCPHandler struct {
	store              store.Store
	authr              *auth.Authenticator
	api                *api.Server
	sessions           *sessions.Module
	enabled            func(context.Context, model.TenantID) (bool, error)
	observe            func(model.TenantID, string) (<-chan sessions.AgentEvent, func())
	defaultWait        time.Duration
	maxWait            time.Duration
	pollInterval       time.Duration
	maxConcurrentWaits int

	waitMu    sync.Mutex
	waitSlots map[string]int
}

func newAgentOrchestrationMCPHandler(eng *engine) *agentOrchestrationMCPHandler {
	if eng == nil {
		return nil
	}
	return &agentOrchestrationMCPHandler{
		store:              eng.store,
		authr:              eng.authr,
		api:                eng.api,
		sessions:           eng.sessionsMod,
		observe:            sessions.ObserveAgentSession,
		defaultWait:        orchWaitDefault,
		maxWait:            orchWaitMax,
		pollInterval:       orchWaitPollInterval,
		maxConcurrentWaits: orchMaxConcurrentWaitsPerCaller,
		waitSlots:          make(map[string]int),
	}
}

func (m *mcpManagement) ServeSessionsOrchestrationHTTP(w http.ResponseWriter, r *http.Request) {
	if m == nil || m.source != "store" || m.eng == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	m.cacheMu.Lock()
	h := m.orchHandler
	if h == nil {
		h = newAgentOrchestrationMCPHandler(m.eng)
		if h != nil && m.store != nil {
			st := m.store
			h.enabled = func(ctx context.Context, tenant model.TenantID) (bool, error) {
				snapshot, err := st.Get(ctx, tenant)
				if err != nil {
					return false, err
				}
				return snapshot.SessionTools, nil
			}
		}
		m.orchHandler = h
	}
	m.cacheMu.Unlock()
	if h == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h.ServeHTTP(w, r)
}

func (h *agentOrchestrationMCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h == nil || h.api == nil || h.sessions == nil || h.store == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	// 1. Authenticate first so every anonymous request across all HTTP methods fails
	// closed with 401 Unauthorized (preserving the zero-anonymous-loopback invariant),
	// then verify the tenant's session-tools switch.
	caller, status, msg := h.admitCaller(r)
	if status != 0 {
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		if msg != "" {
			http.Error(w, msg, status)
			return
		}
		w.WriteHeader(status)
		return
	}

	// 2. Reject browser Origin headers (MCP orchestration is never a browser surface).
	if r.Header.Get("Origin") != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	// 3. Enforce HTTP POST JSON-RPC 2.0 transport and MCP revision negotiation.
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if !supportedSessionMCPRevision(r.Header.Get("MCP-Protocol-Version")) {
		http.Error(w, "unsupported MCP protocol revision", http.StatusBadRequest)
		return
	}

	var in sessionMCPRequest
	if err := api.DecodeRequestBody(w, r, &in, api.RequestBodySpec{}); err != nil || in.JSONRPC != "2.0" || in.Method == "" || !validSessionRPCID(in.ID) {
		sessionRPCError(w, nil, -32600, api.RequestBodyErrorMessage(err, "Invalid JSON-RPC request"))
		return
	}
	if len(in.ID) == 0 {
		if in.Method != "notifications/initialized" && in.Method != "notifications/cancelled" { //nolint:misspell // external protocol value
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch in.Method {
	case "initialize":
		sessionRPCResult(w, in.ID, map[string]any{
			"protocolVersion": negotiateSessionMCPRevision(in.Params),
			"serverInfo":      map[string]any{"name": "olivares-sessions-orchestration", "version": buildVersion()},
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"instructions":    "Governed Olivares sessions orchestration MCP server. Every session_create, session_send, session_wait, session_read, session_list, and session_interrupt call enforces caller permissions, tenant and user isolation, launch/approval policy, and signed audit logging.",
		})
	case "ping":
		sessionRPCResult(w, in.ID, map[string]any{})
	case "tools/list":
		sessionRPCListTools(w, in.ID, agentOrchestrationTools())
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      json.RawMessage `json:"_meta"`
		}
		if err := strictSessionJSON(bytes.NewReader(in.Params), &call); err != nil {
			sessionRPCError(w, in.ID, -32602, "Provide name and arguments from tools/list")
			return
		}
		h.dispatchToolCall(w, r, caller, in.ID, call.Name, call.Arguments)
	default:
		sessionRPCError(w, in.ID, -32601, "Method not found")
	}
}

func (h *agentOrchestrationMCPHandler) admitCaller(r *http.Request) (orchCaller, int, string) {
	parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return orchCaller{}, http.StatusUnauthorized, ""
	}
	bearer := strings.TrimSpace(parts[1])
	if h.authr == nil {
		return orchCaller{}, http.StatusUnauthorized, ""
	}
	p, err := h.authr.Authenticate(r.Context(), bearer)
	if errors.Is(err, store.ErrStoreUnavailable) {
		return orchCaller{}, http.StatusServiceUnavailable, "sessions orchestration unavailable"
	}
	if err != nil {
		return orchCaller{}, http.StatusUnauthorized, ""
	}
	tenant, code, msg := resolveOrchTenant(r, p)
	if code != 0 {
		return orchCaller{}, code, msg
	}
	if h.enabled != nil {
		enabled, eerr := h.enabled(r.Context(), tenant)
		if eerr != nil {
			return orchCaller{}, http.StatusServiceUnavailable, "sessions orchestration unavailable"
		}
		if !enabled {
			return orchCaller{}, http.StatusNotFound, ""
		}
	}
	kind := string(p.Kind)
	if kind == "" {
		kind = model.ActorUser
	}
	return orchCaller{
		principal:  p,
		tenant:     tenant,
		bearer:     bearer,
		callerKind: kind,
	}, 0, ""
}

func resolveOrchTenant(r *http.Request, p auth.Principal) (model.TenantID, int, string) {
	if raw := strings.TrimSpace(r.Header.Get("X-Olivares-Tenant")); raw != "" {
		tenant, err := model.ParseTenantID(raw)
		if err != nil || tenant.IsZero() || tenant.IsSystem() {
			return "", http.StatusBadRequest, "invalid X-Olivares-Tenant header"
		}
		if p.ExcludedFrom(tenant) || (!p.IsMember(tenant) && !p.Superadmin) {
			return "", http.StatusForbidden, "caller is not a member of the requested organization"
		}
		return tenant, 0, ""
	}
	var eligible []model.TenantID
	for _, t := range p.Tenants() {
		if t.IsZero() || t.IsSystem() || p.ExcludedFrom(t) {
			continue
		}
		eligible = append(eligible, t)
	}
	switch len(eligible) {
	case 1:
		return eligible[0], 0, ""
	case 0:
		return "", http.StatusForbidden, "provide X-Olivares-Tenant for an organization you belong to"
	default:
		return "", http.StatusBadRequest, "X-Olivares-Tenant is required when the credential belongs to multiple organizations"
	}
}

func agentOrchestrationTools() []mcpc.Tool {
	return []mcpc.Tool{
		sessionTool(orchToolSessionCreate,
			"Create and launch a governed agent session under the caller's permissions, launch policies, and step-up/approval gates. Optional prompt sends or queues the initial turn.",
			orchSessionCreateArgs{}, nil, false),
		sessionTool(orchToolSessionSend,
			"Send or queue a message turn to an authorized session (mode: auto | input | queue | steer). In auto mode, a stopped resumable session is woken automatically.",
			orchSessionSendArgs{}, []string{"run_ref", "text"}, false),
		sessionTool(orchToolSessionWait,
			"Wait up to timeout_ms (default 30000, max 900000) for an authorized session to finish its active turn, request approval, or settle without consuming delegated parent notifications. Returns run metadata plus event kind, status, and timestamp; call session_read to inspect output.",
			orchSessionWaitArgs{}, []string{"run_ref"}, true),
		sessionTool(orchToolSessionRead,
			"Read an authorized session's summary, redacted messages, lifecycle events, or live activity (view: summary | messages | events | activity).",
			orchSessionReadArgs{}, []string{"run_ref"}, true),
		sessionTool(orchToolSessionList,
			"List sessions visible to the authenticated caller within their organization.",
			orchSessionListArgs{}, nil, true),
		sessionTool(orchToolSessionInterrupt,
			"Interrupt the active turn of an authorized running session without deleting its conversation.",
			orchSessionInterruptArgs{}, []string{"run_ref"}, false),
	}
}

func (h *agentOrchestrationMCPHandler) dispatchToolCall(
	w http.ResponseWriter,
	r *http.Request,
	caller orchCaller,
	id json.RawMessage,
	toolName string,
	rawArgs json.RawMessage,
) {
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = []byte(`{}`)
	}
	ctx := r.Context()
	switch toolName {
	case orchToolSessionCreate:
		h.handleCreate(ctx, w, caller, id, rawArgs)
	case orchToolSessionSend:
		h.handleSend(ctx, w, caller, id, rawArgs)
	case orchToolSessionWait:
		h.handleWait(ctx, w, caller, id, rawArgs)
	case orchToolSessionRead:
		h.handleRead(ctx, w, caller, id, rawArgs)
	case orchToolSessionList:
		h.handleList(ctx, w, caller, id, rawArgs)
	case orchToolSessionInterrupt:
		h.handleInterrupt(ctx, w, caller, id, rawArgs)
	default:
		sessionRPCError(w, id, -32602, "Unknown tool; inspect tools/list")
	}
}

func (h *agentOrchestrationMCPHandler) handleCreate(ctx context.Context, w http.ResponseWriter, caller orchCaller, id json.RawMessage, rawArgs json.RawMessage) {
	var args orchSessionCreateArgs
	if err := strictSessionJSON(bytes.NewReader(rawArgs), &args); err != nil {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionCreate, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid session_create arguments"), nil)
		return
	}
	if len(args.Prompt) > agentPromptMax {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionCreate, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "prompt must be at most 256 KiB"), nil)
		return
	}
	if len(args.IdempotencyKey) > 128 {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionCreate, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "idempotency_key must be at most 128 characters"), nil)
		return
	}

	// Write signed pre-action audit intent BEFORE executing the mutation (B6).
	if !h.recordMutationIntent(ctx, w, caller, id, orchToolSessionCreate, "") {
		return
	}

	body := map[string]any{}
	setStr := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			body[k] = strings.TrimSpace(v)
		}
	}
	setStr("workspace_ref", args.WorkspaceRef)
	setStr("provider_profile_ref", args.ProviderProfileRef)
	setStr("template_id", args.TemplateID)
	setStr("permission_mode", args.PermissionMode)
	setStr("transport", args.Transport)
	setStr("isolation", args.Isolation)
	setStr("model", args.Model)
	setStr("effort", args.Effort)
	setStr("name", args.Name)
	setStr("worktree_from", args.WorktreeFrom)
	if args.Worktree {
		body["worktree"] = true
	}

	idemKey := strings.TrimSpace(args.IdempotencyKey)
	var extraHdr http.Header
	if idemKey != "" {
		extraHdr = make(http.Header)
		extraHdr.Set("Idempotency-Key", idemKey)
	}
	resp := h.callAPIAsBearer(ctx, caller, http.MethodPost, sessionsRunsPath, body, extraHdr)
	st, rawBody, hdr := orchResponseBytes(resp)
	if resp.overflow {
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionCreate, "", st, rawBody, hdr)
		return
	}

	var created map[string]any
	_ = json.Unmarshal(rawBody, &created)
	runRef, _ := created["run_ref"].(string)
	replayed := hdr != nil && strings.EqualFold(hdr.Get("Idempotency-Replayed"), "true")
	if replayed && created != nil {
		created["replayed"] = true
	}

	// Send or queue the initial prompt on BOTH 201 Created AND 202 Accepted (held for approval, R3).
	// When an idempotency_key is provided, derive a deterministic command_id so retries deduplicate
	// on /input and /queue instead of sending the prompt a second time (N7).
	if (st == http.StatusCreated || st == http.StatusAccepted) && runRef != "" && strings.TrimSpace(args.Prompt) != "" {
		var cmdID string
		if idemKey != "" {
			cmdID = orchIdempotentCommandID(idemKey)
		}
		if replayed && cmdID == "" {
			created["prompt_sent"] = "unknown"
			patched, _ := json.Marshal(created)
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionCreate, runRef, st, patched, hdr)
			return
		}
		queueBody := map[string]any{"text": args.Prompt}
		if cmdID != "" {
			queueBody["command_id"] = cmdID
		}
		var sendResp *sessionAPIResponse
		queuedOnly := st == http.StatusAccepted
		if !queuedOnly {
			if turnPayload, err := sessionTurnBody(created, args.Prompt); err == nil {
				if cmdID != "" {
					turnPayload["command_id"] = cmdID
				}
				sendResp = h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/input"), turnPayload, nil)
				if sendResp.status == http.StatusConflict {
					queuedOnly = true
					sendResp = h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), queueBody, nil)
				}
			} else {
				queuedOnly = true
				sendResp = h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), queueBody, nil)
			}
		} else {
			sendResp = h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), queueBody, nil)
		}
		sStatus, sBytes, _ := orchResponseBytes(sendResp)
		if sStatus >= 400 {
			var pErr any
			_ = json.Unmarshal(sBytes, &pErr)
			created["prompt_error"] = map[string]any{"http_status": sStatus, "body": pErr}
		} else {
			created["prompt_sent"] = true
			if queuedOnly {
				created["prompt_queued"] = true
			}
		}
		patched, _ := json.Marshal(created)
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionCreate, runRef, st, patched, hdr)
		return
	}
	if replayed && created != nil {
		patched, _ := json.Marshal(created)
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionCreate, runRef, st, patched, hdr)
		return
	}
	h.finishMutatedCall(ctx, w, caller, id, orchToolSessionCreate, runRef, st, rawBody, hdr)
}

// orchIdempotentCommandID derives a deterministic canonical lowercase RFC 4122 UUID
// (version 5 layout) from a session_create idempotency_key so retries pass the same
// command_id to /runs/{ref}/input and /runs/{ref}/queue and never send the prompt twice.
func orchIdempotentCommandID(idempotencyKey string) string {
	sum := sha256.Sum256([]byte("olivares.mcp.sessions.create_prompt.v1\x00" + idempotencyKey))
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func (h *agentOrchestrationMCPHandler) handleSend(ctx context.Context, w http.ResponseWriter, caller orchCaller, id json.RawMessage, rawArgs json.RawMessage) {
	var args orchSessionSendArgs
	if err := strictSessionJSON(bytes.NewReader(rawArgs), &args); err != nil {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionSend, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid session_send arguments"), nil)
		return
	}
	runRef := strings.TrimSpace(args.RunRef)
	if !validOrchRunRefRe.MatchString(runRef) {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionSend, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid run_ref"), nil)
		return
	}
	if strings.TrimSpace(args.Text) == "" || len(args.Text) > agentPromptMax {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionSend, runRef, http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "text is required and must be at most 256 KiB"), nil)
		return
	}
	mode := strings.TrimSpace(args.Mode)
	if mode == "" {
		mode = "auto"
	}
	switch mode {
	case "auto", "input", "queue", "steer":
	default:
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionSend, runRef, http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "mode must be auto, input, queue, or steer"), nil)
		return
	}

	// Write signed pre-action audit intent BEFORE executing any send/resume mutation (B6).
	if !h.recordMutationIntent(ctx, w, caller, id, orchToolSessionSend, runRef) {
		return
	}

	switch mode {
	case "queue":
		resp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), map[string]any{"text": args.Text}, nil)
		st, rawBody, hdr := orchResponseBytes(resp)
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, st, rawBody, hdr)
	case "steer":
		qResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), map[string]any{"text": args.Text}, nil)
		qSt, qBody, qHdr := orchResponseBytes(qResp)
		if qSt >= 400 {
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, qBody, qHdr)
			return
		}
		var queued map[string]any
		_ = json.Unmarshal(qBody, &queued)
		if qid, _ := queued["id"].(string); qid != "" {
			sResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue/"+url.PathEscape(qid)+"/steer"), map[string]any{}, nil)
			sSt, sBody, sHdr := orchResponseBytes(sResp)
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, sSt, sBody, sHdr)
			return
		}
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, qBody, qHdr)
	default: // "auto" or "input"
		getResp := h.callAPIAsBearer(ctx, caller, http.MethodGet, orchRunPath(runRef, ""), nil, nil)
		getSt, getBody, getHdr := orchResponseBytes(getResp)
		if getSt == http.StatusNotFound || getResp.overflow {
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, getSt, getBody, getHdr)
			return
		}
		var runDoc map[string]any
		if getSt == http.StatusOK {
			_ = json.Unmarshal(getBody, &runDoc)
		} else if mode == "auto" && getSt == http.StatusForbidden {
			qResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), map[string]any{"text": args.Text}, nil)
			qSt, qBody, qHdr := orchResponseBytes(qResp)
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, qBody, qHdr)
			return
		} else {
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, getSt, getBody, getHdr)
			return
		}

		// In auto mode, wake a stopped resumable session after queueing the message (R4).
		runState, _ := runDoc["state"].(string)
		if mode == "auto" && runState == "stopped" {
			h.queueAndResumeStopped(ctx, w, caller, id, runRef, args.Text)
			return
		}

		turnPayload, err := sessionTurnBody(runDoc, args.Text)
		if err != nil {
			if mode == "auto" {
				qResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), map[string]any{"text": args.Text}, nil)
				qSt, qBody, qHdr := orchResponseBytes(qResp)
				h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, qBody, qHdr)
				return
			}
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, err.Error()), nil)
			return
		}
		inResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/input"), turnPayload, nil)
		inSt, inBody, inHdr := orchResponseBytes(inResp)
		if mode == "auto" && inSt == http.StatusConflict {
			// Check whether the session transitioned to stopped right before /input; if so, queue and resume (R4).
			latestResp := h.callAPIAsBearer(ctx, caller, http.MethodGet, orchRunPath(runRef, ""), nil, nil)
			if latestSt, latestBytes, _ := orchResponseBytes(latestResp); latestSt == http.StatusOK {
				var latestDoc map[string]any
				_ = json.Unmarshal(latestBytes, &latestDoc)
				if st, _ := latestDoc["state"].(string); st == "stopped" {
					h.queueAndResumeStopped(ctx, w, caller, id, runRef, args.Text)
					return
				}
			}
			qResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), map[string]any{"text": args.Text}, nil)
			qSt, qBody, qHdr := orchResponseBytes(qResp)
			h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, qBody, qHdr)
			return
		}
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, inSt, inBody, inHdr)
	}
}

func (h *agentOrchestrationMCPHandler) queueAndResumeStopped(
	ctx context.Context,
	w http.ResponseWriter,
	caller orchCaller,
	id json.RawMessage,
	runRef string,
	text string,
) {
	qResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/queue"), map[string]any{"text": text}, nil)
	qSt, qBytes, qHdr := orchResponseBytes(qResp)
	if qSt >= 400 {
		h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, qBytes, qHdr)
		return
	}
	var queued any
	_ = json.Unmarshal(qBytes, &queued)

	resResp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/resume"), map[string]any{}, nil)
	resSt, resBytes, _ := orchResponseBytes(resResp)
	var resBody any
	_ = json.Unmarshal(resBytes, &resBody)

	combined, _ := json.Marshal(map[string]any{
		"delivery": queued,
		"resumed":  resSt < 400,
		"resume": map[string]any{
			"http_status": resSt,
			"body":        resBody,
		},
	})
	h.finishMutatedCall(ctx, w, caller, id, orchToolSessionSend, runRef, qSt, combined, qHdr)
}

func (h *agentOrchestrationMCPHandler) acquireWaitSlot(caller orchCaller) (func(), bool) {
	limit := h.maxConcurrentWaits
	if limit <= 0 {
		limit = orchMaxConcurrentWaitsPerCaller
	}
	actor := caller.principal.Actor()
	if actor == "" {
		actor = caller.principal.CredID.String()
	}
	key := caller.tenant.String() + "\x00" + actor
	h.waitMu.Lock()
	defer h.waitMu.Unlock()
	if h.waitSlots == nil {
		h.waitSlots = make(map[string]int)
	}
	if h.waitSlots[key] >= limit {
		return nil, false
	}
	h.waitSlots[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			h.waitMu.Lock()
			defer h.waitMu.Unlock()
			if cur := h.waitSlots[key] - 1; cur <= 0 {
				delete(h.waitSlots, key)
			} else {
				h.waitSlots[key] = cur
			}
		})
	}, true
}

func (h *agentOrchestrationMCPHandler) handleWait(ctx context.Context, w http.ResponseWriter, caller orchCaller, id json.RawMessage, rawArgs json.RawMessage) {
	var args orchSessionWaitArgs
	if err := strictSessionJSON(bytes.NewReader(rawArgs), &args); err != nil {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid session_wait arguments"), nil)
		return
	}
	runRef := strings.TrimSpace(args.RunRef)
	if !validOrchRunRefRe.MatchString(runRef) {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid run_ref"), nil)
		return
	}
	maxWait := h.maxWait
	if maxWait <= 0 {
		maxWait = orchWaitMax
	}
	if args.TimeoutMS < 0 || time.Duration(args.TimeoutMS)*time.Millisecond > maxWait {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, runRef, http.StatusBadRequest,
			orchErrJSON(http.StatusBadRequest, fmt.Sprintf("timeout_ms must be between 0 and %d", maxWait.Milliseconds())), nil)
		return
	}
	releaseSlot, ok := h.acquireWaitSlot(caller)
	if !ok {
		hdr := make(http.Header)
		hdr.Set("Retry-After", "2")
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, runRef, http.StatusTooManyRequests,
			orchCodeErrJSON("too_many_waits", "too many concurrent session_wait calls for this caller"), hdr)
		return
	}
	defer releaseSlot()

	timeout := h.defaultWait
	if timeout <= 0 {
		timeout = orchWaitDefault
	}
	if args.TimeoutMS > 0 {
		timeout = time.Duration(args.TimeoutMS) * time.Millisecond
	}
	poll := h.pollInterval
	if poll <= 0 {
		poll = orchWaitPollInterval
	}

	readCurrent := func() (map[string]any, int, []byte, http.Header) {
		resp := h.callAPIAsBearer(ctx, caller, http.MethodGet, orchRunPath(runRef, ""), nil, nil)
		st, rawBytes, hdr := orchResponseBytes(resp)
		if st != http.StatusOK {
			return nil, st, rawBytes, hdr
		}
		var doc map[string]any
		_ = json.Unmarshal(rawBytes, &doc)
		return doc, http.StatusOK, rawBytes, hdr
	}

	// Authorize and check cross-user isolation BEFORE opening any observer subscription.
	initial, status, rawErr, hdr := readCurrent()
	if status != http.StatusOK {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, runRef, status, rawErr, hdr)
		return
	}
	targetRef := runRef
	if resolved, _ := initial["run_ref"].(string); resolved != "" {
		targetRef = resolved
	}

	isSettled := func(doc map[string]any) bool {
		st, _ := doc["state"].(string)
		if st == "" {
			st, _ = doc["status"].(string)
		}
		switch st {
		case "pending", "running":
			return false
		default:
			return st != ""
		}
	}
	if isSettled(initial) {
		out, _ := json.Marshal(map[string]any{"run": initial, "settled": true, "timed_out": false})
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, targetRef, http.StatusOK, out, nil)
		return
	}

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout + 30*time.Second))

	var events <-chan sessions.AgentEvent
	if h.observe != nil {
		var stop func()
		events, stop = h.observe(caller.tenant, targetRef)
		defer stop()
	}

	// Re-read once after subscribing so a transition between initial read and subscribe cannot be missed.
	if afterSub, st, _, _ := readCurrent(); st == http.StatusOK && isSettled(afterSub) {
		out, _ := json.Marshal(map[string]any{"run": afterSub, "settled": true, "timed_out": false})
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, targetRef, http.StatusOK, out, nil)
		return
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for {
		select {
		case ev := <-events:
			cur, st, _, _ := readCurrent()
			if st != http.StatusOK {
				cur = initial
			}
			out, _ := json.Marshal(map[string]any{
				"run":       cur,
				"event":     sanitizeWaitEvent(targetRef, ev),
				"settled":   true,
				"timed_out": false,
			})
			h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, targetRef, http.StatusOK, out, nil)
			return
		case <-ticker.C:
			cur, st, _, _ := readCurrent()
			if st == http.StatusOK && isSettled(cur) {
				out, _ := json.Marshal(map[string]any{"run": cur, "settled": true, "timed_out": false})
				h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, targetRef, http.StatusOK, out, nil)
				return
			}
		case <-timer.C:
			cur, st, _, _ := readCurrent()
			if st != http.StatusOK {
				cur = initial
			}
			out, _ := json.Marshal(map[string]any{"run": cur, "settled": isSettled(cur), "timed_out": !isSettled(cur)})
			h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionWait, targetRef, http.StatusOK, out, nil)
			return
		case <-ctx.Done():
			cur, st, _, _ := readCurrent()
			if st != http.StatusOK {
				cur = initial
			}
			out, _ := json.Marshal(map[string]any{"run": cur, "settled": false, "timed_out": false, "cancelled": true}) //nolint:misspell // the tool's wire field
			h.finishReadOrRejectedCall(context.WithoutCancel(ctx), w, caller, id, orchToolSessionWait, targetRef, http.StatusOK, out, nil)
			return
		}
	}
}

// orchWaitEvent is the metadata-only event summary returned by session_wait.
// It intentionally omits Summary, HeadSHA, Branch, SID, and Reason so a caller
// holding sessions:run:read without sessions:output:read or content-read rights
// (readsContent) cannot read session output through session_wait; callers read
// session text through session_read, which enforces content gates.
type orchWaitEvent struct {
	Event      string `json:"event"`
	RunRef     string `json:"run_ref"`
	Status     string `json:"status"`
	OccurredAt string `json:"occurred_at"`
}

func sanitizeWaitEvent(targetRef string, ev sessions.AgentEvent) orchWaitEvent {
	ref := ev.ChildRunRef
	if ref == "" {
		ref = targetRef
	}
	return orchWaitEvent{
		Event:      ev.Event,
		RunRef:     ref,
		Status:     ev.Status,
		OccurredAt: ev.At,
	}
}

func (h *agentOrchestrationMCPHandler) handleRead(ctx context.Context, w http.ResponseWriter, caller orchCaller, id json.RawMessage, rawArgs json.RawMessage) {
	var args orchSessionReadArgs
	if err := strictSessionJSON(bytes.NewReader(rawArgs), &args); err != nil {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionRead, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid session_read arguments"), nil)
		return
	}
	runRef := strings.TrimSpace(args.RunRef)
	if !validOrchRunRefRe.MatchString(runRef) {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionRead, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid run_ref"), nil)
		return
	}
	view := strings.TrimSpace(args.View)
	if view == "" {
		view = "summary"
	}
	if args.Limit < 0 || args.Limit > 200 {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionRead, runRef, http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "limit must be between 0 and 200"), nil)
		return
	}

	var suffix string
	switch view {
	case "summary":
		suffix = ""
	case "messages":
		suffix = "/messages"
	case "events":
		suffix = "/events"
	case "activity":
		suffix = "/activity"
	default:
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionRead, runRef, http.StatusBadRequest,
			orchErrJSON(http.StatusBadRequest, "view must be summary, messages, events, or activity"), nil)
		return
	}

	q := url.Values{}
	if args.Limit > 0 && (view == "messages" || view == "events") {
		q.Set("limit", strconv.Itoa(args.Limit))
	}
	path := orchRunPath(runRef, suffix)
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}

	resp := h.callAPIAsBearer(ctx, caller, http.MethodGet, path, nil, nil)
	st, rawBody, hdr := orchResponseBytes(resp)
	h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionRead, runRef, st, rawBody, hdr)
}

func (h *agentOrchestrationMCPHandler) handleList(ctx context.Context, w http.ResponseWriter, caller orchCaller, id json.RawMessage, rawArgs json.RawMessage) {
	var args orchSessionListArgs
	if err := strictSessionJSON(bytes.NewReader(rawArgs), &args); err != nil {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionList, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid session_list arguments"), nil)
		return
	}
	if args.Limit < 0 || args.Limit > 200 {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionList, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "limit must be between 0 and 200"), nil)
		return
	}

	q := url.Values{}
	if st := strings.TrimSpace(args.State); st != "" {
		q.Set("state", st)
	}
	if prof := strings.TrimSpace(args.ProviderProfileRef); prof != "" {
		q.Set("provider_profile_ref", prof)
	}
	if args.Archived != nil {
		q.Set("archived", strconv.FormatBool(*args.Archived))
	}
	if args.Limit > 0 {
		q.Set("limit", strconv.Itoa(args.Limit))
	}
	if cur := strings.TrimSpace(args.Cursor); cur != "" {
		q.Set("cursor", cur)
		q.Set("pagination", "cursor")
	}
	path := sessionsRunsPath
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	resp := h.callAPIAsBearer(ctx, caller, http.MethodGet, path, nil, nil)
	st, rawBody, hdr := orchResponseBytes(resp)
	h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionList, "", st, rawBody, hdr)
}

func (h *agentOrchestrationMCPHandler) handleInterrupt(ctx context.Context, w http.ResponseWriter, caller orchCaller, id json.RawMessage, rawArgs json.RawMessage) {
	var args orchSessionInterruptArgs
	if err := strictSessionJSON(bytes.NewReader(rawArgs), &args); err != nil {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionInterrupt, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid session_interrupt arguments"), nil)
		return
	}
	runRef := strings.TrimSpace(args.RunRef)
	if !validOrchRunRefRe.MatchString(runRef) {
		h.finishReadOrRejectedCall(ctx, w, caller, id, orchToolSessionInterrupt, "", http.StatusBadRequest, orchErrJSON(http.StatusBadRequest, "invalid run_ref"), nil)
		return
	}

	// Write signed pre-action audit intent BEFORE executing the interrupt mutation (B6).
	if !h.recordMutationIntent(ctx, w, caller, id, orchToolSessionInterrupt, runRef) {
		return
	}

	resp := h.callAPIAsBearer(ctx, caller, http.MethodPost, orchRunPath(runRef, "/interrupt"), map[string]any{}, nil)
	st, rawBody, hdr := orchResponseBytes(resp)
	h.finishMutatedCall(ctx, w, caller, id, orchToolSessionInterrupt, runRef, st, rawBody, hdr)
}

func (h *agentOrchestrationMCPHandler) callAPIAsBearer(
	ctx context.Context,
	caller orchCaller,
	method string,
	path string,
	body any,
	extraHeaders http.Header,
) *sessionAPIResponse {
	var rdr *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	// Over HTTP ctx carries the route of this POST. The router would match the call below
	// with that method, whatever its own is, so it starts without it.
	req, err := http.NewRequestWithContext(loopback.Context(ctx), method, path, rdr)
	if err != nil {
		resp := &sessionAPIResponse{header: make(http.Header), status: http.StatusInternalServerError}
		_, _ = resp.Write(orchErrJSON(http.StatusInternalServerError, "request construction failed"))
		return resp
	}
	req.Header.Set("Authorization", "Bearer "+caller.bearer)
	req.Header.Set("X-Olivares-Tenant", caller.tenant.String())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, vals := range extraHeaders {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp := &sessionAPIResponse{header: make(http.Header)}
	h.api.Handler().ServeHTTP(resp, req)
	return resp
}

func orchResponseBytes(resp *sessionAPIResponse) (int, []byte, http.Header) {
	if resp == nil {
		return http.StatusBadGateway, orchCodeErrJSON("bad_gateway", "empty API response"), nil
	}
	if resp.overflow {
		return http.StatusBadGateway, orchCodeErrJSON("response_too_large", "API response exceeded 1 MiB; use a smaller page limit"), nil
	}
	st := resp.status
	if st == 0 {
		st = http.StatusOK
	}
	return st, resp.body.Bytes(), resp.header
}

// recordMutationIntent seals a pre-action audit intent entry before any mutating
// tool touches engine state. If the audit ledger is unavailable, it refuses with
// -32001 BEFORE the mutation executes (B6).
func (h *agentOrchestrationMCPHandler) recordMutationIntent(
	ctx context.Context,
	w http.ResponseWriter,
	caller orchCaller,
	id json.RawMessage,
	toolName string,
	targetRunRef string,
) bool {
	if err := h.appendOrchestrationAudit(ctx, caller, toolName, targetRunRef, 0, "intent"); err != nil {
		sessionRPCError(w, id, -32001, "Audit ledger unavailable; tool execution refused")
		return false
	}
	return true
}

// finishReadOrRejectedCall seals the audit entry for a read-only tool or pre-mutation
// argument rejection, withholding the response if the ledger is unavailable.
func (h *agentOrchestrationMCPHandler) finishReadOrRejectedCall(
	ctx context.Context,
	w http.ResponseWriter,
	caller orchCaller,
	id json.RawMessage,
	toolName string,
	targetRunRef string,
	httpStatus int,
	rawBody []byte,
	headers http.Header,
) {
	if httpStatus == 0 {
		httpStatus = http.StatusOK
	}
	if err := h.appendOrchestrationAudit(ctx, caller, toolName, targetRunRef, httpStatus, "outcome"); err != nil {
		sessionRPCError(w, id, -32001, "Audit ledger unavailable; tool execution refused")
		return
	}
	h.writeRedactedToolResult(w, caller, id, httpStatus, rawBody, headers, "")
}

// finishMutatedCall seals the post-action outcome entry after a mutation has already
// executed. If only this post-action outcome audit fails, it NEVER falsely claims the
// action was refused (B6): it returns the actual HTTP status and response alongside
// an explicit audit_warning so the caller knows the mutation already ran.
func (h *agentOrchestrationMCPHandler) finishMutatedCall(
	ctx context.Context,
	w http.ResponseWriter,
	caller orchCaller,
	id json.RawMessage,
	toolName string,
	targetRunRef string,
	httpStatus int,
	rawBody []byte,
	headers http.Header,
) {
	if httpStatus == 0 {
		httpStatus = http.StatusOK
	}
	var auditWarning string
	if err := h.appendOrchestrationAudit(ctx, caller, toolName, targetRunRef, httpStatus, "outcome"); err != nil {
		if httpStatus >= 400 {
			auditWarning = "inner call returned an error response; post-action MCP outcome audit write failed (inspect http_status and body before retrying)"
		} else {
			auditWarning = "action executed; post-action MCP outcome audit write failed (inner route audit already committed; do not retry blindly)"
		}
	}
	h.writeRedactedToolResult(w, caller, id, httpStatus, rawBody, headers, auditWarning)
}

func (h *agentOrchestrationMCPHandler) writeRedactedToolResult(
	w http.ResponseWriter,
	caller orchCaller,
	id json.RawMessage,
	httpStatus int,
	rawBody []byte,
	headers http.Header,
	auditWarning string,
) {
	if len(rawBody) == 0 {
		rawBody = []byte(`{}`)
	}
	if caller.bearer != "" {
		rawBody = bytes.ReplaceAll(rawBody, []byte(caller.bearer), []byte("[redacted]"))
	}
	if auditWarning == "" {
		sessionToolResult(w, id, httpStatus, rawBody, headers)
		return
	}
	var body any
	if json.Unmarshal(rawBody, &body) != nil {
		httpStatus = http.StatusBadGateway
		body = map[string]any{"code": "invalid_api_response"}
	}
	out := map[string]any{
		"http_status":            httpStatus,
		"body":                   body,
		"audit_outcome_recorded": false,
		"audit_warning":          auditWarning,
	}
	for _, name := range []string{"ETag", "Idempotency-Replayed", "Retry-After"} {
		if value := headers.Get(name); value != "" {
			out[strings.ToLower(name)] = value
		}
	}
	text, _ := json.Marshal(out)
	sessionRPCResult(w, id, map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(text)}},
		"structuredContent": out,
		"isError":           httpStatus >= 400,
	})
}

func (h *agentOrchestrationMCPHandler) appendOrchestrationAudit(
	ctx context.Context,
	caller orchCaller,
	toolName string,
	targetRunRef string,
	httpStatus int,
	phase string,
) error {
	actor := caller.principal.Actor()
	actorKind := caller.principal.ActorKind()
	if actor == "" {
		actor = model.ActorSystem
	}
	if actorKind == "" {
		actorKind = model.ActorUser
	}
	meta := map[string]any{
		"surface":     agentOrchestrationMCPPath,
		"tool":        toolName,
		"caller_kind": caller.callerKind,
		"phase":       phase,
	}
	if phase == "intent" {
		meta["decision"] = "intent"
	} else {
		decision := "allowed"
		if httpStatus >= 400 {
			decision = "denied"
		}
		meta["decision"] = decision
		meta["http_status"] = httpStatus
	}
	if targetRunRef != "" {
		meta["run_ref"] = targetRunRef
	}
	canonicalMeta, _ := json.Marshal(meta)
	digest := sha256.Sum256(canonicalMeta)

	auditCtx := api.EngineAuthority(context.WithoutCancel(ctx))
	return h.store.Mutate(auditCtx, caller.tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(auditCtx, model.AuditDraft{
			Actor:       actor,
			ActorKind:   actorKind,
			Action:      "mcp.sessions." + toolName,
			TargetKind:  "sessions.run",
			PayloadHash: digest[:],
			Meta:        meta,
		})
		return err
	})
}

func orchRunPath(runRef, suffix string) string {
	return sessionsRunsPath + "/" + url.PathEscape(runRef) + suffix
}

func orchErrJSON(status int, message string) []byte {
	code := "error"
	switch status {
	case http.StatusBadRequest:
		code = "invalid_request"
	case http.StatusUnauthorized:
		code = "unauthenticated"
	case http.StatusForbidden:
		code = "forbidden"
	case http.StatusNotFound:
		code = "not_found"
	case http.StatusConflict:
		code = "conflict"
	case http.StatusTooManyRequests:
		code = "too_many_requests"
	}
	return orchCodeErrJSON(code, message)
}

func orchCodeErrJSON(code, message string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
	return raw
}
