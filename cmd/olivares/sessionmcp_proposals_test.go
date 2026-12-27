// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type recordingSessionProposer struct {
	sessionConfigurer
	available bool
	calls     []struct {
		tool       string
		sessionRef string
		actor      string
		args       json.RawMessage
	}
}

func (r *recordingSessionProposer) proposalsAvailable() bool { return r.available }

func (r *recordingSessionProposer) callProposal(_ context.Context, w http.ResponseWriter, session, launcher auth.Principal, _ model.TenantID, tool string, arguments json.RawMessage) error {
	r.calls = append(r.calls, struct {
		tool       string
		sessionRef string
		actor      string
		args       json.RawMessage
	}{
		tool:       tool,
		sessionRef: verifiedSessionRef(session),
		actor:      launcher.Actor(),
		args:       arguments,
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(`{"id":"prop-test-1","state":"pending_approval","scan_verdict":"clean"}`))
	return nil
}

// UT-08: Community build omits olivares_{skill,memory}_propose and
// olivares_proposal_status from tools/list and returns 403 edition_required
// naming Olivares AI Engineer. Session credentials cannot call POST .../approve
// directly (403).
func TestSessionMCPProposalsEditionAndAuthBoundary(t *testing.T) {
	if SessionProposalMCPMinEdition != license.EditionEngineer {
		t.Fatalf("SessionProposalMCPMinEdition = %q, want %q", SessionProposalMCPMinEdition, license.EditionEngineer)
	}

	eng, _, adminToken, tenantID := bootWithModuleProfile(t, standardModuleSelection())
	ctx := t.Context()
	ownerPrincipal, err := eng.authr.Authenticate(ctx, adminToken)
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := model.ParseTenantID(tenantID)
	if err != nil {
		t.Fatal(err)
	}
	var ws model.Workspace
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) (err error) {
		ws, err = sc.DefaultWorkspace(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	issuer := auth.NewSessionCredentials(eng.authr, func(context.Context, auth.SessionScope) error { return nil })
	runRef := "run-prop-" + model.NewID().String()
	sessionRef := "osn_" + model.NewID().String()
	bearer, err := issuer.Mint(ctx, ownerPrincipal, auth.SessionScope{
		TenantID: tenant, WorkspaceID: ws.ID, FolderRef: "folder-a",
		SessionRef: sessionRef, RunRef: runRef, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	proposer := &recordingSessionProposer{sessionConfigurer: eng, available: true}
	h := &sessionMCPHandler{authr: issuer, issuedSessionOnly: true, admits: eng.admits(), configurer: proposer}

	rpcCall := func(method string, params any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", method, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", method, err)
		}
		return out
	}

	listToolNames := func() []string {
		listed := rpcCall("tools/list", nil)
		rawTools, _ := listed["result"].(map[string]any)["tools"].([]any)
		var names []string
		for _, rt := range rawTools {
			if m, ok := rt.(map[string]any); ok {
				if n, ok := m["name"].(string); ok {
					names = append(names, n)
				}
			}
		}
		return names
	}

	origGrant := thisEdition.grantEdition
	t.Cleanup(func() { thisEdition.grantEdition = origGrant })

	// 1. Community edition: tools/list omits all proposal tools; tools/call returns
	// 403 edition_required naming "Olivares AI Engineer".
	thisEdition.grantEdition = func() string { return license.EditionCommunity }
	communityNames := listToolNames()
	for _, forbidden := range []string{skillProposeTool, memoryProposeTool, proposalStatusTool} {
		if slices.Contains(communityNames, forbidden) {
			t.Fatalf("Community tools/list unexpectedly exposed %q: %v", forbidden, communityNames)
		}
		callRes := rpcCall("tools/call", map[string]any{
			"name":      forbidden,
			"arguments": map[string]any{},
		})
		res, _ := callRes["result"].(map[string]any)
		sc, _ := res["structuredContent"].(map[string]any)
		status, _ := sc["http_status"].(float64)
		bodyJSON, _ := json.Marshal(sc["body"])
		if int(status) != http.StatusForbidden {
			t.Fatalf("Community %s http_status = %v, want 403 (body=%s)", forbidden, status, bodyJSON)
		}
		if !strings.Contains(string(bodyJSON), "edition_required") || !strings.Contains(string(bodyJSON), "Olivares AI Engineer") {
			t.Fatalf("Community %s refusal must contain edition_required and Olivares AI Engineer, got %s", forbidden, bodyJSON)
		}
	}

	// 2. Engineer edition: tools/list exposes all 3 proposal tools, never any
	// approve tool, and stamps server-verified session/user context.
	thisEdition.grantEdition = func() string { return license.EditionEngineer }
	engineerNames := listToolNames()
	for _, want := range []string{skillProposeTool, memoryProposeTool, proposalStatusTool} {
		if !slices.Contains(engineerNames, want) {
			t.Fatalf("Engineer tools/list missing %q: %v", want, engineerNames)
		}
	}
	for _, name := range engineerNames {
		if strings.Contains(name, "approve") {
			t.Fatalf("session MCP must never expose an approve tool, found %q", name)
		}
	}

	// Calling skill propose passes server-verified sessionRef (never caller-supplied).
	callRes := rpcCall("tools/call", map[string]any{
		"name": skillProposeTool,
		"arguments": map[string]any{
			"name": "safe-skill",
			"files": []map[string]any{
				{"path": "SKILL.md", "content": "---\nname: safe-skill\ndescription: Safe\n---\nHello\n"},
			},
		},
	})
	if _, hasErr := callRes["error"]; hasErr {
		t.Fatalf("Engineer skill propose error: %v", callRes["error"])
	}
	if len(proposer.calls) != 1 || proposer.calls[0].sessionRef != runRef || proposer.calls[0].actor != ownerPrincipal.Actor() {
		t.Fatalf("expected server-stamped sessionRef=%q actor=%q, got %+v", runRef, ownerPrincipal.Actor(), proposer.calls)
	}

	// Verify session proposal response sanitization strips unified_diff, files,
	// and proposed_content, returning only ID, state, verdict, findings summary,
	// and content_sha256.
	sanitizedRec := httptest.NewRecorder()
	writeSanitizedSessionProposal(sanitizedRec, http.StatusCreated, []byte(`{
		"id":"prop-1",
		"state":"pending_approval",
		"proposer_user_id":"user:prop-owner",
		"scan_verdict":"warn",
		"content_sha256":"deadbeef",
		"unified_diff":"--- a/secret\n+++ b/secret\n-SENSITIVE_DIFF_CONTENT\n+new\n",
		"proposed_content":"SENSITIVE_PROPOSED_CONTENT",
		"files":[{"path":"SKILL.md","content":"SENSITIVE_FILE_CONTENT"}],
		"scan_findings":[{"code":"secret_literal_detected","severity":"high","verdict":"warn","path":"SKILL.md","summary":"secret detected","detail_hash":"abcd"}]
	}`), "olivares skills proposal")
	if sanitizedRec.Code != http.StatusCreated {
		t.Fatalf("sanitized status = %d, want 201", sanitizedRec.Code)
	}
	sanitizedBody := sanitizedRec.Body.String()
	for _, leaked := range []string{"unified_diff", "SENSITIVE_DIFF_CONTENT", "proposed_content", "SENSITIVE_PROPOSED_CONTENT", "SENSITIVE_FILE_CONTENT"} {
		if strings.Contains(sanitizedBody, leaked) {
			t.Fatalf("sanitized session proposal response leaked %q: %s", leaked, sanitizedBody)
		}
	}
	for _, want := range []string{`"id":"prop-1"`, `"state":"pending_approval"`, `"scan_verdict":"warn"`, `"content_sha256":"deadbeef"`, `"secret_literal_detected"`, "olivares skills proposal approve prop-1", "the person who started this session"} {
		if !strings.Contains(sanitizedBody, want) {
			t.Fatalf("sanitized session proposal response missing %q: %s", want, sanitizedBody)
		}
	}

	// 3. Direct REST attempt with a session bearer credential to approve a skill
	// or memory proposal must be refused (401/403 — never 200).
	for _, approvePath := range []string{
		"/v1/m/skills/proposals/" + model.NewID().String() + "/approve",
		"/v1/m/knowledge/memory/proposals/" + model.NewID().String() + "/approve",
	} {
		req := httptest.NewRequest(http.MethodPost, approvePath, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("X-Olivares-Tenant", tenant.String())
		rec := httptest.NewRecorder()
		eng.api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
			t.Fatalf("session bearer direct approve %s = %d %s, want 403/401", approvePath, rec.Code, rec.Body.String())
		}
	}
}
