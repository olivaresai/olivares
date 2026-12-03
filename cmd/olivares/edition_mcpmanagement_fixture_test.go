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
	"github.com/olivaresai/olivares/core/store"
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

const productMCPEchoServer = `import json, sys
for line in sys.stdin:
    req = json.loads(line)
    if 'id' not in req: continue
    method = req['method']
    if method == 'initialize':
        result = {'protocolVersion':'2025-11-25','capabilities':{'tools':{}},'serverInfo':{'name':'hu-echo','version':'1'}}
    elif method == 'tools/list':
        result = {'tools':[{'name':'hu_echo','description':'HU echo','inputSchema':{'type':'object','properties':{'text':{'type':'string'}},'required':['text']}}]}
    else:
        result = {'content':[{'type':'text','text':'hu-echo says: '+req['params']['arguments']['text']}],'isError':False}
    print(json.dumps({'jsonrpc':'2.0','id':req['id'],'result':result}),flush=True)
`

// mcpReachPeople is an engine with an administrator and members whose sessions
// stay open, at the edition the test names: who a server reaches is then asked of
// the one rule the launch, the list and both call doors ask (assignedToSession).
type mcpReachPeople struct {
	d       departmentEngine
	profile string
}

func newMCPReachPeople(t *testing.T, edition string) mcpReachPeople {
	t.Helper()
	saved := thisEdition.grantEdition
	t.Cleanup(func() { thisEdition.grantEdition = saved })
	thisEdition.grantEdition = func() string { return edition }
	// The source bindings run so that, where providers are granted, a person can be given one.
	d := departmentEngine{t: t, s: bootStubSessionEngine(t, false, "sourcescope")}
	entitled(t) // MCP server management is licensed in the Business build; the license goes in after boot
	d.tenant = model.TenantID(d.s.tenant)
	return mcpReachPeople{d: d, profile: d.sharedProfile(d.s.home, "Shared stub")}
}

// sessionOf signs the person in and starts a session of theirs that stays open
// until the test ends. Where the organization's providers are granted (Olivares AI Business,
// EDITIONS.md P11 and P12) a person launches only on a provider assigned to them, so the
// organization gives them the shared profile first, as its administrator would.
func (p mcpReachPeople) sessionOf(email string) string {
	p.d.t.Helper()
	token := p.d.login(email)
	if thisEdition.providersGranted != nil && thisEdition.providersGranted() {
		code, who, raw := p.d.as(token, "GET", "/v1/auth/whoami", nil)
		person, _ := who["user_id"].(string)
		if code != http.StatusOK || person == "" {
			p.d.t.Fatalf("whoami of %s = %d %s", email, code, raw)
		}
		p.d.assignPersonOnce("profile", p.profile, model.ID(person))
	}
	code, body, raw := p.d.as(token, "POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": p.profile,
	})
	if code != http.StatusCreated {
		p.d.t.Fatalf("%s could not start a session: %d %s", email, code, raw)
	}
	run := body["run_ref"].(string)
	p.d.t.Cleanup(func() { p.d.as(token, "POST", "/v1/m/sessions/runs/"+run+"/stop", map[string]any{}) })
	return run
}

// assignPersonOnce is assignPerson for a person who may have been given the source already: a
// second session of theirs finds the assignment the first one stored.
func (d departmentEngine) assignPersonOnce(sourceType, sourceRef string, person model.ID) {
	d.t.Helper()
	var assigned bool
	if err := d.s.eng.store.View(d.t.Context(), d.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sourcescope.binding")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(d.t.Context(), model.Query{Filters: []model.Filter{
			{Column: "source_type", Op: model.OpEq, Value: sourceType},
			{Column: "source_ref", Op: model.OpEq, Value: sourceRef},
			{Column: "scope_tree", Op: model.OpEq, Value: "user"},
			{Column: "scope_ref", Op: model.OpEq, Value: person.String()},
		}, Limit: 1})
		assigned = len(rows) > 0
		return err
	}); err != nil {
		d.t.Fatal(err)
	}
	if !assigned {
		d.assignPerson(sourceType, sourceRef, person)
	}
}

