// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SessionProposalMCPMinEdition is the minimum edition required for the
// /session/mcp governed skill and memory proposal tools.
const SessionProposalMCPMinEdition = license.EditionEngineer

const (
	skillProposeTool   = "olivares_skill_propose"
	memoryProposeTool  = "olivares_memory_propose"
	proposalStatusTool = "olivares_proposal_status"
)

type sessionSkillProposalFileArgs struct {
	Path          string `json:"path"`
	Content       string `json:"content,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
	Mode          uint32 `json:"mode,omitempty"`
	IsSymlink     bool   `json:"is_symlink,omitempty"`
}

type sessionSkillProposeArgs struct {
	Name           string                         `json:"name"`
	TargetPackID   string                         `json:"target_pack_id,omitempty"`
	Rationale      string                         `json:"rationale,omitempty"`
	Files          []sessionSkillProposalFileArgs `json:"files"`
	IdempotencyKey string                         `json:"idempotency_key,omitempty"`
}

type sessionMemoryProposeArgs struct {
	AgentRef       string `json:"agent_ref"`
	Key            string `json:"key"`
	Content        string `json:"content"`
	Scope          string `json:"scope,omitempty"`
	TTLSeconds     int64  `json:"ttl_seconds,omitempty"`
	Classification string `json:"classification,omitempty"`
	Rationale      string `json:"rationale,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type sessionProposalStatusArgs struct {
	Kind       string `json:"kind"` // "skill" | "memory"
	ProposalID string `json:"proposal_id"`
}

// sessionProposer is the engine side of the /session/mcp governed proposal tools.
type sessionProposer interface {
	proposalsAvailable() bool
	callProposal(ctx context.Context, w http.ResponseWriter, session, launcher auth.Principal, tenant model.TenantID, tool string, arguments json.RawMessage) error
}

func (h *sessionMCPHandler) resolveProposer() sessionProposer {
	if p, ok := h.configurer.(sessionProposer); ok && p != nil && p.proposalsAvailable() {
		return p
	}
	return nil
}

// proposalTools lists the governed skill/memory proposal tools ONLY when live
// edition >= Engineer. On Community builds or licenses they are omitted from
// tools/list entirely.
func (h *sessionMCPHandler) proposalTools(_ context.Context, _ auth.Principal, _ model.TenantID) []mcpc.Tool {
	if !h.issuedSessionOnly || !sessionMCPEditionCovers(SessionProposalMCPMinEdition) {
		return nil
	}
	if _, ok := h.authr.(sessionLauncherAuthenticator); !ok || h.resolveProposer() == nil {
		return nil
	}
	return []mcpc.Tool{
		sessionTool(skillProposeTool,
			"Stage a governed skill bundle proposal (SKILL.md and optional plain-text companion files, max 256 KiB / 16 files, zero binaries/symlinks) for fail-closed security scanning and human diff approval. Sessions never self-install skills.",
			sessionSkillProposeArgs{}, []string{"name", "files"}, false),
		sessionTool(memoryProposeTool,
			"Stage a governed memory update proposal (content <= 32 KiB, scope: user | session | agent_shared) for secret/PII redaction, fail-closed poisoning scanning, and human diff approval. Sessions never write shared memory directly.",
			sessionMemoryProposeArgs{}, []string{"agent_ref", "key", "content"}, false),
		sessionTool(proposalStatusTool,
			"Read-only status check for a skill or memory proposal created by this session (kind: skill | memory, proposal_id).",
			sessionProposalStatusArgs{}, []string{"kind", "proposal_id"}, true),
	}
}

