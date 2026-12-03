// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The session coordination tools on /session/mcp: offered to issued session credentials
// only, acting as the session's launcher through the console's routes, a start bounded by
// the launcher's own permission mode and edition, and every refusal answered as the tools
// answer, never with the session's bearer.

type fakeDelivery struct {
	ref, text, mode string
	fresh           bool
}

type fakeAgentModule struct {
	mu             sync.Mutex
	grant          sessions.AgentStartGrant
	admitErr       error
	admitted       int
	released       int
	recorded       []string
	delivered      []fakeDelivery
	deliveryResult sessions.AgentDelivery
	sessions       map[string]sessions.AgentSession
	cascade        []string
	launchers      []auth.Principal
	audited        []string
}

func (f *fakeAgentModule) note(launcher auth.Principal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.launchers = append(f.launchers, launcher)
}

func (f *fakeAgentModule) AgentSessions(_ context.Context, _ model.TenantID, _, launcher auth.Principal, _ sessions.AgentSessionFilter) (sessions.AgentSessionPage, error) {
	f.note(launcher)
	page := sessions.AgentSessionPage{Items: []sessions.AgentSession{}}
	for _, s := range f.sessions {
		page.Items = append(page.Items, s)
	}
	return page, nil
}

func (f *fakeAgentModule) AgentSession(_ context.Context, _ model.TenantID, session, launcher auth.Principal, ref string, _ bool) (sessions.AgentSession, error) {
	f.note(launcher)
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		return s, nil
	}
	if ref == session.SessionRunRef {
		return sessions.AgentSession{RunRef: ref, Self: true, Tool: "claude", PermissionMode: f.grant.PermissionMode, Status: "running"}, nil
	}
	return sessions.AgentSession{}, &agentRefusal{status: http.StatusNotFound, message: "session not found"}
}

func (f *fakeAgentModule) AgentDeliver(_ context.Context, _ model.TenantID, _, launcher auth.Principal, ref, text, mode string, fresh bool) (sessions.AgentDelivery, error) {
	f.note(launcher)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, fakeDelivery{ref, text, mode, fresh})
	out := f.deliveryResult
	out.RunRef = ref
	return out, nil
}

func (f *fakeAgentModule) AdmitAgentStart(context.Context, model.TenantID, auth.Principal, auth.Principal) (sessions.AgentStartGrant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.admitted++
	if f.admitErr != nil {
		return sessions.AgentStartGrant{}, f.admitErr
	}
	grant := f.grant
	grant.Release = func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.released++
	}
	return grant, nil
}

func (f *fakeAgentModule) RecordAgentStart(_ context.Context, _ model.TenantID, _ auth.Principal, _ sessions.AgentStartGrant, child, relation string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, child+"/"+relation)
	return nil
}

func (f *fakeAgentModule) AgentStartLimits(context.Context, model.TenantID, auth.Principal, auth.Principal) (int, int, error) {
	return f.grant.Depth, 0, nil
}

func (f *fakeAgentModule) AgentOriginCommit(context.Context, model.TenantID, auth.Principal, auth.Principal, string) (string, error) {
	return strings.Repeat("a", 40), nil
}

func (f *fakeAgentModule) AuditAgentAct(_ context.Context, _ model.TenantID, _ auth.Principal, action, target string, _ map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audited = append(f.audited, action+":"+target)
	return nil
}

func (f *fakeAgentModule) CancelAgentTree(context.Context, model.TenantID, string, string, string) ([]string, error) {
	return f.cascade, nil
}

// autonomyEdge is a session MCP edge with an issued session credential and the tools' engine
// side faked: routes and launches are recorded, never served.
type autonomyEdge struct {
	h        *sessionMCPHandler
	module   *fakeAgentModule
	bearer   string
	session  auth.Principal
	edition  string
	routes   []string
	launches []launchCall
	serve    func(w http.ResponseWriter, r *http.Request)
	launch   func(w http.ResponseWriter, r *http.Request)
	begin    error
	events   chan sessions.AgentEvent
}

type launchCall struct {
	method, path string
	body         map[string]any
	principal    auth.Principal
	tenant       model.TenantID
}

