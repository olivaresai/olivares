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
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	messagesResult any
	messagesErr    error
	messagesCalls  int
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

func (f *fakeAgentModule) AgentMessages(_ context.Context, _ model.TenantID, _, launcher auth.Principal, _ string, _, _, _ int) (any, error) {
	f.note(launcher)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messagesCalls++
	if f.messagesErr != nil {
		return nil, f.messagesErr
	}
	if f.messagesResult != nil {
		return f.messagesResult, nil
	}
	return nil, &agentRefusal{status: http.StatusUnprocessableEntity, message: "not supported"}
}

func (f *fakeAgentModule) AgentRecipient(_ context.Context, _ model.TenantID, _, launcher auth.Principal, ref string) (string, string, error) {
	f.note(launcher)
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		return s.RunRef, s.SID, nil
	}
	return "", "", &agentRefusal{status: http.StatusNotFound, message: "session not found"}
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
	// pinned is the template revision the launch request holds the start to
	// (sessions.AgentStartTemplateVersion), 0 for none.
	pinned int64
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
			if id, ok := call.body["template_id"].(string); ok {
				call.pinned = sessions.AgentStartTemplateVersion(r.Context(), id)
			}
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

// heldTemplateErr is the server's refusal to carry a calling session's template
// (sessions.AgentStartGrant.TemplateHeld).
type heldTemplateErr struct{}

func (heldTemplateErr) Error() string {
	return "the session template changed since this session started"
}
func (heldTemplateErr) HTTPStatusCode() int { return http.StatusConflict }

// A session running under edits and commands (dontAsk with the template's allowlist)
// starts its children under the same template. Before, the child was asked for as bare
// dontAsk: wider than its parent, and held for a person's approval as a critical launch.
// A narrower mode the agent names starts without the template: a resume re-applies a
// template's own mode, which would take the child back to the wider one.
func startedSessionKeepsTheCallingSessionsTemplate(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.grant.PermissionMode, e.module.grant.TemplateID = "dontAsk", "edits-and-commands"
	for _, tool := range []string{"olivares_session_delegate", "olivares_session_launch"} {
		if out, code := e.call(t, tool, map[string]any{"prompt": "run the tests"}); code != 0 || out["http_status"] != float64(http.StatusOK) {
			t.Fatalf("%s = %v %d", tool, out, code)
		}
		body := e.launches[len(e.launches)-1].body
		if body["template_id"] != "edits-and-commands" || body["permission_mode"] != "dontAsk" {
			t.Fatalf("%s start body = %v, want the calling session's template with its mode", tool, body)
		}
	}
	if out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "plan it", "permission_mode": "plan"}); code != 0 || out["http_status"] != float64(http.StatusOK) {
		t.Fatalf("a narrower start = %v %d", out, code)
	}
	if body := e.launches[len(e.launches)-1].body; body["permission_mode"] != "plan" || body["template_id"] != nil {
		t.Fatalf("a narrower start body = %v, want plan without the template", body)
	}
	if out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "same", "permission_mode": "dontAsk"}); code != 0 || out["http_status"] != float64(http.StatusOK) {
		t.Fatalf("a start naming the same mode = %v %d", out, code)
	}
	if body := e.launches[len(e.launches)-1].body; body["template_id"] != "edits-and-commands" {
		t.Fatalf("a start naming the calling session's own mode = %v, want its template too", body)
	}
	if pinned := e.launches[len(e.launches)-1].pinned; pinned != 0 {
		t.Fatalf("the built-in rules are pinned to revision %d, want none: they have no revisions", pinned)
	}

	// A stored template is carried at the revision the calling session runs under: the
	// launch request holds the start to it, so an edit made since is refused (409), never
	// applied to the started session.
	e.module.grant.PermissionMode, e.module.grant.TemplateID, e.module.grant.TemplateVersion = "default", "tpl-review", 3
	if out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "review it"}); code != 0 || out["http_status"] != float64(http.StatusOK) {
		t.Fatalf("a start under a stored template = %v %d", out, code)
	}
	if last := e.launches[len(e.launches)-1]; last.body["template_id"] != "tpl-review" || last.body["permission_mode"] != "default" || last.pinned != 3 {
		t.Fatalf("a start under a stored template = %v pinned %d, want tpl-review at revision 3 with default", last.body, last.pinned)
	}

	// A template the server will not carry (edited since the calling session started, or
	// wider than its mode) refuses a start in the same mode, before any launch; a narrower
	// start goes on without it.
	e.module.grant.TemplateID, e.module.grant.TemplateVersion, e.module.grant.TemplateHeld = "", 0, heldTemplateErr{}
	before := len(e.launches)
	if out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "review it"}); code != 0 || out["http_status"] != float64(http.StatusConflict) {
		t.Fatalf("a start under a held template = %v %d, want 409", out, code)
	}
	if len(e.launches) != before {
		t.Fatalf("a start under a held template launched %v", e.launches[before:])
	}
	if out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "plan it", "permission_mode": "plan"}); code != 0 || out["http_status"] != float64(http.StatusOK) {
		t.Fatalf("a narrower start beside a held template = %v %d", out, code)
	}
	if body := e.launches[len(e.launches)-1].body; body["permission_mode"] != "plan" || body["template_id"] != nil {
		t.Fatalf("a narrower start beside a held template = %v, want plan without a template", body)
	}
}

