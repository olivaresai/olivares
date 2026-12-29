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
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

type fakeSessionStatusReporter struct {
	mu       sync.Mutex
	calls    []sessions.RunAgentStatus
	nextErr  error
	lastPrin auth.Principal
}

func (f *fakeSessionStatusReporter) SetRunAgentStatus(_ context.Context, tenant model.TenantID, session auth.Principal, statusLine, phase string) (sessions.RunAgentStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastPrin = session
	if f.nextErr != nil {
		return sessions.RunAgentStatus{}, f.nextErr
	}
	cleanLine, cleanPhase, err := sessions.NormalizeAgentStatus(statusLine, phase)
	if err != nil {
		return sessions.RunAgentStatus{}, err
	}
	if session.SessionRunRef == "" || session.SessionScope() != tenant {
		return sessions.RunAgentStatus{}, errors.New("forbidden")
	}
	out := sessions.RunAgentStatus{
		RunRef:     session.SessionRunRef,
		StatusLine: cleanLine,
		Phase:      cleanPhase,
		UpdatedAt:  "2026-12-25T18:00:00.000000000Z",
		EventSeq:   int64(len(f.calls) + 1),
	}
	f.calls = append(f.calls, out)
	return out, nil
}

func TestSessionStatusMCPToolsAndOwnSessionEnforcement(t *testing.T) {
	a, tenant, _, launcher, _, _ := workSessionEdgePrincipals(t)
	issuer := auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil })
	runA := model.NewID().String()
	bearerA, err := issuer.Mint(t.Context(), launcher, auth.SessionScope{
		TenantID: tenant, WorkspaceID: model.NewID(), FolderRef: "fixture",
		SessionRef: "osn_" + model.NewID().String(), RunRef: runA, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	prinA, err := issuer.Authenticate(t.Context(), bearerA)
	if err != nil {
		t.Fatal(err)
	}

	reporter := &fakeSessionStatusReporter{}
	h := &sessionMCPHandler{
		authr:             issuer,
		issuedSessionOnly: true,
		fromRun: func(r *http.Request, _ model.TenantID, wantRun string) error {
			if got := r.Header.Get("X-Test-Origin-Run"); got != "" && got != wantRun {
				return errors.New("foreign session process")
			}
			return nil
		},
	}

	// Offered only as a single canonical olivares_set_status tool for issued session credentials.
	tools := agentStatusToolsWithReporter(h, prinA, reporter)
	if len(tools) != 1 || tools[0].Name != sessionStatusMCPTool {
		t.Fatalf("unexpected tools offered: %+v", tools)
	}
	if nonIssued := agentStatusToolsWithReporter(h, launcher, reporter); len(nonIssued) != 0 {
		t.Fatalf("ordinary principal must not be offered session status tools: %+v", nonIssued)
	}

	// olivares_set_status updates ONLY prinA.SessionRunRef; unknown target fields fail closed.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/session/mcp", nil)
	handled := callAgentStatusToolWithReporter(w, req, h, reporter, prinA, tenant, json.RawMessage(`1`),
		sessionStatusMCPTool, json.RawMessage(`{"status_line":"running tests","phase":"testing"}`))
	if !handled || w.Code != http.StatusOK || !strings.Contains(w.Body.String(), runA) || !strings.Contains(w.Body.String(), `"isError":false`) {
		t.Fatalf("%s failed: handled=%v code=%d body=%s", sessionStatusMCPTool, handled, w.Code, w.Body.String())
	}

	// Attempt to sneak a target run_ref argument is rejected by strict JSON decoding (-32602).
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/session/mcp", nil)
	callAgentStatusToolWithReporter(w, req, h, reporter, prinA, tenant, json.RawMessage(`2`),
		sessionStatusMCPTool, json.RawMessage(`{"run_ref":"other-session","status_line":"hijack"}`))
	if !strings.Contains(w.Body.String(), `"-32602"`) && !strings.Contains(w.Body.String(), `-32602`) {
		t.Fatalf("expected -32602 on extra run_ref field, got: %s", w.Body.String())
	}

	// Cross-session replay rejected at sessionMCPHandler.admit via fromRun origin check (403).
	replay := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	replay.Header.Set("Authorization", "Bearer "+bearerA)
	replay.Header.Set("Content-Type", "application/json")
	replay.Header.Set("X-Test-Origin-Run", "foreign-run-id")
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, replay)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when session A credential is replayed from session B, got %d: %s", rw.Code, rw.Body.String())
	}
}