func newAutonomyEdge(t *testing.T) *autonomyEdge {
	t.Helper()
	a, tenant, _, launcher, _, _ := workSessionEdgePrincipals(t)
	issuer := auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil })
	run := model.NewID().String()
	bearer, err := issuer.Mint(t.Context(), launcher, auth.SessionScope{
		TenantID: tenant, WorkspaceID: model.NewID(), FolderRef: "fixture", SessionRef: "osn_" + model.NewID().String(), RunRef: run, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := issuer.Authenticate(t.Context(), bearer)
	if err != nil {
		t.Fatal(err)
	}
	e := &autonomyEdge{bearer: bearer, session: session, edition: license.EditionCommunity, events: make(chan sessions.AgentEvent, 1)}
	e.module = &fakeAgentModule{sessions: map[string]sessions.AgentSession{}, grant: sessions.AgentStartGrant{
		Depth: 1, ParentRunRef: run, Root: run, WorkspaceRef: "ws-parent", ProfileRef: "ppf_parent", PermissionMode: "acceptEdits", Isolation: "native",
	}}
	e.serve = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
	e.launch = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"run_ref":"child-1","state":"pending"}`))
	}
	autonomy := &sessionAutonomy{
		module:  e.module,
		edition: func() string { return e.edition },
		serve: func(w http.ResponseWriter, r *http.Request, p auth.Principal) {
			e.routes = append(e.routes, r.Method+" "+r.URL.RequestURI())
			e.serve(w, r)
		},
		launch: func(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID) {
			call := launchCall{method: r.Method, path: r.URL.Path, principal: p, tenant: tenant}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &call.body)
			e.launches = append(e.launches, call)
			e.launch(w, r)
		},
		minting: func(context.Context, auth.Principal) (auth.Principal, error) { return launcher, nil },
		beginCall: func(ctx context.Context, _ auth.Principal) (context.Context, func(), error) {
			return ctx, func() {}, e.begin
		},
		watch: func(model.TenantID, string) (<-chan sessions.AgentEvent, func()) { return e.events, func() {} },
	}
	e.h = &sessionMCPHandler{authr: issuer, issuedSessionOnly: true, autonomy: autonomy}
	return e
}

// call makes one JSON-RPC call; it answers the tool result's structured content, or the
// protocol error's code.
func (e *autonomyEdge) call(t *testing.T, name string, args any) (map[string]any, int) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(raw)))
	r.Header.Set("Authorization", "Bearer "+e.bearer)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), e.bearer) {
		t.Fatalf("%s answered the session's bearer: %s", name, w.Body.String())
	}
	var reply struct {
		Result struct {
			Structured map[string]any `json:"structuredContent"`
			IsError    bool           `json:"isError"`
		} `json:"result"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s = %d %s", name, w.Code, w.Body.String())
	}
	if reply.Error != nil {
		return nil, reply.Error.Code
	}
	return reply.Result.Structured, 0
}

// agentRefusalEdition is the edition an edition_required refusal of a session tool names, or
// "" when out is not one.
func agentRefusalEdition(out map[string]any) string {
	body, _ := out["body"].(map[string]any)
	refusal, _ := body["error"].(map[string]any)
	if refusal["code"] != "edition_required" {
		return ""
	}
	edition, _ := refusal["edition"].(string)
	return edition
}