// The tools bound a start by the server's own order of the permission modes
// (sessions.PermissionRank): plan, default, acceptEdits, dontAsk, auto, bypassPermissions.
// They used to rank dontAsk second: a session under edits and commands was refused a
// narrower supervised or edits-only session, and a supervised or edits-only session passed
// the ceiling for dontAsk. The capabilities offer exactly the modes a start takes.
func startsAreBoundedByTheServersModeOrder(t *testing.T) {
	cases := []struct {
		parent, child string
		want          int
	}{
		{"dontAsk", "plan", http.StatusOK},
		{"dontAsk", "default", http.StatusOK},
		{"dontAsk", "acceptEdits", http.StatusOK},
		{"dontAsk", "auto", http.StatusForbidden},
		{"dontAsk", "bypassPermissions", http.StatusForbidden},
		{"acceptEdits", "default", http.StatusOK},
		{"default", "dontAsk", http.StatusForbidden},
		{"default", "auto", http.StatusForbidden},
		{"default", "bypassPermissions", http.StatusForbidden},
		{"acceptEdits", "dontAsk", http.StatusForbidden},
		{"acceptEdits", "auto", http.StatusForbidden},
		{"acceptEdits", "bypassPermissions", http.StatusForbidden},
	}
	for _, c := range cases {
		e := newAutonomyEdge(t)
		e.module.grant.PermissionMode = c.parent
		out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "x", "permission_mode": c.child})
		if code != 0 || out["http_status"] != float64(c.want) {
			t.Errorf("a %s session starting a %s one = %v %d, want %d", c.parent, c.child, out, code, c.want)
			continue
		}
		switch {
		case c.want == http.StatusOK && (len(e.launches) != 1 || e.launches[0].body["permission_mode"] != c.child):
			t.Errorf("a %s session starting a %s one sent %v", c.parent, c.child, e.launches)
		case c.want == http.StatusForbidden && len(e.launches) != 0:
			t.Errorf("a refused %s start from a %s session still started: %v", c.child, c.parent, e.launches)
		}
	}
	// A stored mode that is not exactly one of the modes (a row with none, a padded, miscased
	// or unknown one) starts read-only sessions only, and the refusal says why. It used to
	// bound nothing: such a session started acceptEdits and Full sessions.
	for _, parent := range []string{"", " plan ", "PLAN", "unknown"} {
		for _, child := range []string{"default", "acceptEdits", "dontAsk", "auto", "bypassPermissions"} {
			for _, tool := range []string{"olivares_session_delegate", "olivares_session_launch"} {
				e := newAutonomyEdge(t)
				e.module.grant.PermissionMode = parent
				out, code := e.call(t, tool, map[string]any{"prompt": "x", "permission_mode": child})
				if code != 0 || out["http_status"] != float64(http.StatusForbidden) || len(e.launches) != 0 || !strings.Contains(fmt.Sprint(out["body"]), "read only (plan)") {
					t.Errorf("%s from a session stored %q asking %s = %v %d, launched %d; want 403 saying why", tool, parent, child, out, code, len(e.launches))
				}
			}
		}
		e := newAutonomyEdge(t)
		e.module.grant.PermissionMode = parent
		out, code := e.call(t, "olivares_session_delegate", map[string]any{"prompt": "x"})
		if code != 0 || out["http_status"] != float64(http.StatusOK) || len(e.launches) != 1 || e.launches[0].body["permission_mode"] != "plan" {
			t.Errorf("a start naming no mode from a session stored %q = %v %d %v; want plan", parent, out, code, e.launches)
		}
	}
	offered := map[string][]any{
		"plan":        {"plan"},
		"default":     {"plan", "default"},
		"acceptEdits": {"plan", "default", "acceptEdits"},
		"dontAsk":     {"plan", "default", "acceptEdits", "dontAsk"},
		"":            {"plan"},
		" plan ":      {"plan"},
		"PLAN":        {"plan"},
		"unknown":     {"plan"},
	}
	for parent, want := range offered {
		e := newAutonomyEdge(t)
		e.module.grant.PermissionMode = parent
		out, code := e.call(t, "olivares_session_capabilities", map[string]any{})
		body, _ := out["body"].(map[string]any)
		if code != 0 || body == nil || !reflect.DeepEqual(body["permission_modes"], want) {
			t.Errorf("a %s session is offered %v (%v %d), want %v", parent, body["permission_modes"], out, code, want)
		}
	}
}

