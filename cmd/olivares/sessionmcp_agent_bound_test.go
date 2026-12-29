// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/olivaresai/olivares/core/store"
	orchestrationschema "github.com/olivaresai/olivares/modules/schema/orchestration"
	"github.com/olivaresai/olivares/modules/sessions"
)

// agentBoundRig is one engine booted as the product boots, with its first person, an account, a
// folder, and the session tools as a session's own credential reaches them. t is the test its
// helpers fail: a subtest takes the rig as its own with in.
type agentBoundRig struct {
	t               *testing.T
	eng             *engine
	h               *sessionMCPHandler
	owner, tenantID string
	tenant          model.TenantID
	profile, folder string
	mu              *sync.Mutex
	bearers         map[string]string
}

// in is the rig with t as the test its helpers fail, the same engine and credentials.
func (r *agentBoundRig) in(t *testing.T) *agentBoundRig {
	c := *r
	c.t = t
	return &c
}

func newAgentBoundRig(t *testing.T) *agentBoundRig {
	t.Helper()
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.sessionsMod.SessionMCP = nil
	sessions.WithRunner(approvalProjectionRunner{})(eng.sessionsMod)
	eng.sessionsMod.UseExecutionEnvironmentRef("agent-bound-test")
	// Schedules are Olivares AI Engineer's (K3); the rest is Community's.
	saved := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return license.EditionEngineer }
	t.Cleanup(func() { thisEdition.grantEdition = saved })

	r := &agentBoundRig{t: t, eng: eng, mu: &sync.Mutex{}, bearers: map[string]string{}}
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		tok, merr := eng.sessionHooks.mint(ctx, tenant, intent)
		if merr == nil {
			r.mu.Lock()
			r.bearers[intent.RunRef] = tok
			r.mu.Unlock()
		}
		return sessions.LaunchDecision{Allowed: merr == nil}, merr
	}))(eng.sessionsMod)

	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, setup, raw := r.console("", "", http.MethodPost, "/v1/setup", map[string]any{
		"token": setupToken, "email": "bound-owner@olivares.ai", "password": "fixture-password-2026!", "organization": "Bound Org",
	})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	org, _ := setup["organization"].(map[string]any)
	r.tenantID, _ = org["tenant_id"].(string)
	if r.tenant, err = model.ParseTenantID(r.tenantID); err != nil {
		t.Fatal(err)
	}
	code, login, raw := r.console("", "", http.MethodPost, "/v1/auth/login", map[string]any{"email": "bound-owner@olivares.ai", "password": "fixture-password-2026!"})
	if r.owner, _ = login["token"].(string); code != http.StatusOK || r.owner == "" {
		t.Fatalf("login = %d %s", code, raw)
	}
	code, prof, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("profile = %d %s", code, raw)
	}
	r.profile, _ = prof["profile_ref"].(string)
	shareProfile(t, eng.store, r.tenant, r.profile)
	code, folder, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/workspaces", map[string]any{"name": "Bound Folder", "root_path": t.TempDir()})
	if code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", code, raw)
	}
	r.folder, _ = folder["workspace_ref"].(string)
	r.h = &sessionMCPHandler{authr: eng.sessionHooks, issuedSessionOnly: true, admits: eng.admits(), configurer: eng}
	return r
}

func (r *agentBoundRig) console(token, tenant, method, path string, body any) (int, map[string]any, string) {
	r.t.Helper()
	code, out, raw := doDemoViewJSON(r.t, r.eng.api.Handler(), method, path, token, tenant, body)
	return code, out, string(raw)
}

// launch starts a session as the person, in mode.
func (r *agentBoundRig) launch(mode string) string {
	r.t.Helper()
	code, body, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": mode, "isolation": "native", "provider_profile_ref": r.profile, "workspace_ref": r.folder,
	})
	if code != http.StatusCreated {
		r.t.Fatalf("launch %s = %d %s", mode, code, raw)
	}
	ref, _ := body["run_ref"].(string)
	r.t.Cleanup(func() { r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", nil) })
	return ref
}

func (r *agentBoundRig) stop(ref string) {
	r.t.Helper()
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", nil); code != http.StatusOK {
		r.t.Fatalf("stop %s = %d %s", ref, code, raw)
	}
}