func TestSessionStatusCLIEndToEndAndRefusals(t *testing.T) {
	a, tenant, _, launcher, _, _ := workSessionEdgePrincipals(t)
	issuer := auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil })
	runRef := model.NewID().String()
	bearer, err := issuer.Mint(t.Context(), launcher, auth.SessionScope{
		TenantID: tenant, WorkspaceID: model.NewID(), FolderRef: "fixture",
		SessionRef: "osn_" + model.NewID().String(), RunRef: runRef, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	reporter := &fakeSessionStatusReporter{}
	h := &sessionMCPHandler{authr: issuer, issuedSessionOnly: true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/session/mcp" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		hdr := r.Header.Get("Authorization")
		tok := strings.TrimPrefix(hdr, "Bearer ")
		p, _, code, _ := h.admit(r, tok)
		if code != 0 {
			w.WriteHeader(code)
			return
		}
		var rpc sessionMCPRequest
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(rpc.Params, &call)
		if !callAgentStatusToolWithReporter(w, r, h, reporter, p, tenant, rpc.ID, call.Name, call.Arguments) {
			sessionRPCError(w, rpc.ID, -32601, "Method not found")
		}
	}))
	defer srv.Close()

	runCLI := func(args ...string) (string, error) {
		cmd := newSessionStatusCmd()
		var out, errBuf bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errBuf)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	// Verify --session-token flag is NOT offered on argv (never leak bearer in process table).
	if newSessionStatusCmd().Flags().Lookup("session-token") != nil {
		t.Fatal("session status CLI must not expose --session-token flag on argv")
	}

	// 1. Missing session credential refuses cleanly with Auth exit code.
	t.Setenv(envHookPEPToken, "")
	t.Setenv("OLIVARES_HOOK_PEP_CONFIG", "")
	t.Setenv(envHookPEPURL, srv.URL+"/v1/hooks/claude?probe=1")
	if _, err := runCLI("running unit tests", "--phase", "testing"); exitcode.From(err) != exitcode.Auth {
		t.Fatalf("missing session token: err=%v (code=%d), want Auth", err, exitcode.From(err))
	}

	// 2. With the session's own OLIVARES_HOOK_PEP_TOKEN + OLIVARES_HOOK_PEP_URL, status succeeds
	// and rewrites the PEP path/query cleanly to /session/mcp.
	t.Setenv(envHookPEPToken, bearer)
	out, err := runCLI("running unit tests", "--phase", "testing")
	if err != nil || strings.TrimSpace(out) != "testing: running unit tests" {
		t.Fatalf("session status CLI = %q, err=%v; want 'testing: running unit tests'", out, err)
	}

	// A sign-in saved for a person on another server lends this session neither its address, its
	// token nor its certificate settings, which an http address refuses.
	saved := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(saved, []byte("current-context: work\ncontexts:\n  - name: work\n    server: https://olivares.example.test:8443\n    token: not-a-token\n    pin-sha256: ["+strings.Repeat("ab", 32)+"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("beside a person's saved sign-in", func(t *testing.T) {
		t.Setenv(cliConfigOverrideEnv, saved)
		if out, err := runCLI("reading the plan"); err != nil || strings.TrimSpace(out) != "reading the plan" {
			t.Fatalf("session status = %q, err=%v; want the line reported to the session's own address", out, err)
		}
	})

	// 3. Invalid inputs (>80 chars, multi-word phase, extra target arg) fail closed with Usage exit code.
	if _, err := runCLI(strings.Repeat("x", 81)); exitcode.From(err) != exitcode.Usage {
		t.Fatalf(">80 chars: err=%v (code=%d), want Usage", err, exitcode.From(err))
	}
	if _, err := runCLI("valid line", "--phase", "two words"); exitcode.From(err) != exitcode.Usage {
		t.Fatalf("two-word phase: err=%v (code=%d), want Usage", err, exitcode.From(err))
	}
	if _, err := runCLI("other-session", "valid line"); exitcode.From(err) != exitcode.Usage {
		t.Fatalf("extra target arg: err=%v (code=%d), want Usage", err, exitcode.From(err))
	}

	// 4. Non-session token is rejected by /session/mcp with 401 -> Auth exit code.
	t.Setenv(envHookPEPToken, "olvk_not_a_session_bearer")
	if _, err := runCLI("attempting with api key"); exitcode.From(err) != exitcode.Auth {
		t.Fatalf("non-session token: err=%v (code=%d), want Auth", err, exitcode.From(err))
	}
}