func TestADelegatedSessionStartsAsTheLauncherWithinItsCeiling(t *testing.T) {
	t.Run("it keeps the calling session's template", startedSessionKeepsTheCallingSessionsTemplate)
	t.Run("it bounds a start by the server's order of the modes", startsAreBoundedByTheServersModeOrder)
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
	// A run_ref no session has (empty, or longer than any of them) never reaches the module.
	for _, ref := range []string{"", " ", strings.Repeat("a", 129), strings.Repeat("a", 512<<10)} {
		for _, mode := range []string{"", sessions.AgentSendQueue, sessions.AgentSendSteer, sessions.AgentSendRestart} {
			if _, code := e.call(t, "olivares_session_send", map[string]any{"run_ref": ref, "text": "x", "mode": mode}); code != -32602 {
				t.Fatalf("a send (%q) to a run_ref of %d bytes = %d, want -32602", mode, len(ref), code)
			}
		}
	}
	if len(e.module.delivered) != 1 {
		t.Fatalf("deliveries = %+v, want only the first", e.module.delivered)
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
		t.Fatal("the session tools' editions moved: own sessions are Community, a team's Engineer, another person's Business")
	}
	// The tools offer the server's one list of modes, in its order.
	if !reflect.DeepEqual(agentPermissionModes, sessions.PermissionModes()) || !reflect.DeepEqual(agentStartEnums["permission_mode"], sessions.PermissionModes()) {
		t.Fatalf("the tools' modes %v are not the server's %v", agentPermissionModes, sessions.PermissionModes())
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
	launchedRef, _ := launchBody["run_ref"].(string)
	if launchedRef == "" {
		if runObj, ok := launchBody["run"].(map[string]any); ok {
			launchedRef, _ = runObj["run_ref"].(string)
		}
	}
	if launchedRef == "" {
		t.Fatalf("launched run_ref empty: %v", launchBody)
	}
	t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+launchedRef+"/stop", nil) })

	// 3. olivares_session_send targeting a stopped session started by parentRun (auto-resume via ServeSessionLaunch)
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+launchedRef+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop launched target = %d %s", code, raw)
	}
	status, sendBody := callTool("olivares_session_send", map[string]any{
		"run_ref": launchedRef, "text": "Wake up and continue",
	})
	if status < 200 || status >= 300 {
		t.Fatalf("olivares_session_send (auto-resume) as bootstrap superadmin = %d %v (must not be 401)", status, sendBody)
	}

	// 4. olivares_session_interrupt records the calling agent session as actor (not user)
	// and emits a turn_interrupted olivares_notice frame so the console does not say
	// "Interrupted by you".
	t.Run("interrupt_records_agent_actor_and_notice", func(t *testing.T) {
		sessions.WithRunner(interruptAckRunner{})(eng.sessionsMod)
		targetStatus, targetBody := callTool("olivares_session_launch", map[string]any{
			"prompt": "Work to interrupt", "account": profileRef, "workspace": folderRef,
		})
		if targetStatus < 200 || targetStatus >= 300 {
			t.Fatalf("launch interrupt target = %d %v", targetStatus, targetBody)
		}
		targetRef, _ := targetBody["run_ref"].(string)
		if targetRef == "" {
			if runObj, ok := targetBody["run"].(map[string]any); ok {
				targetRef, _ = runObj["run_ref"].(string)
			}
		}
		if targetRef == "" {
			t.Fatalf("target run_ref empty: %v", targetBody)
		}
		t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+targetRef+"/stop", nil) })

		intStatus, intBody := callTool("olivares_session_interrupt", map[string]any{
			"run_ref": targetRef,
		})
		if intStatus != http.StatusOK {
			t.Fatalf("olivares_session_interrupt = %d %v, want 200", intStatus, intBody)
		}

		evCode, evBody, evRaw := console(ownerToken, tenantID, "GET", "/v1/m/sessions/runs/"+targetRef+"/events", nil)
		if evCode != http.StatusOK {
			t.Fatalf("GET events = %d %s", evCode, evRaw)
		}
		items, _ := evBody["items"].([]any)
		foundInterrupted := false
		for _, raw := range items {
			ev, _ := raw.(map[string]any)
			if ev["event"] == "interrupted" {
				foundInterrupted = true
				if ev["actor_kind"] != model.ActorAgent {
					t.Errorf("interrupted event actor_kind = %v, want %q (actor=%v)", ev["actor_kind"], model.ActorAgent, ev["actor"])
				}
				if actor, _ := ev["actor"].(string); !strings.HasPrefix(actor, "session:") {
					t.Errorf("interrupted event actor = %q, want session:<id>", actor)
				}
			}
		}
		if !foundInterrupted {
			t.Fatalf("no interrupted event found in %s", evRaw)
		}

		// Attach stream carries the turn_interrupted olivares_notice with actor_kind=agent.
		attCtx, attCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer attCancel()
		req := httptest.NewRequest(http.MethodGet, "/v1/m/sessions/runs/"+targetRef+"/attach", nil).WithContext(attCtx)
		req.Header.Set("Authorization", "Bearer "+ownerToken)
		req.Header.Set("X-Olivares-Tenant", tenantID)
		rec := httptest.NewRecorder()
		eng.api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET attach = %d %s", rec.Code, rec.Body.String())
		}
		attachBody := rec.Body.String()
		foundNotice := false
		for _, rawLine := range strings.Split(attachBody, "\n") {
			if !strings.HasPrefix(rawLine, "data: ") {
				continue
			}
			var frame struct {
				Line string `json:"line"`
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(rawLine, "data: ")), &frame) != nil {
				continue
			}
			var notice struct {
				Type      string `json:"type"`
				Code      string `json:"code"`
				ActorKind string `json:"actor_kind"`
				Actor     string `json:"actor"`
				Message   string `json:"message"`
			}
			if json.Unmarshal([]byte(frame.Line), &notice) == nil &&
				notice.Type == "olivares_notice" &&
				notice.Code == "turn_interrupted" &&
				notice.ActorKind == model.ActorAgent &&
				strings.HasPrefix(notice.Actor, "session:") &&
				notice.Message == "Turn interrupted by another session." {
				foundNotice = true
				break
			}
		}
		if !foundNotice {
			t.Errorf("attach stream missing turn_interrupted agent notice: %s", attachBody)
		}
	})
}

