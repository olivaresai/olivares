// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

type orchMCPTestProcess struct {
	output    chan sessions.OutputFrame
	done      chan struct{}
	once      sync.Once
	answering sync.Mutex
}

func (p *orchMCPTestProcess) Send(ctx context.Context, line []byte) error {
	if answer := orchClaudeControlConfirmation(line); answer != nil {
		p.answering.Lock()
		defer p.answering.Unlock()
		select {
		case <-p.done:
		default:
			p.output <- sessions.OutputFrame{Stream: "stdout", Data: answer}
		}
	}
	return ctx.Err()
}

func (p *orchMCPTestProcess) Output() <-chan sessions.OutputFrame { return p.output }
func (p *orchMCPTestProcess) Wait() (int, error)                  { <-p.done; return 0, nil }
func (p *orchMCPTestProcess) Stop(context.Context) error {
	p.once.Do(func() {
		p.answering.Lock()
		defer p.answering.Unlock()
		close(p.output)
		close(p.done)
	})
	return nil
}
func (p *orchMCPTestProcess) PID() int { return 0 }

type orchMCPTestRunner struct {
	seq atomic.Int64
}

func (r *orchMCPTestRunner) Launch(context.Context, sessions.LaunchSpec) (sessions.Process, error) {
	n := r.seq.Add(1)
	p := &orchMCPTestProcess{output: make(chan sessions.OutputFrame, 16), done: make(chan struct{})}
	p.output <- sessions.OutputFrame{
		Stream: "stdout",
		Data:   []byte(fmt.Sprintf(`{"type":"system","subtype":"init","session_id":"orch-mcp-provider-%d"}`, n)),
	}
	return p, nil
}

func orchClaudeControlConfirmation(line []byte) []byte {
	if answer := claudeConfirmation(line); answer != nil {
		return answer
	}
	var ask struct {
		Type    string `json:"type"`
		ID      string `json:"request_id"`
		Request struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &ask) != nil || ask.Type != "control_request" || ask.ID == "" || ask.Request.Subtype != "interrupt" {
		return nil
	}
	out, err := json.Marshal(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": ask.ID,
		},
	})
	if err != nil {
		return nil
	}
	return out
}

type orchMCPTestEnv struct {
	eng         *engine
	handler     *agentOrchestrationMCPHandler
	tenant      model.TenantID
	tenantStr   string
	ownerToken  string
	aliceToken  string
	bobToken    string
	viewerToken string
	profileRef  string
	folderRef   string
	folderRefB  string
	holdLaunch  atomic.Bool
	mu          sync.Mutex
	sessionToks map[string]string
}