func toolNames(t *testing.T, h *sessionMCPHandler, bearer string) map[string]map[string]any {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	r.Header.Set("Authorization", "Bearer "+bearer)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var reply struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	out := map[string]map[string]any{}
	if w.Code != http.StatusOK {
		return out // the edge refused the credential: nothing is offered
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	for _, tool := range reply.Result.Tools {
		out[tool["name"].(string)] = tool
	}
	return out
}

func TestSessionCoordinationToolsAreOfferedToIssuedSessionCredentialsOnly(t *testing.T) {
	e := newAutonomyEdge(t)
	listed := toolNames(t, e.h, e.bearer)
	for _, tool := range agentTools {
		if _, ok := listed[tool.name]; !ok {
			t.Errorf("%s is not offered to an issued session", tool.name)
		}
	}
	schema := func(tool, field string) map[string]any {
		t.Helper()
		return listed[tool]["inputSchema"].(map[string]any)["properties"].(map[string]any)[field].(map[string]any)
	}
	if got := schema("olivares_session_send", "mode")["enum"]; len(got.([]any)) != 5 {
		t.Errorf("send modes = %v", got)
	}
	if got := schema("olivares_session_delegate", "isolation")["enum"]; len(got.([]any)) != 2 {
		t.Errorf("isolation = %v", got)
	}
	if got := schema("olivares_session_list", "limit")["maximum"]; got != float64(100) {
		t.Errorf("list limit maximum = %v", got)
	}
	// Not an issued session credential's edge, or no engine side: none is offered or served.
	e.h.issuedSessionOnly = false
	if _, offered := toolNames(t, e.h, e.bearer)["olivares_session_list"]; offered {
		t.Error("a session tool is offered to a credential that is not an issued session's")
	}
	e.h.issuedSessionOnly = true
	e.h.autonomy = nil
	if _, offered := toolNames(t, e.h, e.bearer)["olivares_session_list"]; offered {
		t.Error("a session tool is offered by an edge with no engine side")
	}
	if _, code := e.call(t, "olivares_session_list", map[string]any{}); code != -32602 {
		t.Errorf("a call to an unoffered tool = %d, want -32602", code)
	}
}

func TestADelegatedSessionStartsAsTheLauncherWithinItsCeiling(t *testing.T) {
	e := newAutonomyEdge(t)
	out, code := e.call(t, "olivares_session_delegate", map[string]any{
		"prompt": "write the migration", "isolation": "worktree", "base_ref": "main", "model": "m1", "effort": "high", "title": "migration",
	})
	if code != 0 || out["http_status"] != float64(http.StatusOK) {
		t.Fatalf("delegate = %v %d", out, code)
	}
	if len(e.launches) != 1 {
		t.Fatalf("launches = %d, want 1", len(e.launches))
	}
	launch := e.launches[0]
	if launch.method != http.MethodPost || launch.path != sessionsRunsPath || launch.tenant != e.session.SessionScope() {
		t.Fatalf("the start went to %s %s in %s", launch.method, launch.path, launch.tenant)
	}
	want := map[string]any{"provider_profile_ref": "ppf_parent", "workspace_ref": "ws-parent", "isolation": "native", "permission_mode": "acceptEdits",
		"worktree": true, "worktree_from": "main", "model": "m1", "effort": "high", "name": "migration"}
	for k, v := range want {
		if launch.body[k] != v {
			t.Errorf("start body %s = %v, want %v (body %v)", k, launch.body[k], v, launch.body)
		}
	}
	if len(e.module.recorded) != 1 || e.module.recorded[0] != "child-1/child" {
		t.Fatalf("lineage recorded = %v", e.module.recorded)
	}
	if e.module.released != 1 {
		t.Fatalf("the start admission was released %d times, want once", e.module.released)
	}
	if len(e.module.delivered) != 1 || e.module.delivered[0] != (fakeDelivery{"child-1", "write the migration", sessions.AgentSendQueue, false}) {
		t.Fatalf("the prompt delivery = %+v", e.module.delivered)
	}
	if body := out["body"].(map[string]any); body["relation"] != sessions.AgentRelationChild || body["delegation_depth"] != float64(1) {
		t.Fatalf("delegate answer = %v", body)
	}

	// A permission mode above the session's own is refused before anything starts.
	out, code = e.call(t, "olivares_session_delegate", map[string]any{"prompt": "x", "permission_mode": "bypassPermissions"})
	if code != 0 || out["http_status"] != float64(http.StatusForbidden) || len(e.launches) != 1 {
		t.Fatalf("an escalated permission mode = %v %d, launches %d", out, code, len(e.launches))
	}
	if e.module.released != 2 {
		t.Fatalf("a refused start kept its admission: released %d", e.module.released)
	}
	// A remote node is Business: refused in Community before the start is admitted.
	admitted := e.module.admitted
	out, code = e.call(t, "olivares_session_launch", map[string]any{"prompt": "x", "run_on": "node-1"})
	if code != 0 || out["http_status"] != float64(http.StatusForbidden) || e.module.admitted != admitted || agentRefusalEdition(out) != license.EditionBusiness {
		t.Fatalf("run_on in Community = %v %d", out, code)
	}
	e.edition = license.EditionBusiness
	if _, code := e.call(t, "olivares_session_launch", map[string]any{"prompt": "x", "run_on": "node-1"}); code != 0 || e.launches[len(e.launches)-1].body["run_on"] != "node-1" {
		t.Fatalf("run_on in Business = %d %v", code, e.launches[len(e.launches)-1].body)
	}
	// The start bounds answer as their own refusal.
	e.module.admitErr = &agentRefusal{status: http.StatusTooManyRequests, message: "too many"}
	out, _ = e.call(t, "olivares_session_delegate", map[string]any{"prompt": "x"})
	if out["http_status"] != float64(http.StatusTooManyRequests) {
		t.Fatalf("a bounded start = %v", out)
	}
	e.module.admitErr = nil
	// The start route's refusal is answered as the console's, and nothing is recorded.
	recorded := len(e.module.recorded)
	e.launch = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"the folder is not yours"}}`))
	}
	if out, _ = e.call(t, "olivares_session_delegate", map[string]any{"prompt": "x"}); out["http_status"] != float64(http.StatusForbidden) || len(e.module.recorded) != recorded {
		t.Fatalf("a refused start = %v, recorded %d", out, len(e.module.recorded)-recorded)
	}
	for _, args := range []map[string]any{
		{},
		{"prompt": "x", "isolation": "container"},
		{"prompt": "x", "base_ref": "main"},
		{"prompt": "x", "mode": "later"},
		{"prompt": "x", "timeout_ms": 3600000},
		{"prompt": "x", "unknown": true},
	} {
		if _, code := e.call(t, "olivares_session_delegate", args); code != -32602 {
			t.Errorf("delegate %v = %d, want -32602", args, code)
		}
	}
}

func TestADelegateThatWaitsAnswersTheChildsEvent(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.sessions["child-1"] = sessions.AgentSession{RunRef: "child-1", Status: "running"}
	e.events <- sessions.AgentEvent{Event: "session.turn_completed", ChildRunRef: "child-1", Status: "idle", Summary: "done"}
	out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "x", "mode": "wait", "timeout_ms": 5000})
	if code != 0 {
		t.Fatalf("delegate wait = %d", code)
	}
	body := out["body"].(map[string]any)
	if ev, _ := body["event"].(map[string]any); ev == nil || ev["summary"] != "done" || body["settled"] != true {
		t.Fatalf("delegate wait answer = %v", body)
	}
}

func TestASendResumesAStoppedSessionAsTheLauncher(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.deliveryResult = sessions.AgentDelivery{Mode: "resume", Resume: true}
	out, code := e.call(t, "olivares_session_send", map[string]any{"run_ref": "peer-1", "text": "wake up"})
	if code != 0 || out["http_status"] != float64(http.StatusOK) {
		t.Fatalf("send = %v %d", out, code)
	}
	if len(e.launches) != 1 || e.launches[0].path != sessionsRunsPath+"/peer-1/resume" {
		t.Fatalf("the resume went to %+v", e.launches)
	}
	if got := e.module.delivered[0]; got.mode != "" || got.text != "wake up" || got.ref != "peer-1" {
		t.Fatalf("delivery = %+v", got)
	}
	if _, code := e.call(t, "olivares_session_send", map[string]any{"run_ref": "peer-1", "text": "x", "mode": "shout"}); code != -32602 {
		t.Fatalf("an unknown mode = %d, want -32602", code)
	}
	if _, code := e.call(t, "olivares_session_send", map[string]any{"run_ref": "peer-1", "text": " "}); code != -32602 {
		t.Fatalf("an empty message = %d, want -32602", code)
	}
	// inbox is a work item: Engineer.
	if out, _ := e.call(t, "olivares_session_send", map[string]any{"run_ref": "peer-1", "text": "x", "mode": "inbox"}); out["http_status"] != float64(http.StatusNotFound) {
		t.Fatalf("inbox to an unknown session = %v", out)
	}
	e.module.sessions["peer-1"] = sessions.AgentSession{RunRef: "peer-1", SID: "osn_" + model.NewID().String()}
	if out, _ := e.call(t, "olivares_session_send", map[string]any{"run_ref": "peer-1", "text": "x", "mode": "inbox"}); out["http_status"] != float64(http.StatusForbidden) || agentRefusalEdition(out) != license.EditionEngineer {
		t.Fatalf("inbox in Community = %v", out)
	}
}

func TestEveryCoordinationActRunsAsTheLauncherAndAnEndedTurnRefuses(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.sessions["peer-1"] = sessions.AgentSession{RunRef: "peer-1", Status: "idle"}
	e.module.cascade = []string{"grandchild-1"}
	e.serve = func(w http.ResponseWriter, _ *http.Request) {
		// A route that echoed the bearer would leak it; the tools redact it.
		_, _ = w.Write([]byte(`{"echo":"` + e.bearer + `"}`))
	}
	calls := []struct {
		tool  string
		args  map[string]any
		route string
	}{
		{"olivares_session_read", map[string]any{"run_ref": "peer-1", "view": "messages", "before_seq": 10, "limit": 5}, "GET /v1/m/sessions/runs/peer-1/messages?cursor=10&limit=5&order=desc&role=all&text=1"},
		{"olivares_session_read", map[string]any{"run_ref": "peer-1", "view": "activity"}, "GET /v1/m/sessions/runs/peer-1/activity"},
		{"olivares_session_interrupt", map[string]any{"run_ref": "peer-1"}, "POST /v1/m/sessions/runs/peer-1/interrupt"},
		{"olivares_session_queue", map[string]any{"run_ref": "peer-1", "action": "promote_to_steer", "id": model.NewID().String()}, "POST /v1/m/sessions/runs/peer-1/queue/"},
		{"olivares_session_cancel", map[string]any{"run_ref": "peer-1"}, "POST /v1/m/sessions/runs/peer-1/stop"},
	}
	for _, c := range calls {
		before := len(e.routes)
		out, code := e.call(t, c.tool, c.args)
		if code != 0 || len(e.routes) != before+1 || !strings.HasPrefix(e.routes[before], c.route) {
			t.Fatalf("%s = %v %d via %v, want %s", c.tool, out, code, e.routes[before:], c.route)
		}
	}
	if out, _ := e.call(t, "olivares_session_cancel", map[string]any{"run_ref": "peer-1"}); out["body"].(map[string]any)["cascade_stopped"].([]any)[0] != "grandchild-1" {
		t.Fatalf("cancel cascade = %v", out)
	}
	for _, launcher := range e.module.launchers {
		if launcher.SessionRunRef != e.session.SessionRunRef || launcher.UserID != e.session.UserID {
			t.Fatalf("an act ran as %v, not as the session's launcher", launcher.UserID)
		}
	}
	for _, act := range []string{"read:peer-1", "interrupt:peer-1", "queue:peer-1", "cancel:peer-1"} {
		found := false
		for _, got := range e.module.audited {
			found = found || got == act
		}
		if !found {
			t.Errorf("%s was not sealed in the ledger: %v", act, e.module.audited)
		}
	}
	// A session does not interrupt or cancel itself.
	for _, tool := range []string{"olivares_session_interrupt", "olivares_session_cancel"} {
		if _, code := e.call(t, tool, map[string]any{"run_ref": e.session.SessionRunRef}); code != -32602 {
			t.Errorf("%s of itself = %d, want -32602", tool, code)
		}
	}
	if _, code := e.call(t, "olivares_session_queue", map[string]any{"run_ref": "peer-1", "action": "cancel", "id": "x"}); code != -32602 {
		t.Errorf("a queue act on a malformed id = %d", code)
	}
	if out, _ := e.call(t, "olivares_session_status", map[string]any{"run_ref": "someone-else"}); out["http_status"] != float64(http.StatusNotFound) {
		t.Errorf("an unreached session = %v, want the concealed 404", out)
	}
	e.begin = errors.New("the turn ended")
	if _, code := e.call(t, "olivares_session_list", map[string]any{}); code != -31001 {
		t.Fatalf("a call after the session's turn ended = %d, want -31001", code)
	}
}

func TestAWaitReturnsAtTheTimeoutWithTheSessionStillWorking(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.sessions["peer-1"] = sessions.AgentSession{RunRef: "peer-1", Status: "running"}
	start := time.Now()
	out, code := e.call(t, "olivares_session_wait", map[string]any{"run_ref": "peer-1", "timeout_ms": 50})
	if code != 0 || out["body"].(map[string]any)["timed_out"] != true || time.Since(start) > 10*time.Second {
		t.Fatalf("wait = %v %d", out, code)
	}
	e.module.sessions["peer-1"] = sessions.AgentSession{RunRef: "peer-1", Status: "stopped"}
	if out, _ := e.call(t, "olivares_session_wait", map[string]any{"run_ref": "peer-1"}); out["body"].(map[string]any)["settled"] != true {
		t.Fatalf("a wait on a stopped session = %v", out)
	}
}

func TestAPeerSendWakesOnlyWhereThePeerToolIsOffered(t *testing.T) {
	e := newAutonomyEdge(t)
	peer := "osn_" + model.NewID().String()
	args := map[string]any{"to_sid": peer, "title": "Review", "brief_md": "please review", "idempotency_key": "k1", "mode": "auto"}
	// Without the work write the peer tool is not offered, and its wake is not served.
	if _, code := e.call(t, "olivares_peer_send", args); code != -32602 {
		t.Fatalf("a wake on an unoffered peer tool = %d, want -32602", code)
	}
	if len(e.module.delivered) != 0 {
		t.Fatal("a wake was delivered for a tool this credential is not offered")
	}
	e.h.admits = func(context.Context, auth.Request) bool { return true }
	e.h.work = func(w http.ResponseWriter, _ *http.Request, _ auth.Principal, _ model.TenantID) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"` + model.NewID().String() + `"}`))
	}
	out, code := e.call(t, "olivares_peer_send", args)
	if code != 0 || out["http_status"] != float64(http.StatusOK) || len(e.module.delivered) != 1 || e.module.delivered[0].ref != peer || e.module.delivered[0].mode != "auto" {
		t.Fatalf("peer send wake = %v %d %+v", out, code, e.module.delivered)
	}
	// inbox, the default, leaves the work item only, as before.
	args["mode"] = "inbox"
	if _, code := e.call(t, "olivares_peer_send", args); code != 0 || len(e.module.delivered) != 1 {
		t.Fatalf("an inbox peer send woke the peer: %d %+v", code, e.module.delivered)
	}
	// An edge that does not serve the wake says so rather than leaving the item silently.
	e.h.autonomy, e.h.configurer = nil, nil
	args["mode"] = "steer"
	if _, code := e.call(t, "olivares_peer_send", args); code != -32602 {
		t.Fatalf("a wake on an edge without the session tools = %d, want -32602", code)
	}
}