type interruptAckProcess struct {
	output chan sessions.OutputFrame
	done   chan struct{}
	once   sync.Once
}

func (p *interruptAckProcess) Send(_ context.Context, data []byte) error {
	var req struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &req) == nil && req.Type == "control_request" && req.RequestID != "" {
		resp, _ := json.Marshal(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": req.RequestID,
			},
		})
		select {
		case p.output <- sessions.OutputFrame{Stream: "stdout", Data: resp}:
		case <-p.done:
		}
	}
	return nil
}
func (p *interruptAckProcess) Output() <-chan sessions.OutputFrame { return p.output }
func (p *interruptAckProcess) Wait() (int, error)                  { <-p.done; return 0, nil }
func (p *interruptAckProcess) Stop(context.Context) error {
	p.once.Do(func() { close(p.done); close(p.output) })
	return nil
}
func (p *interruptAckProcess) PID() int { return 0 }

type interruptAckRunner struct{}

func (interruptAckRunner) Launch(context.Context, sessions.LaunchSpec) (sessions.Process, error) {
	p := &interruptAckProcess{output: make(chan sessions.OutputFrame, 8), done: make(chan struct{})}
	p.output <- sessions.OutputFrame{Stream: "stdout", Data: []byte(`{"type":"system","subtype":"init","session_id":"interrupt-ack-sid"}`)}
	return p, nil
}