func newOrchMCPTestEnv(t *testing.T) *orchMCPTestEnv {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	eng, err := boot(t.Context(), bootConfig{
		DataDir: t.TempDir(),
		Engine:  "sqlite",
		DSN:     ":memory:",
		Version: "test",
		Logger:  discardLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.sessionsMod.SessionMCP = nil
	sessions.WithRunner(&orchMCPTestRunner{})(eng.sessionsMod)
	eng.sessionsMod.UseExecutionEnvironmentRef("orch-mcp-test")

	env := &orchMCPTestEnv{
		eng:         eng,
		sessionToks: make(map[string]string),
	}
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		if env.holdLaunch.Load() {
			return sessions.LaunchDecision{
				Allowed:      false,
				DeniedStatus: http.StatusAccepted,
				ApprovalRef:  "appr_held_" + intent.RunRef,
				Reason:       "waiting for launch approval",
			}, nil
		}
		tok, merr := eng.sessionHooks.mint(ctx, tenant, intent)
		if merr == nil {
			env.mu.Lock()
			env.sessionToks[intent.RunRef] = tok
			env.mu.Unlock()
		}
		return sessions.LaunchDecision{Allowed: merr == nil}, merr
	}))(eng.sessionsMod)

	console := func(token, tenant, method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		code, out, raw := doDemoViewJSON(t, eng.api.Handler(), method, path, token, tenant, body)
		return code, out, string(raw)
	}

	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, setup, raw := console("", "", http.MethodPost, "/v1/setup", map[string]any{
		"token":        setupToken,
		"email":        "owner@orch.test",
		"password":     "fixture-password-2026!",
		"organization": "Orchestration Org",
	})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	org, _ := setup["organization"].(map[string]any)
	env.tenantStr, _ = org["tenant_id"].(string)
	env.tenant, err = model.ParseTenantID(env.tenantStr)
	if err != nil {
		t.Fatal(err)
	}

	login := func(email, password string) string {
		t.Helper()
		c, out, r := console("", "", http.MethodPost, "/v1/auth/login", map[string]any{
			"email": email, "password": password,
		})
		tok, _ := out["token"].(string)
		if c != http.StatusOK || tok == "" {
			t.Fatalf("login %s = %d %s", email, c, r)
		}
		return tok
	}
	env.ownerToken = login("owner@orch.test", "fixture-password-2026!")

	addUser := func(email, role string) string {
		t.Helper()
		pw := email + "-password-2026!"
		c, created, r := console(env.ownerToken, env.tenantStr, http.MethodPost, "/v1/users", map[string]any{
			"email":    email,
			"password": pw,
			"tenant":   env.tenantStr,
			"role":     role,
		})
		if c != http.StatusCreated {
			t.Fatalf("create user %s = %d %s", email, c, r)
		}
		uid, _ := created["id"].(string)
		chosenOwnPassword(t, eng.store, uid)
		return login(email, pw)
	}
	env.aliceToken = addUser("alice@orch.test", auth.RoleEditor)
	env.bobToken = addUser("bob@orch.test", auth.RoleEditor)
	env.viewerToken = addUser("viewer@orch.test", auth.RoleViewer)

	code, prof, raw := console(env.ownerToken, env.tenantStr, http.MethodPost, "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("profile = %d %s", code, raw)
	}
	env.profileRef, _ = prof["profile_ref"].(string)
	shareProfile(t, eng.store, env.tenant, env.profileRef)

	code, folder, raw := console(env.ownerToken, env.tenantStr, http.MethodPost, "/v1/m/sessions/workspaces", map[string]any{
		"name": "Primary Repo", "root_path": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", code, raw)
	}
	env.folderRef, _ = folder["workspace_ref"].(string)

	code, folderB, raw := console(env.ownerToken, env.tenantStr, http.MethodPost, "/v1/m/sessions/workspaces", map[string]any{
		"name": "Other Repo", "root_path": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("workspace B = %d %s", code, raw)
	}
	env.folderRefB, _ = folderB["workspace_ref"].(string)

	env.handler = newAgentOrchestrationMCPHandler(eng)
	env.handler.pollInterval = 25 * time.Millisecond
	return env
}

func (e *orchMCPTestEnv) callToolRaw(t *testing.T, ctx context.Context, target http.Handler, bearer, tool string, args map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	req := httptest.NewRequest(http.MethodPost, agentOrchestrationMCPPath, bytes.NewReader(payload)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("X-Olivares-Tenant", e.tenantStr)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	target.ServeHTTP(w, req)
	return w
}

func (e *orchMCPTestEnv) callTool(t *testing.T, ctx context.Context, bearer, tool string, args map[string]any) (int, map[string]any, string) {
	t.Helper()
	return e.callToolOn(t, ctx, e.handler, bearer, tool, args)
}

func (e *orchMCPTestEnv) callToolOn(t *testing.T, ctx context.Context, target http.Handler, bearer, tool string, args map[string]any) (int, map[string]any, string) {
	t.Helper()
	w := e.callToolRaw(t, ctx, target, bearer, tool, args)
	if w.Code != http.StatusOK {
		t.Fatalf("MCP HTTP status for %s = %d: %s", tool, w.Code, w.Body.String())
	}
	var rpc struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				HTTPStatus int            `json:"http_status"`
				Body       map[string]any `json:"body"`
			} `json:"structuredContent"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rpc); err != nil {
		t.Fatalf("decode RPC response for %s: %v (%s)", tool, err, w.Body.String())
	}
	if rpc.Error != nil {
		t.Fatalf("unexpected RPC error for %s: %d %s", tool, rpc.Error.Code, rpc.Error.Message)
	}
	return rpc.Result.StructuredContent.HTTPStatus, rpc.Result.StructuredContent.Body, w.Body.String()
}

func (e *orchMCPTestEnv) sessionBearer(t *testing.T, runRef string) string {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	tok := e.sessionToks[runRef]
	if tok == "" {
		t.Fatalf("no session token minted for run %s", runRef)
	}
	return tok
}

type failingAuditStore struct {
	store.Store
	failOnCall atomic.Int32
	calls      atomic.Int32
}

func (f *failingAuditStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	n := f.calls.Add(1)
	if target := f.failOnCall.Load(); target > 0 && n == target {
		return errors.New("injected audit ledger write failure")
	}
	return f.Store.Mutate(ctx, tenant, fn)
}

func TestAgentOrchestrationMCPProtocolAndPermissionChecks(t *testing.T) {
	env := newOrchMCPTestEnv(t)

	// 1. Anonymous calls on every HTTP method fail closed with 401 Unauthorized.
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, agentOrchestrationMCPPath, strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		env.handler.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s = %d, want 401", method, w.Code)
		}
	}

	// 2. Browser Origin header is rejected with 403 Forbidden even with a valid bearer.
	originReq := httptest.NewRequest(http.MethodPost, agentOrchestrationMCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	originReq.Header.Set("Authorization", "Bearer "+env.aliceToken)
	originReq.Header.Set("X-Olivares-Tenant", env.tenantStr)
	originReq.Header.Set("Content-Type", "application/json")
	originReq.Header.Set("Origin", "https://attacker.example")
	ow := httptest.NewRecorder()
	env.handler.ServeHTTP(ow, originReq)
	if ow.Code != http.StatusForbidden {
		t.Fatalf("browser Origin request = %d, want 403", ow.Code)
	}

	// 3. tools/list advertises all six governed session tools with clean schemas.
	listReq := httptest.NewRequest(http.MethodPost, agentOrchestrationMCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	listReq.Header.Set("Authorization", "Bearer "+env.aliceToken)
	listReq.Header.Set("X-Olivares-Tenant", env.tenantStr)
	listReq.Header.Set("Content-Type", "application/json")
	lw := httptest.NewRecorder()
	env.handler.ServeHTTP(lw, listReq)
	if lw.Code != http.StatusOK || strings.Contains(lw.Body.String(), `:null`) {
		t.Fatalf("tools/list failed (%d) or emitted null optional fields: %s", lw.Code, lw.Body.String())
	}
	var listed struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(lw.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Result.Tools {
		names = append(names, tool.Name)
	}
	wantTools := []string{
		orchToolSessionCreate, orchToolSessionSend, orchToolSessionWait,
		orchToolSessionRead, orchToolSessionList, orchToolSessionInterrupt,
	}
	for _, want := range wantTools {
		if !slices.Contains(names, want) {
			t.Fatalf("tools/list missing %q in %v", want, names)
		}
	}

	// 4. Viewer role holds sessions:run:read (session_list succeeds) and is denied
	// sessions:run:write (create -> 403).
	if status, _, raw := env.callTool(t, t.Context(), env.viewerToken, orchToolSessionList, map[string]any{}); status != http.StatusOK {
		t.Fatalf("viewer session_list = %d (%s), want 200", status, raw)
	}
	if status, _, raw := env.callTool(t, t.Context(), env.viewerToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
	}); status != http.StatusForbidden {
		t.Fatalf("viewer session_create = %d (%s), want 403", status, raw)
	}

	// 5. Issued session credentials are rejected on /mcp/sessions (401; confined sessions use /session/mcp, R2).
	st, created, raw := env.callTool(t, t.Context(), env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
	})
	if st != http.StatusCreated {
		t.Fatalf("alice create = %d %s", st, raw)
	}
	runRef, _ := created["run_ref"].(string)
	sessTok := env.sessionBearer(t, runRef)
	sessW := env.callToolRaw(t, t.Context(), env.handler, sessTok, orchToolSessionList, map[string]any{})
	if sessW.Code != http.StatusUnauthorized {
		t.Fatalf("session bearer on /mcp/sessions = %d (%s), want 401", sessW.Code, sessW.Body.String())
	}
}

// Every tool answers on the server's own route as it does on the handler alone. The route is a
// POST, and the tools that read a session ask the API with a GET from inside it.
func TestAgentOrchestrationMCPToolsAnswerOnTheServersRoute(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	call := func(bearer, tool string, args map[string]any) (int, map[string]any, string) {
		t.Helper()
		return env.callToolOn(t, t.Context(), env.eng.api.Handler(), bearer, tool, args)
	}
	st, created, raw := call(env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
	})
	if st != http.StatusCreated {
		t.Fatalf("session_create = %d (%s), want 201", st, raw)
	}
	runRef, _ := created["run_ref"].(string)

	st, _, raw = call(env.aliceToken, orchToolSessionList, map[string]any{})
	if st != http.StatusOK || !strings.Contains(raw, runRef) {
		t.Errorf("session_list = %d, names the session %v (%s), want 200 and true", st, strings.Contains(raw, runRef), raw)
	}
	if st, _, raw = call(env.bobToken, orchToolSessionList, map[string]any{}); st != http.StatusOK || strings.Contains(raw, runRef) {
		t.Errorf("another person's session_list = %d, names the session %v, want 200 and false", st, strings.Contains(raw, runRef))
	}
	for _, view := range []string{"summary", "messages", "events", "activity"} {
		if st, _, raw = call(env.aliceToken, orchToolSessionRead, map[string]any{"run_ref": runRef, "view": view}); st != http.StatusOK {
			t.Errorf("session_read %s = %d (%s), want 200", view, st, raw)
		}
	}
	if st, _, raw = call(env.aliceToken, orchToolSessionWait, map[string]any{"run_ref": runRef, "timeout_ms": 50}); st != http.StatusOK {
		t.Errorf("session_wait = %d (%s), want 200", st, raw)
	}
	if st, _, raw = call(env.bobToken, orchToolSessionRead, map[string]any{"run_ref": runRef}); st != http.StatusNotFound {
		t.Errorf("another person's session_read = %d (%s), want 404", st, raw)
	}
}

func TestAgentOrchestrationMCPRefusesWhenSessionToolsDisabledOrNonStoreSource(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	// Through the full API router (ServeSessionsOrchestrationHTTP), calls succeed while session tools are enabled.
	okW := env.callToolRaw(t, ctx, env.eng.api.Handler(), env.aliceToken, orchToolSessionList, map[string]any{})
	if okW.Code != http.StatusOK {
		t.Fatalf("enabled /mcp/sessions = %d (%s), want 200", okW.Code, okW.Body.String())
	}

	// Administrator turns session tools off for the organization (B4): /mcp/sessions must refuse immediately (404).
	ownerPrin, err := env.eng.authr.Authenticate(ctx, env.ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	gwStore := auth.NewMCPGatewayStore(env.eng.store)
	snap, err := gwStore.Get(ctx, env.tenant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gwStore.SetSessionTools(ctx, ownerPrin, env.tenant, snap.Version, false); err != nil {
		t.Fatalf("SetSessionTools(false): %v", err)
	}
	offW := env.callToolRaw(t, ctx, env.eng.api.Handler(), env.aliceToken, orchToolSessionList, map[string]any{})
	if offW.Code != http.StatusNotFound {
		t.Fatalf("disabled session_tools /mcp/sessions = %d (%s), want 404", offW.Code, offW.Body.String())
	}

	// Anonymous call even while session tools are off still answers 401 Unauthorized.
	anonReq := httptest.NewRequest(http.MethodPost, agentOrchestrationMCPPath, strings.NewReader(`{}`))
	anonW := httptest.NewRecorder()
	env.eng.api.Handler().ServeHTTP(anonW, anonReq)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /mcp/sessions while disabled = %d, want 401", anonW.Code)
	}

	// Non-store (file-owned) MCP management also refuses /mcp/sessions with 404 (B4).
	fileMgmt, err := newMCPManagement(env.eng.store, nil, mcpgateway.Config{SessionTools: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	fileMgmt.eng = env.eng
	fileReq := httptest.NewRequest(http.MethodPost, agentOrchestrationMCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	fileReq.Header.Set("Authorization", "Bearer "+env.aliceToken)
	fileReq.Header.Set("X-Olivares-Tenant", env.tenantStr)
	fileReq.Header.Set("Content-Type", "application/json")
	fileW := httptest.NewRecorder()
	fileMgmt.ServeSessionsOrchestrationHTTP(fileW, fileReq)
	if fileW.Code != http.StatusNotFound {
		t.Fatalf("file-source ServeSessionsOrchestrationHTTP = %d, want 404", fileW.Code)
	}
}

func TestAgentOrchestrationMCPCrossUserIsolationInterruptAndSignedAudit(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	// Alice creates a governed session.
	status, created, raw := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "alice-orchestrated",
	})
	if status != http.StatusCreated {
		t.Fatalf("alice session_create = %d %s", status, raw)
	}
	aliceRun, _ := created["run_ref"].(string)
	if aliceRun == "" {
		t.Fatalf("missing run_ref in create response: %s", raw)
	}

	// Bob (same org, Editor) cannot see Alice's session in session_list, and every
	// point operation (read, send, wait, interrupt) returns 404 Not Found.
	status, bobList, raw := env.callTool(t, ctx, env.bobToken, orchToolSessionList, map[string]any{})
	if status != http.StatusOK || strings.Contains(raw, aliceRun) {
		t.Fatalf("bob session_list leaked alice's run (%d): %v %s", status, bobList, raw)
	}
	for _, op := range []struct {
		tool string
		args map[string]any
	}{
		{orchToolSessionRead, map[string]any{"run_ref": aliceRun}},
		{orchToolSessionRead, map[string]any{"run_ref": aliceRun, "view": "events"}},
		{orchToolSessionSend, map[string]any{"run_ref": aliceRun, "text": "cross-user probe", "mode": "queue"}},
		{orchToolSessionWait, map[string]any{"run_ref": aliceRun, "timeout_ms": 50}},
		{orchToolSessionInterrupt, map[string]any{"run_ref": aliceRun}},
	} {
		st, _, r := env.callTool(t, ctx, env.bobToken, op.tool, op.args)
		if st != http.StatusNotFound {
			t.Fatalf("bob %s on alice's session = %d (%s), want 404", op.tool, st, r)
		}
	}

	// Viewer cannot interrupt Alice's session (403/404).
	if st, _, r := env.callTool(t, ctx, env.viewerToken, orchToolSessionInterrupt, map[string]any{"run_ref": aliceRun}); st != http.StatusForbidden && st != http.StatusNotFound {
		t.Fatalf("viewer interrupt = %d (%s), want 403/404", st, r)
	}

	// Alice lists, sends queued work, reads summary + events, waits briefly, and interrupts her own session.
	if st, _, r := env.callTool(t, ctx, env.aliceToken, orchToolSessionList, map[string]any{}); st != http.StatusOK || !strings.Contains(r, aliceRun) {
		t.Fatalf("alice session_list missing own run (%d): %s", st, r)
	}
	if st, _, r := env.callTool(t, ctx, env.aliceToken, orchToolSessionSend, map[string]any{
		"run_ref": aliceRun, "text": "investigate test failure", "mode": "queue",
	}); st != http.StatusOK && st != http.StatusCreated {
		t.Fatalf("alice session_send = %d (%s), want 200/201", st, r)
	}
	if st, _, r := env.callTool(t, ctx, env.aliceToken, orchToolSessionRead, map[string]any{
		"run_ref": aliceRun, "view": "summary",
	}); st != http.StatusOK || !strings.Contains(r, aliceRun) {
		t.Fatalf("alice session_read summary = %d (%s), want 200", st, r)
	}
	if st, _, r := env.callTool(t, ctx, env.aliceToken, orchToolSessionRead, map[string]any{
		"run_ref": aliceRun, "view": "events",
	}); st != http.StatusOK {
		t.Fatalf("alice session_read events = %d (%s), want 200", st, r)
	}
	if st, _, r := env.callTool(t, ctx, env.aliceToken, orchToolSessionWait, map[string]any{
		"run_ref": aliceRun, "timeout_ms": 40,
	}); st != http.StatusOK {
		t.Fatalf("alice session_wait = %d (%s), want 200", st, r)
	}
	if st, _, r := env.callTool(t, ctx, env.aliceToken, orchToolSessionInterrupt, map[string]any{
		"run_ref": aliceRun,
	}); st != http.StatusOK {
		t.Fatalf("alice session_interrupt = %d (%s), want 200", st, r)
	}

	// Verify signed, hash-chained audit entries exist for EVERY ONE of the 6 tools
	// (including pre-action intent + post-action outcome on mutations), without leaking bearers.
	counts := map[string]int{}
	intentCounts := map[string]int{}
	if err := env.eng.store.View(ctx, env.tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit log does not expose WalkCanonical")
		}
		var prevHash []byte
		return walker.WalkCanonical(ctx, 0, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
			if len(ev.Hash) != 32 {
				t.Fatalf("audit seq %d missing hash commitment", ev.Seq)
			}
			if len(prevHash) == 32 && !bytes.Equal(ev.PrevHash, prevHash) {
				t.Fatalf("broken audit hash chain at seq %d", ev.Seq)
			}
			prevHash = append([]byte(nil), ev.Hash...)
			if strings.HasPrefix(ev.Action, "mcp.sessions.") {
				if len(ev.PayloadHash) != 32 {
					t.Fatalf("audit seq %d (%s) missing payload commitment", ev.Seq, ev.Action)
				}
				counts[ev.Action]++
				var meta map[string]any
				_ = json.Unmarshal([]byte(metaCanonical), &meta)
				if meta["phase"] == "intent" {
					intentCounts[ev.Action]++
				}
				if strings.Contains(ev.Actor, env.aliceToken) || strings.Contains(ev.Actor, env.bobToken) ||
					strings.Contains(metaCanonical, env.aliceToken) || strings.Contains(metaCanonical, env.bobToken) {
					t.Fatalf("audit leaked bearer token: actor=%s meta=%s", ev.Actor, metaCanonical)
				}
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{
		"mcp.sessions.session_create",
		"mcp.sessions.session_send",
		"mcp.sessions.session_wait",
		"mcp.sessions.session_read",
		"mcp.sessions.session_list",
		"mcp.sessions.session_interrupt",
	} {
		if counts[action] == 0 {
			t.Errorf("missing signed audit ledger entry for %s (counts=%v)", action, counts)
		}
	}
	for _, mutAction := range []string{
		"mcp.sessions.session_create",
		"mcp.sessions.session_send",
		"mcp.sessions.session_interrupt",
	} {
		if intentCounts[mutAction] == 0 {
			t.Errorf("missing pre-action intent audit entry for %s (intentCounts=%v)", mutAction, intentCounts)
		}
	}
}

func TestAgentOrchestrationMCPWaitDoesNotStealChildReportAndCapsConcurrency(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	// Create parent session and delegated child session.
	stP, parentCreated, rawP := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "parent-run",
	})
	if stP != http.StatusCreated {
		t.Fatalf("create parent = %d %s", stP, rawP)
	}
	parentRef, _ := parentCreated["run_ref"].(string)

	stC, childCreated, rawC := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "child-run",
	})
	if stC != http.StatusCreated {
		t.Fatalf("create child = %d %s", stC, rawC)
	}
	childRef, _ := childCreated["run_ref"].(string)

	// Record parent -> child delegation lineage using the real sessions module seam.
	alicePrin, err := env.eng.authr.Authenticate(ctx, env.aliceToken)
	if err != nil {
		t.Fatal(err)
	}
	parentSessPrin, err := env.eng.sessionHooks.SessionCredentials.Authenticate(ctx, env.sessionBearer(t, parentRef))
	if err != nil {
		t.Fatal(err)
	}
	grant, err := env.eng.sessionsMod.AdmitAgentStart(ctx, env.tenant, parentSessPrin, alicePrin)
	if err != nil {
		t.Fatalf("AdmitAgentStart: %v", err)
	}
	if err := env.eng.sessionsMod.RecordAgentStart(ctx, env.tenant, parentSessPrin, grant, childRef, sessions.AgentRelationChild); err != nil {
		t.Fatalf("RecordAgentStart: %v", err)
	}
	if grant.Release != nil {
		grant.Release()
	}

	// Verify per-principal concurrency cap on session_wait (R6): with cap=1, a second
	// concurrent session_wait from Alice gets 429 too_many_waits, while the first observer
	// receives the child's stop event WITHOUT stealing the child report from parentRef (B5)!
	env.handler.maxConcurrentWaits = 1
	origObserveCap := env.handler.observe
	enteredCap := make(chan struct{})
	var enteredCapOnce sync.Once
	env.handler.observe = func(tenant model.TenantID, ref string) (<-chan sessions.AgentEvent, func()) {
		ch, stop := origObserveCap(tenant, ref)
		enteredCapOnce.Do(func() { close(enteredCap) })
		return ch, stop
	}
	waitDone := make(chan map[string]any, 1)
	go func() {
		_, body, _ := env.callTool(t, ctx, env.aliceToken, orchToolSessionWait, map[string]any{
			"run_ref":    childRef,
			"timeout_ms": 5000,
		})
		waitDone <- body
	}()
	select {
	case <-enteredCap:
	case <-time.After(2 * time.Second):
		env.handler.observe = origObserveCap
		t.Fatal("timed out waiting for first session_wait to subscribe")
	}
	env.handler.observe = origObserveCap

	// Second concurrent wait from Alice hits the per-caller cap (429).
	capSt, capBody, capRaw := env.callTool(t, ctx, env.aliceToken, orchToolSessionWait, map[string]any{
		"run_ref":    parentRef,
		"timeout_ms": 100,
	})
	if capSt != http.StatusTooManyRequests || !strings.Contains(capRaw, "too_many_waits") {
		t.Fatalf("concurrent wait above cap = %d %v (%s), want 429 too_many_waits", capSt, capBody, capRaw)
	}

	// Stop childRef; waitDone must wake with settled=true AND parentRef must still get agent_notice!
	stopCode, _, stopRaw := doDemoViewJSON(t, env.eng.api.Handler(), http.MethodPost, "/v1/m/sessions/runs/"+childRef+"/stop", env.aliceToken, env.tenantStr, map[string]any{})
	if stopCode != http.StatusOK {
		t.Fatalf("stop childRef = %d %s", stopCode, stopRaw)
	}
	settled := <-waitDone
	if settled["settled"] != true {
		t.Fatalf("expected observer session_wait settled=true, got %+v", settled)
	}

	// Wait briefly for the async agentRunSettled follow-up to persist agent_notice on parentRef.
	var parentNotified bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !parentNotified {
		if err := env.eng.store.View(ctx, env.tenant, func(sc store.Scope) error {
			walker, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				return errors.New("audit log does not expose WalkCanonical")
			}
			return walker.WalkCanonical(ctx, 0, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
				if ev.Action != "sessions.run.agent_notice" {
					return nil
				}
				var meta map[string]any
				if json.Unmarshal([]byte(metaCanonical), &meta) == nil &&
					meta["run_ref"] == childRef && meta["target_run_ref"] == parentRef {
					parentNotified = true
				}
				return nil
			})
		}); err != nil {
			t.Fatalf("read the audit ledger: %v", err)
		}
		if !parentNotified {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !parentNotified {
		t.Fatalf("read-only /mcp/sessions session_wait stole child %s completion notice from parent %s", childRef, parentRef)
	}
}

func TestAgentOrchestrationMCPAuditPreActionIntentAndPostActionOutcomeFailure(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	auditWrap := &failingAuditStore{Store: env.eng.store}
	env.handler.store = auditWrap

	// 1. Pre-action intent audit write fails (call #1): tool refuses with -32001 BEFORE creating any session!
	auditWrap.calls.Store(0)
	auditWrap.failOnCall.Store(1)
	w1 := env.callToolRaw(t, ctx, env.handler, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "must-not-be-created",
	})
	if !strings.Contains(w1.Body.String(), "-32001") || !strings.Contains(w1.Body.String(), "refused") {
		t.Fatalf("expected -32001 refusal when pre-action intent audit fails, got: %s", w1.Body.String())
	}

	// Verify ZERO runs were created when the pre-action intent write failed.
	auditWrap.failOnCall.Store(0)
	listSt, listBody, listRaw := env.callTool(t, ctx, env.aliceToken, orchToolSessionList, map[string]any{})
	if listSt != http.StatusOK || strings.Contains(listRaw, "must-not-be-created") {
		t.Fatalf("mutation ran despite pre-action audit failure: %d %v %s", listSt, listBody, listRaw)
	}

	// 2. Pre-action intent audit succeeds (call #1), mutation runs, post-action outcome audit fails (call #2):
	// handler MUST NOT falsely claim the action was refused; it returns 201 with run_ref and audit_warning!
	auditWrap.calls.Store(0)
	auditWrap.failOnCall.Store(2)
	w2 := env.callToolRaw(t, ctx, env.handler, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "created-with-outcome-warning",
	})
	raw2 := w2.Body.String()
	if strings.Contains(raw2, "tool execution refused") {
		t.Fatalf("falsely reported tool execution refused after session was already created: %s", raw2)
	}
	if !strings.Contains(raw2, `"http_status":201`) || !strings.Contains(raw2, `"audit_outcome_recorded":false`) || !strings.Contains(raw2, `"audit_warning"`) {
		t.Fatalf("expected 201 with audit_outcome_recorded=false and audit_warning, got: %s", raw2)
	}

	// 3. When the inner call is refused with a 4xx and post-action outcome audit fails,
	// audit_warning must report an error response rather than falsely saying "action executed".
	auditWrap.calls.Store(0)
	auditWrap.failOnCall.Store(2)
	w3 := env.callToolRaw(t, ctx, env.handler, env.viewerToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "viewer-refused-with-outcome-warning",
	})
	raw3 := w3.Body.String()
	if !strings.Contains(raw3, `"http_status":403`) || !strings.Contains(raw3, `"audit_outcome_recorded":false`) ||
		strings.Contains(raw3, "action executed") || !strings.Contains(raw3, "error response") {
		t.Fatalf("expected 403 with error-response audit_warning (not 'action executed'), got: %s", raw3)
	}
}

func TestAgentOrchestrationMCPHeldApprovalPromptAutoResumeAndOverflow(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	// 1. Held-for-approval launch (202 Accepted) queues the initial prompt (R3).
	env.holdLaunch.Store(true)
	stHeld, heldBody, heldRaw := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"prompt":               "run held preflight check",
	})
	env.holdLaunch.Store(false)
	if stHeld != http.StatusAccepted || heldBody["prompt_queued"] != true || heldBody["prompt_sent"] != true {
		t.Fatalf("held launch (202) did not queue prompt: status=%d body=%+v raw=%s", stHeld, heldBody, heldRaw)
	}
	heldRef, _ := heldBody["run_ref"].(string)
	qCode, _, qRaw := doDemoViewJSON(t, env.eng.api.Handler(), http.MethodGet, "/v1/m/sessions/runs/"+heldRef+"/queue", env.aliceToken, env.tenantStr, nil)
	if qCode != http.StatusOK || !strings.Contains(string(qRaw), "run held preflight check") {
		t.Fatalf("GET /runs/%s/queue missing queued prompt (%d): %s", heldRef, qCode, qRaw)
	}

	// 2. Auto-send to a stopped session queues the message and resumes the session (R4).
	stLive, liveBody, liveRaw := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
	})
	if stLive != http.StatusCreated {
		t.Fatalf("create live session = %d %s", stLive, liveRaw)
	}
	liveRef, _ := liveBody["run_ref"].(string)
	stopCode, _, stopRaw := doDemoViewJSON(t, env.eng.api.Handler(), http.MethodPost, "/v1/m/sessions/runs/"+liveRef+"/stop", env.aliceToken, env.tenantStr, map[string]any{})
	if stopCode != http.StatusOK {
		t.Fatalf("stop session = %d %s", stopCode, stopRaw)
	}
	sendSt, sendBody, sendRaw := env.callTool(t, ctx, env.aliceToken, orchToolSessionSend, map[string]any{
		"run_ref": liveRef,
		"text":    "wake and continue work",
		"mode":    "auto",
	})
	if sendSt >= 400 || sendBody["resume"] == nil {
		t.Fatalf("auto send to stopped session did not attempt resume: status=%d body=%+v raw=%s", sendSt, sendBody, sendRaw)
	}

	// 3. Oversized (> 1 MiB) API response reports 502 response_too_large instead of {} (R5).
	big := &sessionAPIResponse{header: make(http.Header)}
	_, _ = big.Write(bytes.Repeat([]byte("a"), (1<<20)+64))
	if !big.overflow {
		t.Fatal("expected sessionAPIResponse overflow above 1 MiB")
	}
	ovSt, ovBytes, _ := orchResponseBytes(big)
	if ovSt != http.StatusBadGateway || !strings.Contains(string(ovBytes), "response_too_large") {
		t.Fatalf("orchResponseBytes on overflow = %d %s, want 502 response_too_large", ovSt, ovBytes)
	}
}

func TestAgentOrchestrationMCPBoundedWaitNoGoroutineLeak(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	st, created, raw := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
	})
	if st != http.StatusCreated {
		t.Fatalf("session_create = %d %s", st, raw)
	}
	runRef, _ := created["run_ref"].(string)

	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	for i := 0; i < 8; i++ {
		wStatus, body, wRaw := env.callTool(t, ctx, env.aliceToken, orchToolSessionWait, map[string]any{
			"run_ref":    runRef,
			"timeout_ms": 30,
		})
		if wStatus != http.StatusOK || body["timed_out"] != true || body["settled"] != false {
			t.Fatalf("iter %d wait timeout = %d %v (%s)", i, wStatus, body, wRaw)
		}
	}
	origObserve := env.handler.observe
	for i := 0; i < 5; i++ {
		entered := make(chan struct{})
		env.handler.observe = func(tenant model.TenantID, ref string) (<-chan sessions.AgentEvent, func()) {
			ch, stop := origObserve(tenant, ref)
			close(entered)
			return ch, stop
		}
		cctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
			}
			cancel()
		}()
		wStatus, _, wRaw := env.callTool(t, cctx, env.aliceToken, orchToolSessionWait, map[string]any{
			"run_ref":    runRef,
			"timeout_ms": 5000,
		})
		if wStatus != http.StatusOK {
			t.Fatalf("canceled wait = %d (%s)", wStatus, wRaw)
		}
	}
	env.handler.observe = origObserve

	stopEntered := make(chan struct{})
	env.handler.observe = func(tenant model.TenantID, ref string) (<-chan sessions.AgentEvent, func()) {
		ch, stop := origObserve(tenant, ref)
		close(stopEntered)
		return ch, stop
	}
	done := make(chan map[string]any, 1)
	go func() {
		_, body, _ := env.callTool(t, ctx, env.aliceToken, orchToolSessionWait, map[string]any{
			"run_ref":    runRef,
			"timeout_ms": 5000,
		})
		done <- body
	}()
	select {
	case <-stopEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session_wait observer subscription")
	}
	env.handler.observe = origObserve
	doDemoViewJSON(t, env.eng.api.Handler(), http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/stop", env.aliceToken, env.tenantStr, map[string]any{})
	settledBody := <-done
	if settledBody["settled"] != true || settledBody["timed_out"] != false {
		t.Fatalf("expected wait to wake settled=true on stop, got %+v", settledBody)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline+3 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseline+3 {
		t.Fatalf("goroutine leak after session_wait loops: baseline=%d after=%d", baseline, after)
	}
}

func TestAgentOrchestrationMCPWaitDoesNotDiscloseSessionTextToOverseerOrNonOutputReader(t *testing.T) {
	licensed := thisEdition.steerOthers
	thisEdition.steerOthers = func() error { return nil }
	t.Cleanup(func() { thisEdition.steerOthers = licensed })

	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	// 1. Overseer on another person's session (owner has sessions:run:read + sessions:run:admin,
	// fails readsContent): session_wait MUST NOT disclose Summary, HeadSHA, Branch, or Reason.
	stA, createdA, rawA := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "alice-overseen-run",
	})
	if stA != http.StatusCreated {
		t.Fatalf("alice create = %d %s", stA, rawA)
	}
	aliceRun, _ := createdA["run_ref"].(string)

	const secretAlpha = "CONFIDENTIAL_ASSISTANT_ANSWER_ALPHA_9911"
	const shaAlpha = "abcdef1234567890abcdef1234567890abcdef12"
	env.handler.observe = func(_ model.TenantID, ref string) (<-chan sessions.AgentEvent, func()) {
		ch := make(chan sessions.AgentEvent, 1)
		ch <- sessions.AgentEvent{
			Event:       "session.turn_completed",
			ChildRunRef: ref,
			SID:         "sid-secret",
			Status:      "idle",
			Summary:     secretAlpha,
			Branch:      "feat/private-branch",
			HeadSHA:     shaAlpha,
			Reason:      "private-reason",
			At:          "2026-12-25T20:00:00Z",
		}
		return ch, func() {}
	}

	overseerSt, overseerBody, overseerRaw := env.callTool(t, ctx, env.ownerToken, orchToolSessionWait, map[string]any{
		"run_ref":    aliceRun,
		"timeout_ms": 2000,
	})
	if overseerSt != http.StatusOK || overseerBody["settled"] != true {
		t.Fatalf("overseer session_wait = %d %+v (%s), want 200 settled=true", overseerSt, overseerBody, overseerRaw)
	}
	evMap, _ := overseerBody["event"].(map[string]any)
	if evMap["event"] != "session.turn_completed" || evMap["run_ref"] != aliceRun ||
		evMap["status"] != "idle" || evMap["occurred_at"] != "2026-12-25T20:00:00Z" {
		t.Fatalf("unexpected sanitized wait event for overseer: %+v", evMap)
	}
	for _, forbidden := range []string{secretAlpha, shaAlpha, "feat/private-branch", "private-reason", `"summary"`, `"head_sha"`} {
		if strings.Contains(overseerRaw, forbidden) {
			t.Fatalf("overseer session_wait disclosed %q: %s", forbidden, overseerRaw)
		}
	}
	if readSt, _, readRaw := env.callTool(t, ctx, env.ownerToken, orchToolSessionRead, map[string]any{
		"run_ref": aliceRun, "view": "messages",
	}); readSt != http.StatusNotFound {
		t.Fatalf("overseer session_read messages = %d (%s), want 404", readSt, readRaw)
	}

	// 2. Role without sessions:output:read (Bob creates a session, then is demoted to viewer so he
	// still passes sessions:run:read on his own run but fails sessions:output:read): session_wait
	// MUST return only metadata (event, run_ref, status, occurred_at) and zero output text.
	stB, createdB, rawB := env.callTool(t, ctx, env.bobToken, orchToolSessionCreate, map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRefB,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"name":                 "bob-demoted-viewer-run",
	})
	if stB != http.StatusCreated {
		t.Fatalf("bob create = %d %s", stB, rawB)
	}
	bobRun, _ := createdB["run_ref"].(string)

	ownerP, err := env.eng.authr.Authenticate(ctx, env.ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	bobP, err := env.eng.authr.Authenticate(ctx, env.bobToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.eng.authr.GrantMembership(ctx, ownerP, bobP.UserID, env.tenant, auth.RoleViewer, ""); err != nil {
		t.Fatal(err)
	}

	const secretBeta = "CONFIDENTIAL_ASSISTANT_ANSWER_BETA_7744"
	const shaBeta = "fedcba0987654321fedcba0987654321fedcba09"
	env.handler.observe = func(_ model.TenantID, ref string) (<-chan sessions.AgentEvent, func()) {
		ch := make(chan sessions.AgentEvent, 1)
		ch <- sessions.AgentEvent{
			Event:       "session.completed",
			ChildRunRef: ref,
			Status:      "completed",
			Summary:     secretBeta,
			HeadSHA:     shaBeta,
			At:          "2026-12-25T20:05:00Z",
		}
		return ch, func() {}
	}

	viewerSt, viewerBody, viewerRaw := env.callTool(t, ctx, env.bobToken, orchToolSessionWait, map[string]any{
		"run_ref":    bobRun,
		"timeout_ms": 2000,
	})
	if viewerSt != http.StatusOK || viewerBody["settled"] != true {
		t.Fatalf("viewer session_wait = %d %+v (%s), want 200 settled=true", viewerSt, viewerBody, viewerRaw)
	}
	evMapB, _ := viewerBody["event"].(map[string]any)
	if evMapB["event"] != "session.completed" || evMapB["run_ref"] != bobRun ||
		evMapB["status"] != "completed" || evMapB["occurred_at"] != "2026-12-25T20:05:00Z" {
		t.Fatalf("unexpected sanitized wait event for viewer: %+v", evMapB)
	}
	for _, forbidden := range []string{secretBeta, shaBeta, `"summary"`, `"head_sha"`} {
		if strings.Contains(viewerRaw, forbidden) {
			t.Fatalf("viewer session_wait disclosed %q: %s", forbidden, viewerRaw)
		}
	}
	if readSt, _, readRaw := env.callTool(t, ctx, env.bobToken, orchToolSessionRead, map[string]any{
		"run_ref": bobRun, "view": "messages",
	}); readSt != http.StatusForbidden {
		t.Fatalf("viewer session_read messages = %d (%s), want 403", readSt, readRaw)
	}
}

func TestAgentOrchestrationMCPCreateIdempotencyReplayDoesNotDoublePrompt(t *testing.T) {
	env := newOrchMCPTestEnv(t)
	ctx := t.Context()

	countTurns := func(runRef string) int {
		t.Helper()
		var n int
		if err := env.eng.store.View(ctx, env.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(model.Kind("sessions.run_turn"))
			if err != nil {
				return err
			}
			rows, _, err := repo.List(ctx, model.Query{
				Filters: []model.Filter{{Column: "run_ref", Op: model.OpEq, Value: runRef}},
				Limit:   20,
			})
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// 1. Direct 201 create with idempotency_key + prompt: retrying with the same key must replay
	// the run and deduplicate the initial prompt via deterministic command_id (never double-send).
	createArgs := map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"idempotency_key":      "orch-idem-create-201",
		"prompt":               "run initial check exactly once",
	}
	st1, body1, raw1 := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, createArgs)
	if st1 != http.StatusCreated || body1["prompt_sent"] != true {
		t.Fatalf("first create = %d %+v (%s), want 201 prompt_sent=true", st1, body1, raw1)
	}
	runRef, _ := body1["run_ref"].(string)
	if runRef == "" {
		t.Fatalf("missing run_ref: %s", raw1)
	}
	if turns := countTurns(runRef); turns != 1 {
		t.Fatalf("after first create: turns=%d, want 1", turns)
	}

	st2, body2, raw2 := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, createArgs)
	if st2 != http.StatusCreated || body2["run_ref"] != runRef || body2["replayed"] != true || body2["prompt_sent"] != true {
		t.Fatalf("replayed create = %d %+v (%s), want 201 same run_ref with replayed=true", st2, body2, raw2)
	}
	if turns := countTurns(runRef); turns != 1 {
		t.Fatalf("idempotency replay sent prompt twice: turns=%d, want 1", turns)
	}
	qCode, qBody, qRaw := doDemoViewJSON(t, env.eng.api.Handler(), http.MethodGet, "/v1/m/sessions/runs/"+runRef+"/queue", env.aliceToken, env.tenantStr, nil)
	if items, _ := qBody["items"].([]any); qCode != http.StatusOK || len(items) != 0 {
		t.Fatalf("idempotency replay unexpectedly queued duplicate prompt: code=%d raw=%s", qCode, qRaw)
	}

	// Reusing the same idempotency_key with a DIFFERENT prompt must refuse (409 prompt_error)
	// and must not create a second turn or queued message.
	conflictArgs := map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"idempotency_key":      "orch-idem-create-201",
		"prompt":               "different prompt under reused key",
	}
	st3, body3, raw3 := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, conflictArgs)
	if st3 != http.StatusCreated || body3["replayed"] != true || body3["prompt_error"] == nil {
		t.Fatalf("reused key with different prompt = %d %+v (%s), want replayed=true with prompt_error", st3, body3, raw3)
	}
	if turns := countTurns(runRef); turns != 1 {
		t.Fatalf("different prompt under reused key created turn: turns=%d, want 1", turns)
	}

	// 2. Held 202 create with idempotency_key + prompt: retrying must queue the prompt once.
	env.holdLaunch.Store(true)
	t.Cleanup(func() { env.holdLaunch.Store(false) })
	heldArgs := map[string]any{
		"provider_profile_ref": env.profileRef,
		"workspace_ref":        env.folderRef,
		"transport":            "stream-json",
		"permission_mode":      "default",
		"isolation":            "native",
		"idempotency_key":      "orch-idem-create-202",
		"prompt":               "queue held prompt exactly once",
	}
	hSt1, hBody1, hRaw1 := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, heldArgs)
	if hSt1 != http.StatusAccepted || hBody1["prompt_queued"] != true {
		t.Fatalf("first held create = %d %+v (%s), want 202 prompt_queued=true", hSt1, hBody1, hRaw1)
	}
	heldRef, _ := hBody1["run_ref"].(string)

	hSt2, hBody2, hRaw2 := env.callTool(t, ctx, env.aliceToken, orchToolSessionCreate, heldArgs)
	if hSt2 != http.StatusAccepted || hBody2["run_ref"] != heldRef || hBody2["replayed"] != true || hBody2["prompt_queued"] != true {
		t.Fatalf("replayed held create = %d %+v (%s), want 202 same run_ref replayed=true", hSt2, hBody2, hRaw2)
	}
	hqCode, hqBody, hqRaw := doDemoViewJSON(t, env.eng.api.Handler(), http.MethodGet, "/v1/m/sessions/runs/"+heldRef+"/queue", env.aliceToken, env.tenantStr, nil)
	if items, _ := hqBody["items"].([]any); hqCode != http.StatusOK || len(items) != 1 {
		t.Fatalf("held idempotency replay queued prompt twice: code=%d items=%d raw=%s", hqCode, len(items), hqRaw)
	}
}