func (r *agentBoundRig) bearer(ref string) string {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bearers[ref] == "" {
		r.t.Fatalf("no session credential was minted for %s", ref)
	}
	return r.bearers[ref]
}

// run reads a session as the person.
func (r *agentBoundRig) run(ref string) map[string]any {
	r.t.Helper()
	code, body, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/sessions/runs/"+ref, nil)
	if code != http.StatusOK {
		r.t.Fatalf("read %s = %d %s", ref, code, raw)
	}
	return body
}

// runs counts the sessions the person sees.
func (r *agentBoundRig) runs() int {
	r.t.Helper()
	code, body, raw := r.console(r.owner, r.tenantID, http.MethodGet, "/v1/m/sessions/runs?limit=100", nil)
	if code != http.StatusOK {
		r.t.Fatalf("list runs = %d %s", code, raw)
	}
	items, _ := body["items"].([]any)
	return len(items)
}

// setRun writes columns of a session's stored row, as an older release or another edition left it.
func (r *agentBoundRig) setRun(ref string, columns model.Record) {
	r.t.Helper()
	ctx := context.Background()
	if err := r.eng.store.Mutate(ctx, r.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: "run_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil || len(rows) != 1 {
			return store.ErrNotFound
		}
		for k, v := range columns {
			rows[0][k] = v
		}
		_, err = repo.Update(ctx, rows[0])
		return err
	}); err != nil {
		r.t.Fatalf("set %v on %s: %v", columns, ref, err)
	}
}

// storedSchedule is a schedule as its session tool answers it, read from the store, whoever
// made it: a session reads only its own without asking.
func storedSchedule(t *testing.T, eng *engine, tenant model.TenantID, id string) map[string]any {
	t.Helper()
	var out map[string]any
	err := eng.store.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.SessionScheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(context.Background(), model.ID(id))
		if err != nil {
			return err
		}
		raw, err := json.Marshal(sessionScheduleFromRecord(rec).dto())
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, &out)
	})
	if err != nil {
		t.Fatalf("read schedule %s: %v", id, err)
	}
	return out
}

// dropSchedule removes a schedule from the store, whoever made it; one already gone is fine.
func dropSchedule(t *testing.T, eng *engine, tenant model.TenantID, id string) {
	t.Helper()
	err := eng.store.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.SessionScheduleKind)
		if err != nil {
			return err
		}
		return repo.Delete(context.Background(), model.ID(id))
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		t.Errorf("remove schedule %s: %v", id, err)
	}
}

// call calls a session tool with a session's credential: the HTTP status the tool answers, its
// body, and the raw answer.
func (r *agentBoundRig) call(h *sessionMCPHandler, bearer, name string, args any) (int, map[string]any, string) {
	r.t.Helper()
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	req := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(payload)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		r.t.Fatalf("%s HTTP %d: %s", name, w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		r.t.Fatalf("decode %s: %v", name, err)
	}
	if out["error"] != nil {
		r.t.Fatalf("%s JSON-RPC error: %v", name, out["error"])
	}
	content, _ := out["result"].(map[string]any)["structuredContent"].(map[string]any)
	status, _ := content["http_status"].(float64)
	body, _ := content["body"].(map[string]any)
	raw, _ := json.Marshal(content)
	return int(status), body, string(raw)
}

// start asks for a session with delegate or launch, and stops what it started.
func (r *agentBoundRig) start(bearer, tool string, terms map[string]any) (int, string, string) {
	r.t.Helper()
	args := map[string]any{"prompt": "read the folder", "account": r.profile, "workspace": r.folder}
	for k, v := range terms {
		args[k] = v
	}
	status, body, raw := r.call(r.h, bearer, tool, args)
	child := startedRef(body)
	if child != "" {
		r.stop(child)
	}
	return status, child, raw
}

// startedRef is the run_ref of the session a delegate or launch answer started.
func startedRef(body map[string]any) string {
	run, _ := body["run"].(map[string]any)
	ref, _ := run["run_ref"].(string)
	return ref
}

