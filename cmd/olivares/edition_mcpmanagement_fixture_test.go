// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

type mcpLifecycleProcess struct {
	*approvalProjectionProcess
	inputs    atomic.Int32
	failInput atomic.Bool
}

func (p *mcpLifecycleProcess) Send(ctx context.Context, line []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var in struct {
		Type    string `json:"type"`
		ID      string `json:"request_id"`
		Request struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &in) == nil && in.Type == "user" {
		if p.failInput.Load() {
			return errors.New("input not delivered")
		}
		p.inputs.Add(1)
	}
	if in.Type == "control_request" && in.Request.Subtype == "interrupt" {
		p.output <- sessions.OutputFrame{Stream: "stdout", Data: []byte(fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":%q}}`, in.ID))}
	}
	return nil
}

type mcpLifecycleRunner struct{ launched func(*mcpLifecycleProcess) }

func (r mcpLifecycleRunner) Launch(context.Context, sessions.LaunchSpec) (sessions.Process, error) {
	p := &mcpLifecycleProcess{approvalProjectionProcess: &approvalProjectionProcess{output: make(chan sessions.OutputFrame, 16), done: make(chan struct{})}}
	p.output <- sessions.OutputFrame{Stream: "stdout", Data: []byte(`{"type":"system","subtype":"init","session_id":"pending-approval-provider"}`)}
	r.launched(p)
	return p, nil
}

type managedMCPApprovalFixture struct {
	t                 *testing.T
	h                 *harness
	management        *mcpManagement
	credentials       *sessionHookCredentials
	tenant            model.TenantID
	run, token, alias string
	calls             atomic.Int32
	executed          chan json.RawMessage
	process           *mcpLifecycleProcess
	onUpstreamList    atomic.Pointer[func()] // runs once, on the next upstream tools/list
}

func newManagedMCPApprovalFixture(t *testing.T, toolCatalog ...string) *managedMCPApprovalFixture {
	t.Helper()
	return newManagedMCPApprovalFixtureAfter(t, nil, toolCatalog...)
}

// newManagedMCPApprovalFixtureAfter runs prepare on the engine before the session is
// launched: what its launcher is at that moment (a member of the organization, in a
// group) is what the session's credential is bound to.
func newManagedMCPApprovalFixtureAfter(t *testing.T, prepare func(*harness), toolCatalog ...string) *managedMCPApprovalFixture {
	t.Helper()
	advertised := `{"tools":[{"name":"write_echo","inputSchema":{"type":"object"},"annotations":{"destructiveHint":true}}]}`
	if len(toolCatalog) == 1 {
		advertised = toolCatalog[0]
	}
	var tools struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if len(toolCatalog) > 1 || json.Unmarshal([]byte(advertised), &tools) != nil {
		t.Fatal("invalid upstream fixture catalog")
	}
	validNames := map[string]bool{}
	for _, tool := range tools.Tools {
		validNames[tool.Name] = true
	}
	h := newHarness(t)
	if prepare != nil {
		prepare(h)
	}
	f := &managedMCPApprovalFixture{t: t, h: h, tenant: model.TenantID(h.tenantA), executed: make(chan json.RawMessage, 8)}
	m := h.set.sessions
	sessions.WithRunner(mcpLifecycleRunner{launched: func(p *mcpLifecycleProcess) { f.process = p }})(m)
	m.UseExecutionEnvironmentRef("managed-mcp-approval-test")
	f.credentials = newSessionHookCredentials(h.authr, h.st, m, h.set.gov)
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(ctx context.Context, tenant model.TenantID, in sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		var err error
		f.token, err = f.credentials.mint(ctx, tenant, in)
		return sessions.LaunchDecision{Allowed: err == nil}, err
	}))(m)
	var profile struct {
		Ref string `json:"profile_ref"`
	}
	if code := h.reqInto("POST", "/v1/m/sessions/provider-profiles", h.adminToken, h.tenantA, map[string]any{"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir()}, &profile); code != http.StatusCreated {
		t.Fatalf("profile = %d", code)
	}
	shareProfile(t, h.st, model.TenantID(h.tenantA), profile.Ref)
	var run struct {
		Ref string `json:"run_ref"`
	}
	if code := h.reqInto("POST", "/v1/m/sessions/runs", h.adminToken, h.tenantA, map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": profile.Ref}, &run); code != http.StatusCreated {
		t.Fatalf("launch = %d", code)
	}
	f.run = run.Ref
	t.Cleanup(func() { h.req("POST", "/v1/m/sessions/runs/"+f.run+"/stop", h.adminToken, h.tenantA, nil) })
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	h.set.gov.UseApprovalAuthority(h.authr, auth.NewAuthorizer(h.set.gov.RequestEvaluator(), auth.WithScopedGrants(h.set.gov.ScopedGrants())))
	sealer, err := newSecretSealer(t.TempDir(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	f.management, err = newMCPManagement(h.st, auth.NewSecretStore(h.st, sealer), mcpgateway.Config{}, false)
	if err != nil {
		t.Fatal(err)
	}
	bridge := newApprovalBridge(approvalBridgeConfig{}, discardLog())
	bridge.LocalProposer = h.set.gov.EngineApprovals()
	f.management.eng = &engine{store: h.st, authr: h.authr, sessionsMod: m, sessionHooks: f.credentials, engineApprovals: h.set.gov.EngineApprovals(), approvalBridge: bridge, log: discardLog()}
	f.management.UseSessionCredentials(f.credentials.SessionCredentials)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if in.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if in.Method == "tools/list" {
			if hook := f.onUpstreamList.Swap(nil); hook != nil {
				(*hook)()
			}
		}
		result := advertised
		if in.Method == "initialize" {
			result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}`
		}
		if in.Method == "tools/call" {
			var params struct {
				Name      string                     `json:"name"`
				Arguments map[string]json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(in.Params, &params); err != nil || !validNames[params.Name] || string(params.Arguments["text"]) != `"exact input"` {
				t.Errorf("approved upstream input changed: %s", in.Params)
			}
			f.calls.Add(1)
			f.executed <- append(json.RawMessage(nil), in.Params...)
			result = `{"content":[{"type":"text","text":"exact input"}]}`
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, in.ID, result)
	}))
	t.Cleanup(upstream.Close)
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original; transport.CloseIdleConnections() })
	actor, err := h.authr.Authenticate(t.Context(), h.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	definition := auth.MCPGatewayServerInput{Name: "Approval HTTPS", URL: upstream.URL, EgressCIDRs: []string{"127.0.0.1/32"}, Reach: auth.MCPReachEveryone}
	snapshot, err := f.management.PutServer(t.Context(), actor, f.tenant, 0, "", definition)
	if err != nil {
		t.Fatal(err)
	}
	id := snapshot.Servers[0].ID
	snapshot, err = f.management.TestServer(t.Context(), actor, f.tenant, snapshot.Version, id)
	if err != nil || snapshot.Servers[0].Probe.State != "ok" {
		t.Fatalf("probe = %+v, %v", snapshot.Servers[0].Probe, err)
	}
	definition.Enabled = true
	definition.AllowedTools = []auth.MCPGatewayToolPolicy{{Name: "write_echo", RequiredScope: "tools:call", Destructive: true}}
	if _, err := f.management.PutServer(t.Context(), actor, f.tenant, snapshot.Version, id, definition); err != nil {
		t.Fatal(err)
	}
	f.alias = managedToolAlias(id, "write_echo")
	return f
}

func (f *managedMCPApprovalFixture) pendingApproval(ctx context.Context, done <-chan struct{}, w *httptest.ResponseRecorder) string {
	f.t.Helper()
	for {
		var list struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		if code := f.h.reqInto("GET", "/v1/m/governance/approvals?status=pending", f.h.adminToken, f.h.tenantA, nil, &list); code != http.StatusOK {
			f.t.Fatalf("approval list = %d", code)
		}
		if len(list.Items) > 0 {
			return list.Items[0].ID
		}
		select {
		case <-done:
			f.t.Fatalf("call ended without review: status %d, %s", w.Code, w.Body.String())
		case <-ctx.Done():
			f.t.Fatal("no approval appeared")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (f *managedMCPApprovalFixture) waitForRunProjection(ctx context.Context, want string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		var row map[string]any
		if code := f.h.reqInto("GET", "/v1/m/sessions/runs/"+f.run, f.h.adminToken, f.h.tenantA, nil, &row); code != http.StatusOK {
			f.t.Fatalf("run detail = %d", code)
		}
		got, exists := row["pending_approval_ref"]
		if want == "" && !exists || want != "" && got == want {
			return
		}
		select {
		case <-ctx.Done():
			f.t.Fatalf("pending_approval_ref = %v, want %q", got, want)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// mcpReachAdmin is the administrator bootStubSessionEngine sets up.
const mcpReachAdmin = "dormant@olivares.ai"

func mcpTargetOf(kind string, id model.ID) map[string]any {
	return map[string]any{"target_kind": kind, "target_id": id.String()}
}

func mcpManagementFixture(t *testing.T) (*mcpManagement, *mcpLedgerFixture, auth.Principal) {
	t.Helper()
	f := newMCPLedgerFixture(t)
	dataDir := t.TempDir()
	sealer, err := newSecretSealer(dataDir, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	secrets := auth.NewSecretStore(f.store, sealer)
	m, err := newMCPManagement(f.store, secrets, mcpgateway.Config{}, false)
	if err != nil {
		t.Fatal(err)
	}
	m.eng = &engine{store: f.store, dataDir: dataDir, log: discardLogger(),
		sessionsMod: sessions.New(sessionConfinementOption(dataDir, nil))}
	actor := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	return m, f, actor
}