func TestSessionReadMessagesFallsBackToACPOnlyOn422(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.sessions["child-oc"] = sessions.AgentSession{RunRef: "child-oc", Tool: "opencode", Status: "idle"}
	e.module.messagesResult = map[string]any{
		"driver": "opencode", "transcript": "read", "total": 1,
		"items": []map[string]any{{"id": 1, "role": "assistant", "text": "OPENCODE_OK"}},
	}

	// On 422 (ACP tool without native transcript reader), olivares_session_read falls back to AgentMessages.
	e.serve = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"code":"module_error","message":"activity is read from Claude Code or Codex native records"}}`))
	}
	sc, rpcErr := e.call(t, "olivares_session_read", map[string]any{"run_ref": "child-oc", "view": "messages", "limit": 10})
	if rpcErr != 0 || sc["http_status"] != float64(http.StatusOK) {
		t.Fatalf("422 fallback = status %v rpc %d body %v, want 200", sc["http_status"], rpcErr, sc)
	}
	if body, _ := sc["body"].(map[string]any); body["driver"] != "opencode" {
		t.Fatalf("422 fallback body = %v, want opencode messages", body)
	}
	if e.module.messagesCalls != 1 {
		t.Fatalf("AgentMessages calls = %d, want 1", e.module.messagesCalls)
	}

	// On 403/409 (authorization or secret-bearing refusal), olivares_session_read must NOT fall back.
	for _, code := range []int{http.StatusForbidden, http.StatusConflict} {
		e.serve = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":{"code":"refused","message":"refused"}}`))
		}
		sc, rpcErr = e.call(t, "olivares_session_read", map[string]any{"run_ref": "child-oc", "view": "messages"})
		if rpcErr != 0 || sc["http_status"] != float64(code) {
			t.Fatalf("status %d must pass through unchanged, got %v (rpc %d)", code, sc["http_status"], rpcErr)
		}
	}
	if e.module.messagesCalls != 1 {
		t.Fatalf("AgentMessages must not be called on 403/409: calls = %d, want 1", e.module.messagesCalls)
	}
}

func TestSessionReadMessagesFallbackScrubsBearerCapsSizeAndRelaysRefusals(t *testing.T) {
	e := newAutonomyEdge(t)
	e.module.sessions["child-oc"] = sessions.AgentSession{RunRef: "child-oc", Tool: "opencode", Status: "idle"}
	e.serve = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"code":"module_error","message":"activity is read from Claude Code or Codex native records"}}`))
	}

	// 1. N1: fallback scrubs the calling session's own bearer token just like routed responses.
	e.module.messagesResult = map[string]any{
		"driver": "opencode", "transcript": "read", "total": 1,
		"items": []map[string]any{{"id": 1, "role": "assistant", "text": "echo " + e.bearer + " ok"}},
	}
	sc, rpcErr := e.call(t, "olivares_session_read", map[string]any{"run_ref": "child-oc", "view": "messages"})
	if rpcErr != 0 || sc["http_status"] != float64(http.StatusOK) {
		t.Fatalf("bearer scrub fallback = %v (rpc %d), want 200", sc, rpcErr)
	}
	body, _ := sc["body"].(map[string]any)
	items, _ := body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["text"] != "echo [redacted] ok" {
		t.Fatalf("fallback items = %v, want bearer replaced with [redacted]", items)
	}

	// 2. N1: fallback enforces the 1 MiB response cap (502 response_too_large).
	e.module.messagesResult = map[string]any{
		"driver": "opencode", "transcript": "read", "total": 1,
		"items": []map[string]any{{"id": 1, "role": "assistant", "text": strings.Repeat("x", (1<<20)+1024)}},
	}
	sc, rpcErr = e.call(t, "olivares_session_read", map[string]any{"run_ref": "child-oc", "view": "messages"})
	if rpcErr != 0 || sc["http_status"] != float64(http.StatusBadGateway) {
		t.Fatalf("oversized fallback = %v (rpc %d), want 502", sc, rpcErr)
	}
	if body, _ = sc["body"].(map[string]any); body["code"] != "response_too_large" {
		t.Fatalf("oversized fallback body = %v, want response_too_large", body)
	}

	// 3. N4: typed refusals from AgentMessages (e.g. 409 secret-bearing) are surfaced, not masked behind 422.
	e.module.messagesResult = nil
	e.module.messagesErr = &agentRefusal{status: http.StatusConflict, message: "this session was given secrets that agents use"}
	sc, rpcErr = e.call(t, "olivares_session_read", map[string]any{"run_ref": "child-oc", "view": "messages"})
	if rpcErr != 0 || sc["http_status"] != float64(http.StatusConflict) {
		t.Fatalf("409 refusal relay = %v (rpc %d), want 409", sc, rpcErr)
	}
	if body, _ = sc["body"].(map[string]any); !strings.Contains(fmt.Sprint(body["error"]), "secrets") {
		t.Fatalf("409 refusal body = %v, want secret-bearing message", body)
	}

	// 4. N4: a 422 from AgentMessages still falls through to the route's original 422 response.
	e.module.messagesErr = &agentRefusal{status: http.StatusUnprocessableEntity, message: "unsupported"}
	sc, rpcErr = e.call(t, "olivares_session_read", map[string]any{"run_ref": "child-oc", "view": "messages"})
	if rpcErr != 0 || sc["http_status"] != float64(http.StatusUnprocessableEntity) {
		t.Fatalf("422 pass-through = %v (rpc %d), want 422", sc, rpcErr)
	}
}