// Every way a session starts or resumes a session (the two review tables of paths, one subtest a
// row) holds the started or resumed session to what the asking session holds at that moment, on
// the engine as it boots: a mode at most its own, read only when its stored mode is none of the
// product's, no secret or template width it does not hold, and only the template revision it
// runs. The rows that start nothing name the test that holds them.
func TestEveryAgentPathToASessionHoldsTheBoundOnTheRealEngine(t *testing.T) {
	r := newAgentBoundRig(t)
	parent := r.launch("default")
	pb := r.bearer(parent)
	approve := map[string]any{"decision": "approve"}

	t.Run("delegate and launch: a parent whose stored mode is none of the product's starts read only at most", func(t *testing.T) {
		r := r.in(t)
		defer r.setRun(parent, model.Record{"permission_mode": "default"})
		for _, stored := range []string{"", " plan ", "PLAN", "unknown"} {
			r.setRun(parent, model.Record{"permission_mode": stored})
			for _, tool := range []string{"olivares_session_delegate", "olivares_session_launch"} {
				for _, wider := range []string{"default", "acceptEdits", "bypassPermissions"} {
					before := r.runs()
					if status, child, raw := r.start(pb, tool, map[string]any{"permission_mode": wider}); status != http.StatusForbidden || child != "" || !strings.Contains(raw, "read only (plan)") || r.runs() != before {
						t.Fatalf("%s from a parent stored %q asking %s = %d %s; want 403 saying why, nothing started", tool, stored, wider, status, raw)
					}
				}
				status, child, raw := r.start(pb, tool, nil)
				if status != http.StatusOK && status != http.StatusCreated || child == "" || r.run(child)["permission_mode"] != "plan" || r.run(child)["template_id"] != nil && r.run(child)["template_id"] != "" {
					t.Fatalf("%s from a parent stored %q asking no mode = %d %s; want a read-only session without a template", tool, stored, status, raw)
				}
			}
			if _, body, raw := r.call(r.h, pb, "olivares_session_capabilities", map[string]any{}); !reflect.DeepEqual(body["permission_modes"], []any{"plan"}) {
				t.Fatalf("a parent stored %q is offered %s", stored, raw)
			}
		}
	})

	t.Run("delegate and launch: a known parent mode is the ceiling", func(t *testing.T) {
		r := r.in(t)
		if status, child, raw := r.start(pb, "olivares_session_delegate", map[string]any{"permission_mode": "acceptEdits"}); status != http.StatusForbidden || child != "" || !strings.Contains(raw, "at most its own") {
			t.Fatalf("a default parent delegating acceptEdits = %d %s; want 403", status, raw)
		}
		if status, child, raw := r.start(pb, "olivares_session_launch", nil); status != http.StatusCreated && status != http.StatusOK || r.run(child)["permission_mode"] != "default" {
			t.Fatalf("a default parent launching in its own mode = %d %s", status, raw)
		}
	})

	t.Run("a session's credential and its other tools start nothing", func(t *testing.T) {
		r := r.in(t)
		// The session's credential on the REST API: 401, whatever it asks.
		for _, path := range []string{"/v1/m/sessions/runs", "/v1/m/sessions/runs/" + parent + "/resume"} {
			if code, _, raw := r.console(pb, r.tenantID, http.MethodPost, path, map[string]any{"permission_mode": "bypassPermissions"}); code != http.StatusUnauthorized {
				t.Fatalf("a session's credential on POST %s = %d %s; want 401", path, code, raw)
			}
		}
		// No tool takes a mode on a resume, the time of a usage reset, or the fork, copy and
		// handoff of a conversation; the work and communication credentials hold no run write
		// (core/auth TestWorkSessionCredentialHasExactHardCeiling,
		// TestCommunicationSessionCredentialHasExactHardCeilingAndConfinement), and a session's
		// tool process is given no person's credential (modules/sessions
		// TestChildExecEnvIsNoSecretsOrAdapters).
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
		req := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+pb)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		var listed struct {
			Result struct {
				Tools []struct {
					Name        string `json:"name"`
					InputSchema struct {
						Properties map[string]any `json:"properties"`
					} `json:"inputSchema"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Result.Tools) == 0 {
			t.Fatalf("tools/list = %d %s", w.Code, w.Body.String())
		}
		for _, tool := range listed.Result.Tools {
			for _, field := range []string{"at_reset", "from_checkpoint", "import_conversation_id", "allowed_tools", "secret_env", "template_version"} {
				if _, ok := tool.InputSchema.Properties[field]; ok {
					t.Fatalf("%s takes %s from a session", tool.Name, field)
				}
			}
			if _, ok := tool.InputSchema.Properties["permission_mode"]; ok && tool.Name != "olivares_session_delegate" && tool.Name != "olivares_session_launch" {
				t.Fatalf("%s takes a permission_mode from a session", tool.Name)
			}
			if strings.Contains(tool.Name, "access") || strings.Contains(tool.Name, "approv") {
				t.Fatalf("a session is offered %s", tool.Name)
			}
		}
	})

	t.Run("send auto and restart: a stopped session resumes only within both modes", func(t *testing.T) {
		r := r.in(t)
		r.setRun(parent, model.Record{"permission_mode": "plan"})
		defer r.setRun(parent, model.Record{"permission_mode": "default"})
		target := r.launch("acceptEdits")
		r.stop(target)
		for _, mode := range []string{"auto", "restart"} {
			if _, status, _, raw := r.asked(pb, "olivares_session_send", map[string]any{"run_ref": target, "text": "go on", "mode": mode}, approve); status != http.StatusForbidden || !strings.Contains(raw, "wider than it ran") {
				t.Fatalf("a plan session's send %s to a stopped acceptEdits one = %d %s; want 403", mode, status, raw)
			}
			if state := r.run(target)["state"]; state != "stopped" {
				t.Fatalf("a refused send %s left the session %v", mode, state)
			}
		}
		r.setRun(parent, model.Record{"permission_mode": "acceptEdits"})
		narrower := r.launch("default")
		r.stop(narrower)
		_, status, body, raw := r.asked(pb, "olivares_session_send", map[string]any{"run_ref": narrower, "text": "go on", "mode": "auto"}, approve)
		resume, _ := body["resume"].(map[string]any)
		if status != http.StatusOK || resume["http_status"] != float64(http.StatusOK) || r.run(narrower)["state"] == "stopped" {
			t.Fatalf("an acceptEdits session's send to a stopped default one = %d %s; want it resumed", status, raw)
		}
	})

	t.Run("peer send auto and restart: the same bound", func(t *testing.T) {
		r := r.in(t)
		r.setRun(parent, model.Record{"permission_mode": "plan"})
		defer r.setRun(parent, model.Record{"permission_mode": "default"})
		target := r.launch("bypassPermissions")
		sid, _ := r.run(target)["canonical_sid"].(string)
		r.stop(target)
		// The work item itself is the work tools' (stubbed here); the wake is this bound's.
		peer := *r.h
		peer.admits = func(context.Context, auth.Request) bool { return true }
		peer.work = func(w http.ResponseWriter, _ *http.Request, _ auth.Principal, _ model.TenantID) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"` + model.NewID().String() + `"}`))
		}
		for _, mode := range []string{"auto", "restart"} {
			at := *r
			at.h = &peer
			_, _, body, raw := at.asked(pb, "olivares_peer_send", map[string]any{"to_sid": sid, "title": "Review", "brief_md": "please review", "idempotency_key": "k-" + mode, "mode": mode}, approve)
			refused, _ := body["delivery_error"].(map[string]any)
			if refused["http_status"] != float64(http.StatusForbidden) || !strings.Contains(raw, "wider than it ran") || r.run(target)["state"] != "stopped" {
				t.Fatalf("a plan session's peer send %s to a stopped Full one = %s; want the wake refused 403 and the session stopped", mode, raw)
			}
		}
	})

	t.Run("cancel and send: a child under a template wider than it is not resumed wider", func(t *testing.T) {
		r := r.in(t)
		status, started, raw := r.call(r.h, pb, "olivares_session_delegate", map[string]any{"prompt": "read the folder", "account": r.profile, "workspace": r.folder, "permission_mode": "plan"})
		child := startedRef(started)
		if status != http.StatusCreated && status != http.StatusOK || child == "" {
			t.Fatalf("delegate a plan child = %d %s", status, raw)
		}
		// A template wider than the child, as a department's default attaches one (Olivares AI
		// Business); here the engine's own edits-and-commands rules, which run dontAsk.
		r.setRun(child, model.Record{"template_id": sessions.EditsAndCommandsRef})
		if status, _, raw := r.call(r.h, pb, "olivares_session_cancel", map[string]any{"run_ref": child}); status != http.StatusOK || r.run(child)["state"] != "stopped" {
			t.Fatalf("cancel the child = %d %s", status, raw)
		}
		status, body, raw := r.call(r.h, pb, "olivares_session_send", map[string]any{"run_ref": child, "text": "go on", "mode": "auto"})
		resume, _ := body["resume"].(map[string]any)
		if status != http.StatusOK || resume["http_status"] != float64(http.StatusForbidden) || !strings.Contains(raw, `would resume in \"dontAsk\"`) {
			t.Fatalf("the resume of a plan child under a dontAsk template = %d %s; want the resume refused 403", status, raw)
		}
		if row := r.run(child); row["state"] != "stopped" || row["permission_mode"] != "plan" {
			t.Fatalf("the refused resume left the child %v in %v", row["state"], row["permission_mode"])
		}
	})

	t.Run("a session's own wake (a watched pull request, a schedule bound to it) resumes it only on its terms", func(t *testing.T) {
		r := r.in(t)
		own := r.launch("default")
		status, created, raw := r.call(r.h, r.bearer(own), scheduleCreateTool, map[string]any{
			"title": "Watch the build", "prompt": "Check the build", "schedule": map[string]any{"type": "interval", "every_ms": 60000},
		})
		if status != http.StatusCreated {
			t.Fatalf("create a schedule bound to the session = %d %s", status, raw)
		}
		bound, _ := created["scheduled_task_id"].(string)
		defer dropSchedule(t, r.eng, r.tenant, bound)
		authz, _ := r.run(own)["authz_workspace_id"].(string)
		workspace, err := model.ParseID(authz)
		if err != nil {
			t.Fatalf("the session's workspace %q: %v", authz, err)
		}
		r.stop(own)
		// A pull request watch wakes the session with the person's credential bound when the
		// watch began, as olivares_pr_watch binds it.
		person, err := r.eng.authr.Authenticate(t.Context(), r.owner)
		if err != nil {
			t.Fatal(err)
		}
		queued, ok := auth.QueuedCredentialFrom(person)
		if !ok {
			t.Fatal("the person's credential cannot be bound for a wake")
		}
		if queued, err = r.eng.authr.BindQueuedCredential(t.Context(), queued); err != nil {
			t.Fatal(err)
		}
		cachePRWatchCredential(r.tenant, own, queued)
		watch := func(text string) error {
			launcher, err := r.eng.resolveRunLauncherForWake(t.Context(), r.tenant, workspace, own)
			if err != nil {
				t.Fatalf("the watch's launcher: %v", err)
			}
			return r.eng.deliverOrWakeSessionRun(t.Context(), r.tenant, launcher, own, text, "")
		}

		r.setRun(own, model.Record{"permission_mode": "plan", "template_id": sessions.EditsAndCommandsRef})
		if err := watch("checks failed"); err == nil || !strings.Contains(err.Error(), "status 403") {
			t.Fatalf("the pull request wake of a plan session under a dontAsk template = %v; want the resume refused 403", err)
		}
		if state := r.run(own)["state"]; state != "stopped" {
			t.Fatalf("the refused pull request wake left the session %v", state)
		}
		// Another session runs its schedule once the person approves, and it wakes on its terms still.
		if _, status, _, raw := r.asked(pb, scheduleRunNowTool, map[string]any{"scheduled_task_id": bound}, approve); status != http.StatusConflict || !strings.Contains(raw, "status 403") {
			t.Fatalf("the bound schedule's wake of a plan session under a dontAsk template = %d %s; want the resume refused 403", status, raw)
		}
		if state := r.run(own)["state"]; state != "stopped" {
			t.Fatalf("the refused schedule wake left the session %v", state)
		}

		r.setRun(own, model.Record{"permission_mode": "default", "template_id": nil})
		if err := watch("checks passed"); err != nil || r.run(own)["state"] == "stopped" {
			t.Fatalf("the pull request wake of a session within its terms = %v, state %v; want it resumed", err, r.run(own)["state"])
		}
		r.stop(own)
		if _, status, _, raw := r.asked(pb, scheduleRunNowTool, map[string]any{"scheduled_task_id": bound}, approve); status != http.StatusOK || r.run(own)["state"] == "stopped" {
			t.Fatalf("the bound schedule's wake of a session within its terms = %d %s, state %v; want it resumed", status, raw, r.run(own)["state"])
		}
	})

	t.Run("a schedule's fresh session starts as its session would, and nothing once that session is gone", func(t *testing.T) {
		r := r.in(t)
		origin := r.launch("acceptEdits")
		ob := r.bearer(origin)
		status, created, raw := r.call(r.h, ob, scheduleCreateTool, map[string]any{
			"title": "Nightly", "prompt": "Run the report", "fresh_session": true, "schedule": map[string]any{"type": "interval", "every_ms": 60000},
		})
		if status != http.StatusCreated {
			t.Fatalf("create a fresh-session schedule = %d %s", status, raw)
		}
		id, _ := created["scheduled_task_id"].(string)
		fire := func(why, stored, want string) {
			t.Helper()
			r.setRun(origin, model.Record{"permission_mode": stored})
			_, status, body, raw := r.asked(pb, scheduleRunNowTool, map[string]any{"scheduled_task_id": id}, map[string]any{"decision": "approve"})
			fresh, _ := body["run_ref"].(string)
			if status != http.StatusOK || fresh == "" {
				t.Fatalf("%s: run now = %d %s", why, status, raw)
			}
			r.stop(fresh)
			if got := r.run(fresh)["permission_mode"]; got != want {
				t.Fatalf("%s: the fresh session runs %v, want %s", why, got, want)
			}
		}
		fire("a session stored plan", "plan", "plan")
		fire("a session stored PLAN", "PLAN", "plan")
		fire("a session stored with no mode", "", "plan")
		fire("an acceptEdits session", "acceptEdits", "acceptEdits")

		r.stop(origin)
		if code, _, raw := r.console(r.owner, r.tenantID, http.MethodDelete, "/v1/m/sessions/runs/"+origin, nil); code != http.StatusOK && code != http.StatusNoContent {
			t.Fatalf("delete the schedule's session = %d %s", code, raw)
		}
		before := r.runs()
		if status, _, raw := r.call(r.h, pb, scheduleRunNowTool, map[string]any{"scheduled_task_id": id}); status != http.StatusConflict || !strings.Contains(raw, "no longer exists") {
			t.Fatalf("run now after its session was deleted = %d %s; want 409", status, raw)
		}
		fired, _ := r.eng.SweepDueSessionSchedules(t.Context(), r.tenant, time.Now().UTC().Add(5*time.Minute))
		if fired != 0 || r.runs() != before {
			t.Fatalf("a schedule whose session was deleted fired %d and started a session", fired)
		}
		if left := storedSchedule(t, r.eng, r.tenant, id); left["enabled"] != false || left["pause_reason"] != "run_deleted" {
			t.Fatalf("the schedule whose session was deleted = %v; want it paused, run_deleted", left)
		}
	})

	t.Run("queued start: a start beyond the bound is refused before anything is queued", func(t *testing.T) {
		r := r.in(t)
		// The approval queue receives only a start the bound admitted, under the plan hash of its
		// settled terms (cmd/olivares sessionLaunchPlanHash); a refused start leaves no session,
		// waiting or running.
		r.setRun(parent, model.Record{"permission_mode": "PLAN"})
		defer r.setRun(parent, model.Record{"permission_mode": "default"})
		before := r.runs()
		if status, _, raw := r.start(pb, "olivares_session_delegate", map[string]any{"permission_mode": "acceptEdits", "mode": "wait"}); status != http.StatusForbidden {
			t.Fatalf("a wider waited start = %d %s; want 403", status, raw)
		}
		if r.runs() != before {
			t.Fatal("a refused start left a session behind")
		}
	})
}