func TestTheSessionToolsEditionsAreOneConstantEach(t *testing.T) {
	if OwnSessionMCPMinEdition != license.EditionCommunity || TeamSessionMCPMinEdition != license.EditionEngineer || CrossUserSessionMCPMinEdition != license.EditionBusiness {
		t.Fatal("the session tools' editions moved without EDITIONS.md")
	}
	if permissionRank("plan") >= permissionRank("default") || permissionRank("default") >= permissionRank("bypassPermissions") || permissionRank("root") != -1 {
		t.Fatal("permission modes are not ranked least permissive first")
	}
}

// TestBootstrapSuperadminSessionCanDelegateLaunchAndAutoResume is the P0-2 regression
// test: the first user created via POST /v1/setup has Superadmin=true and RoleOwner in
// the default org tenant; sessions launched by that user must be able to invoke
// olivares_session_delegate, olivares_session_launch, and olivares_session_send
// (auto-resuming a stopped session) through api.Server.ServeSessionLaunch without 401.
func TestBootstrapSuperadminSessionCanDelegateLaunchAndAutoResume(t *testing.T) {
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.sessionsMod.SessionMCP = nil
	sessions.WithRunner(approvalProjectionRunner{})(eng.sessionsMod)
	eng.sessionsMod.UseExecutionEnvironmentRef("superadmin-autonomy-test")

	var mu sync.Mutex
	mintedBearers := map[string]string{}
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		tok, merr := eng.sessionHooks.mint(ctx, tenant, intent)
		if merr == nil {
			mu.Lock()
			mintedBearers[intent.RunRef] = tok
			mu.Unlock()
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
	code, setup, raw := console("", "", "POST", "/v1/setup", map[string]any{
		"token": setupToken, "email": "solo-owner@olivares.ai", "password": "fixture-password-2026!", "organization": "Solo Owner Org",
	})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	org, _ := setup["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	tenant, err := model.ParseTenantID(tenantID)
	if err != nil {
		t.Fatal(err)
	}
	code, login, raw := console("", "", "POST", "/v1/auth/login", map[string]any{
		"email": "solo-owner@olivares.ai", "password": "fixture-password-2026!",
	})
	ownerToken, _ := login["token"].(string)
	if code != http.StatusOK || ownerToken == "" {
		t.Fatalf("login = %d %s", code, raw)
	}
	ownerPrincipal, err := eng.authr.Authenticate(t.Context(), ownerToken)
	if err != nil || !ownerPrincipal.Superadmin {
		t.Fatalf("expected /v1/setup owner to carry Superadmin=true: p=%+v err=%v", ownerPrincipal, err)
	}

	code, prof, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("profile = %d %s", code, raw)
	}
	profileRef, _ := prof["profile_ref"].(string)
	shareProfile(t, eng.store, tenant, profileRef)

	code, folder, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/workspaces", map[string]any{
		"name": "Solo Folder", "root_path": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", code, raw)
	}
	folderRef, _ := folder["workspace_ref"].(string)

	launchRun := func() string {
		t.Helper()
		c, body, r := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs", map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
			"provider_profile_ref": profileRef, "workspace_ref": folderRef,
		})
		if c != http.StatusCreated {
			t.Fatalf("launch run = %d %s", c, r)
		}
		ref, _ := body["run_ref"].(string)
		t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+ref+"/stop", nil) })
		return ref
	}

	parentRun := launchRun()
	stoppedTarget := launchRun()
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+stoppedTarget+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop target = %d %s", code, raw)
	}

	mu.Lock()
	parentBearer := mintedBearers[parentRun]
	mu.Unlock()
	if parentBearer == "" {
		t.Fatalf("no bearer minted for parent run %s", parentRun)
	}

	h := &sessionMCPHandler{
		authr:             eng.sessionHooks,
		issuedSessionOnly: true,
		admits:            eng.admits(),
		configurer:        eng,
	}
	callTool := func(name string, args any) (int, map[string]any) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(payload)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+parentBearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", name, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		if out["error"] != nil {
			t.Fatalf("%s JSON-RPC error: %v", name, out["error"])
		}
		sc, _ := out["result"].(map[string]any)["structuredContent"].(map[string]any)
		st, _ := sc["http_status"].(float64)
		body, _ := sc["body"].(map[string]any)
		return int(st), body
	}

	// 1. olivares_session_delegate
	status, delBody := callTool("olivares_session_delegate", map[string]any{
		"prompt": "Audit child task", "account": profileRef, "workspace": folderRef,
	})
	if status < 200 || status >= 300 {
		t.Fatalf("olivares_session_delegate as bootstrap superadmin = %d %v (must not be 401)", status, delBody)
	}
	if childRef, _ := delBody["run_ref"].(string); childRef != "" {
		t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+childRef+"/stop", nil) })
	}

	// 2. olivares_session_launch
	status, launchBody := callTool("olivares_session_launch", map[string]any{
		"prompt": "Launch independent task", "account": profileRef, "workspace": folderRef,
	})
	if status < 200 || status >= 300 {
		t.Fatalf("olivares_session_launch as bootstrap superadmin = %d %v (must not be 401)", status, launchBody)
	}
	if launchedRef, _ := launchBody["run_ref"].(string); launchedRef != "" {
		t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+launchedRef+"/stop", nil) })
	}

	// 3. olivares_session_send targeting a stopped session (auto-resume via ServeSessionLaunch)
	status, sendBody := callTool("olivares_session_send", map[string]any{
		"run_ref": stoppedTarget, "text": "Wake up and continue",
	})
	if status < 200 || status >= 300 {
		t.Fatalf("olivares_session_send (auto-resume) as bootstrap superadmin = %d %v (must not be 401)", status, sendBody)
	}
}