// callProposalTool serves a call to one of the governed proposal tools and
// reports whether it handled name.
func (h *sessionMCPHandler) callProposalTool(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, id json.RawMessage, name string, arguments json.RawMessage, bearer string) bool {
	switch name {
	case skillProposeTool, memoryProposeTool, proposalStatusTool:
	default:
		return false
	}
	if !h.issuedSessionOnly {
		return false
	}
	// Fail-closed edition gate: Community returns 403 edition_required naming
	// Olivares AI Engineer, matching the platform's canonical refusal envelope.
	if !sessionMCPEditionCovers(SessionProposalMCPMinEdition) {
		response := &sessionAPIResponse{header: make(http.Header)}
		writeProposalEditionRefusal(response)
		writeSessionAPIResult(w, id, response, bearer)
		return true
	}
	proposer := h.resolveProposer()
	launcherAuth, ok := h.authr.(sessionLauncherAuthenticator)
	if proposer == nil || !ok {
		return false
	}
	launcher, err := launcherAuth.AuthenticateLauncher(r.Context(), bearer)
	if err != nil {
		if errors.Is(err, store.ErrStoreUnavailable) {
			sessionRPCError(w, id, -32001, "Session tools unavailable")
			return true
		}
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	if err := proposer.callProposal(r.Context(), response, p, launcher, tenant, name, arguments); err != nil {
		sessionRPCError(w, id, -32602, err.Error())
		return true
	}
	writeSessionAPIResult(w, id, response, bearer)
	return true
}

func writeProposalEditionRefusal(w http.ResponseWriter) {
	refusal := api.NewEditionRequired(license.EditionEngineer, "skills", "Governed skill and memory proposals")
	api.WriteJSON(w, http.StatusForbidden, api.EditionRefusalBody(refusal), "application/json")
}

func verifiedSessionRef(session auth.Principal) string {
	if s := strings.TrimSpace(session.SessionRunRef); s != "" {
		return s
	}
	return strings.TrimSpace(session.SessionIdentity)
}

func (e *engine) proposalsAvailable() bool {
	return e != nil && e.api != nil && e.authr != nil
}

func (e *engine) callProposal(ctx context.Context, w http.ResponseWriter, session, launcher auth.Principal, tenant model.TenantID, tool string, arguments json.RawMessage) error {
	if !sessionMCPEditionCovers(SessionProposalMCPMinEdition) {
		writeProposalEditionRefusal(w)
		return nil
	}
	sessionRef := verifiedSessionRef(session)
	if sessionRef == "" {
		return errors.New("verified session reference is required")
	}

	switch tool {
	case skillProposeTool:
		var args sessionSkillProposeArgs
		if err := decodeStrictMCPArgs(arguments, &args); err != nil {
			return err
		}
		// Session identity is stamped server-side from launcher's verified
		// SessionRunRef/SessionIdentity by ServeSession; never pass client fields.
		payload := map[string]any{
			"name":  args.Name,
			"files": args.Files,
		}
		if args.TargetPackID != "" {
			payload["target_pack_id"] = args.TargetPackID
		}
		if args.Rationale != "" {
			payload["rationale"] = args.Rationale
		}
		if args.IdempotencyKey != "" {
			payload["idempotency_key"] = args.IdempotencyKey
		}
		return e.serveSanitizedProposalCreate(ctx, w, launcher, tenant, "/v1/m/skills/proposals", "olivares skills proposal", payload)

	case memoryProposeTool:
		var args sessionMemoryProposeArgs
		if err := decodeStrictMCPArgs(arguments, &args); err != nil {
			return err
		}
		// Session identity is stamped server-side from launcher's verified
		// SessionRunRef/SessionIdentity by ServeSession; never pass client fields.
		payload := map[string]any{
			"agent_ref": args.AgentRef,
			"key":       args.Key,
			"content":   args.Content,
		}
		if args.Scope != "" {
			payload["scope"] = args.Scope
		}
		if args.TTLSeconds > 0 {
			payload["ttl_seconds"] = args.TTLSeconds
		}
		if args.Classification != "" {
			payload["classification"] = args.Classification
		}
		if args.Rationale != "" {
			payload["rationale"] = args.Rationale
		}
		if args.IdempotencyKey != "" {
			payload["idempotency_key"] = args.IdempotencyKey
		}
		return e.serveSanitizedProposalCreate(ctx, w, launcher, tenant, "/v1/m/knowledge/memory/proposals", "olivares knowledge memory proposal", payload)

	case proposalStatusTool:
		var args sessionProposalStatusArgs
		if err := decodeStrictMCPArgs(arguments, &args); err != nil {
			return err
		}
		kind := strings.ToLower(strings.TrimSpace(args.Kind))
		propID := strings.TrimSpace(args.ProposalID)
		if propID == "" || strings.ContainsAny(propID, "/\\") {
			return errors.New("proposal_id is required")
		}
		var route string
		switch kind {
		case "skill":
			route = "/v1/m/skills/proposals/" + url.PathEscape(propID)
		case "memory":
			route = "/v1/m/knowledge/memory/proposals/" + url.PathEscape(propID)
		default:
			return errors.New("kind must be skill or memory")
		}
		inner := &sessionAPIResponse{header: make(http.Header)}
		if err := e.serveProposalRoute(ctx, inner, launcher, tenant, http.MethodGet, route, nil); err != nil {
			return err
		}
		if inner.status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(inner.status)
			_, _ = w.Write(inner.body.Bytes())
			return nil
		}
		// Enforce session-level ownership: a session may only poll proposals it created.
		var doc map[string]any
		if err := json.Unmarshal(inner.body.Bytes(), &doc); err != nil {
			api.WriteJSON(w, http.StatusNotFound, api.ErrorBody("not_found", "proposal not found"), "application/json")
			return nil
		}
		if gotSession, _ := doc["proposer_session_ref"].(string); gotSession != sessionRef {
			api.WriteJSON(w, http.StatusNotFound, api.ErrorBody("not_found", "proposal not found"), "application/json")
			return nil
		}
		statusOut := map[string]any{
			"id":             doc["id"],
			"kind":           kind,
			"state":          doc["state"],
			"scan_verdict":   doc["scan_verdict"],
			"content_sha256": doc["content_sha256"],
			"expires_at":     doc["expires_at"],
		}
		if v, ok := doc["applied_revision_id"]; ok && v != "" {
			statusOut["applied_revision_id"] = v
		}
		if v, ok := doc["applied_memory_id"]; ok && v != "" {
			statusOut["applied_memory_id"] = v
		}
		api.WriteJSON(w, http.StatusOK, statusOut, "application/json")
		return nil

	default:
		return errors.New("unknown proposal tool")
	}
}