// write adds a server (id "") or changes one, and returns the answer.
func (p mcpReachPeople) write(id string, server map[string]any) (int, map[string]any, string) {
	p.d.t.Helper()
	version := p.d.s.do("GET", "/v1/console/mcp-gateway", nil, http.StatusOK)["version"]
	method, path := "POST", "/v1/console/mcp-gateway/servers"
	if id != "" {
		method, path = "PUT", path+"/"+id
	}
	return doDemoViewJSON(p.d.t, p.d.s.eng.api.Handler(), method, path, p.d.login(mcpReachAdmin), p.d.s.tenant, map[string]any{"version": version, "server": server})
}

// mcpReachAdmin is the administrator bootStubSessionEngine sets up.
const mcpReachAdmin = "dormant@olivares.ai"

// server adds a server with the targets and returns its identifier.
func (p mcpReachPeople) server(name string, targets ...map[string]any) string {
	p.d.t.Helper()
	code, body, raw := p.write("", map[string]any{"name": name, "command": "npx", "targets": targets})
	if code != http.StatusCreated {
		p.d.t.Fatalf("add %s = %d %s", name, code, raw)
	}
	for _, item := range body["servers"].([]any) {
		if row := item.(map[string]any); row["name"] == name {
			return row["id"].(string)
		}
	}
	p.d.t.Fatalf("the answer does not hold %s: %s", name, raw)
	return ""
}

// reaches asks the reach rule whether the stored server reaches the open session.
func (p mcpReachPeople) reaches(id, run string) bool {
	p.d.t.Helper()
	snapshot, err := p.d.s.eng.sessionMCP.Get(p.d.t.Context(), p.d.tenant)
	if err != nil {
		p.d.t.Fatal(err)
	}
	for _, row := range snapshot.Servers {
		if row.ID != id {
			continue
		}
		ok, err := p.d.s.eng.sessionMCP.assignedToSession(p.d.t.Context(), p.d.tenant, auth.Principal{SessionRunRef: run})(row)
		if err != nil {
			p.d.t.Fatalf("the reach of %s in %s could not be read: %v", id, run, err)
		}
		return ok
	}
	p.d.t.Fatalf("no server %s", id)
	return false
}

// leave takes the person out of the group, as the directory or an administrator does.
func (p mcpReachPeople) leave(group, user model.ID) {
	p.d.t.Helper()
	if err := p.d.s.eng.store.AuthMutate(p.d.t.Context(), func(as store.AuthScope) error {
		rows, _, err := as.GroupMembers().List(p.d.t.Context(), model.Query{Filters: []model.Filter{
			{Column: "group_id", Op: model.OpEq, Value: group.String()},
			{Column: "user_id", Op: model.OpEq, Value: user.String()},
		}, Limit: 1})
		if err != nil || len(rows) != 1 {
			return fmt.Errorf("the person is in the group %d times: %v", len(rows), err)
		}
		return as.GroupMembers().Delete(p.d.t.Context(), rows[0].ID)
	}); err != nil {
		p.d.t.Fatal(err)
	}
}

// workspaceOf is the workspace a session's run was admitted in: a node of the
// assignment tree its targets are matched against.
func (p mcpReachPeople) workspaceOf(run string) string {
	p.d.t.Helper()
	var id string
	if err := p.d.s.eng.store.View(p.d.t.Context(), p.d.tenant, func(sc store.Scope) error {
		targets, err := p.d.s.eng.sessionsMod.RunAssignmentTargets(p.d.t.Context(), sc, run)
		for _, target := range targets {
			if target.Kind == "workspace" {
				id = target.ID
			}
		}
		return err
	}); err != nil || id == "" {
		p.d.t.Fatalf("the session %s has no workspace in its assignment tree: %v", run, err)
	}
	return id
}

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