func (e *engine) serveSanitizedProposalCreate(ctx context.Context, w http.ResponseWriter, launcher auth.Principal, tenant model.TenantID, route, command string, payload any) error {
	inner := &sessionAPIResponse{header: make(http.Header)}
	if err := e.serveProposalRoute(ctx, inner, launcher, tenant, http.MethodPost, route, payload); err != nil {
		return err
	}
	if inner.status != http.StatusCreated && inner.status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(inner.status)
		_, _ = w.Write(inner.body.Bytes())
		return nil
	}
	writeSanitizedSessionProposal(w, inner.status, inner.body.Bytes(), command)
	return nil
}

// writeSanitizedSessionProposal returns only the minimal metadata a confined
// session needs after staging a proposal (ID, state, scan verdict, findings
// summary, and content_sha256) and never echoes unified_diff, proposed_content,
// or staged files back to /session/mcp callers. A proposal that waits also says who
// approves it and with which command, for the session to tell the person: nothing else
// tells them that it is there. When a token of nobody's started the session, no one can
// approve it, and it says how to propose it again instead.
func writeSanitizedSessionProposal(w http.ResponseWriter, status int, raw []byte, command string) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		api.WriteJSON(w, http.StatusInternalServerError, api.ErrorBody("internal_error", "invalid proposal response"), "application/json")
		return
	}
	out := map[string]any{
		"id":             doc["id"],
		"state":          doc["state"],
		"scan_verdict":   doc["scan_verdict"],
		"content_sha256": doc["content_sha256"],
	}
	if id, _ := doc["id"].(string); doc["state"] == "pending_approval" && id != "" {
		out["expires_at"] = doc["expires_at"]
		who := "the person who started this session, signed in as themself with `olivares login`"
		if doc["scope"] == "agent_shared" {
			who = "an administrator other than the person who started this session"
		}
		if proposer, _ := doc["proposer_user_id"].(string); auth.PersonRefFromActor(proposer).Stable() {
			out["next_step"] = "Tell the person that this waits for approval by " + who + ": `" + command + " diff " + id + "` shows it and `" + command + " approve " + id + "` applies it."
		} else {
			out["next_step"] = "Nobody can approve this: the session was started with a token that belongs to no account. Tell the person to sign in with `olivares login`, start the session again and have it propose this there."
		}
	}
	if findings, ok := doc["scan_findings"].([]any); ok && len(findings) > 0 {
		summary := make([]map[string]any, 0, len(findings))
		for _, rawFinding := range findings {
			f, ok := rawFinding.(map[string]any)
			if !ok {
				continue
			}
			item := map[string]any{
				"code":     f["code"],
				"severity": f["severity"],
				"verdict":  f["verdict"],
				"summary":  f["summary"],
			}
			if p, _ := f["path"].(string); p != "" {
				item["path"] = p
			}
			summary = append(summary, item)
		}
		out["scan_findings"] = summary
	}
	api.WriteJSON(w, status, out, "application/json")
}

func (e *engine) serveProposalRoute(ctx context.Context, w http.ResponseWriter, launcher auth.Principal, tenant model.TenantID, method, route string, body any) error {
	var rdr *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(encoded)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, route, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	e.api.ServeSession(w, req, launcher)
	return nil
}
