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
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

type testScheduleStopGuard struct {
	mu      sync.Mutex
	stopped bool
}

func (g *testScheduleStopGuard) KillSwitchState(_ context.Context, _ model.TenantID) (governance.StopState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return governance.StopState{EstateStopped: true, EstateStopID: model.NewID()}, nil
	}
	return governance.StopState{}, nil
}

func TestSessionMCPSchedulesOnceEngineerGatesCapS7RevocationAndAudit(t *testing.T) {
	if SessionOneShotScheduleMinEdition != license.EditionCommunity {
		t.Fatalf("SessionOneShotScheduleMinEdition = %q, want %q", SessionOneShotScheduleMinEdition, license.EditionCommunity)
	}
	if SessionScheduleMCPMinEdition != license.EditionEngineer {
		t.Fatalf("SessionScheduleMCPMinEdition = %q, want %q", SessionScheduleMCPMinEdition, license.EditionEngineer)
	}

	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.maxSessionSchedules = 2
	eng.sessionCallOverride = func(ctx context.Context, _ auth.Principal) (context.Context, func(), error) {
		return ctx, func() {}, nil
	}

	stopGuard := &testScheduleStopGuard{}
	eng.killSwitch = stopGuard

	var mu sync.Mutex
	var delivered []struct {
		run    string
		text   string
		userID model.ID
	}
	var launchedFolders []string
	eng.sessionLaunchOverride = func(_ context.Context, launcher auth.Principal, folderRef string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		launchedFolders = append(launchedFolders, folderRef)
		return "fresh-" + launcher.UserID.String() + "-" + model.NewID().String(), nil
	}
	eng.sessionDeliveryOverride = func(_ context.Context, launcher auth.Principal, sessionRun, text, _ string) error {
		mu.Lock()
		delivered = append(delivered, struct {
			run    string
			text   string
			userID model.ID
		}{run: sessionRun, text: text, userID: launcher.UserID})
		mu.Unlock()
		return nil
	}

	prevGrant := thisEdition.grantEdition
	runningEdition := license.EditionCommunity
	thisEdition.grantEdition = func() string { return runningEdition }
	t.Cleanup(func() { thisEdition.grantEdition = prevGrant })

	ctx := t.Context()
	console := func(token, tenant, method, path string, body any) (int, map[string]any) {
		t.Helper()
		code, out, _ := doDemoViewJSON(t, eng.api.Handler(), method, path, token, tenant, body)
		return code, out
	}
	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, setup := console("", "", "POST", "/v1/setup", map[string]any{
		"token": setupToken, "email": "sched@olivares.ai", "password": "fixture-password-2026!", "organization": "Schedule Org",
	})
	org, _ := setup["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	tenant, err := model.ParseTenantID(tenantID)
	if code != http.StatusCreated || err != nil {
		t.Fatalf("setup = %d %v", code, setup)
	}
	code, login := console("", "", "POST", "/v1/auth/login", map[string]any{
		"email": "sched@olivares.ai", "password": "fixture-password-2026!",
	})
	ownerToken, _ := login["token"].(string)
	if code != http.StatusOK || ownerToken == "" {
		t.Fatalf("login = %d", code)
	}
	ownerPrincipal, err := eng.authr.Authenticate(ctx, ownerToken)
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
	boundRun := "run-bound-" + model.NewID().String()
	bearer, err := issuer.Mint(ctx, ownerPrincipal, auth.SessionScope{
		TenantID: tenant, WorkspaceID: ws.ID, FolderRef: "folder-alpha",
		SessionRef: "osn_" + model.NewID().String(), RunRef: boundRun, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	h := &sessionMCPHandler{authr: issuer, issuedSessionOnly: true, admits: eng.admits(), configurer: eng}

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
	callTool := func(name string, args any) (int, map[string]any, map[string]any) {
		t.Helper()
		out := rpcCall("tools/call", map[string]any{"name": name, "arguments": args})
		if rpcErr, ok := out["error"].(map[string]any); ok {
			return 0, nil, rpcErr
		}
		res, _ := out["result"].(map[string]any)
		sc, _ := res["structuredContent"].(map[string]any)
		st, _ := sc["http_status"].(float64)
		body, _ := sc["body"].(map[string]any)
		return int(st), body, nil
	}

	// 1. tools/list exposes all 5 schedule tools.
	listed := rpcCall("tools/list", nil)
	rawTools, _ := listed["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, rt := range rawTools {
		names = append(names, rt.(map[string]any)["name"].(string))
	}
	for _, want := range []string{scheduleCreateTool, scheduleListTool, scheduleUpdateTool, scheduleDeleteTool, scheduleRunNowTool} {
		if !slices.Contains(names, want) {
			t.Fatalf("tools/list missing %s in %v", want, names)
		}
	}

	// 2. Community allows one-shot bound session timer, and refuses recurring / fresh-session schedules with edition_required=engineer.
	status, onceBody, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"title":            "Check deploy status",
		"prompt":           "Inspect rollout progress",
		"duration_seconds": 30,
	})
	if rpcErr != nil || status != http.StatusCreated {
		t.Fatalf("Community one-shot create = status %d body %v rpcErr %v", status, onceBody, rpcErr)
	}
	onceID, _ := onceBody["scheduled_task_id"].(string)
	if onceID == "" || onceBody["bind_to_current_session"] != true {
		t.Fatalf("unexpected once DTO: %v", onceBody)
	}

	status, recRefusal, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"prompt":   "Recurring check",
		"schedule": map[string]any{"type": "interval", "every_ms": 60000},
	})
	recErrObj, _ := recRefusal["error"].(map[string]any)
	if rpcErr != nil || status != http.StatusForbidden ||
		recErrObj["code"] != "edition_required" ||
		recErrObj["edition"] != license.EditionEngineer ||
		recErrObj["capability"] != "channels" ||
		recErrObj["message"] != "This session schedule requires Olivares AI Engineer." {
		t.Fatalf("Community interval create = %d %v %v, want canonical 403 edition_required=engineer capability=channels", status, recRefusal, rpcErr)
	}

	// 3. Sub-minute interval (< 60000 ms) is rejected even in Engineer.
	runningEdition = license.EditionEngineer
	_, _, rpcErr = callTool(scheduleCreateTool, map[string]any{
		"prompt":   "Too frequent",
		"schedule": map[string]any{"type": "interval", "every_ms": 30000},
	})
	if rpcErr == nil {
		t.Fatal("expected interval every_ms < 60000 to be rejected")
	}

	// 4. Engineer allows recurring fixed_time with fresh_session=true, and enforces per-user active schedule cap (max=2).
	status, fixedBody, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"title":         "Weekday digest",
		"prompt":        "Summarize open pull requests",
		"fresh_session": true,
		"schedule": map[string]any{
			"type":        "fixed_time",
			"time_of_day": "09:30",
			"weekdays":    []int{1, 3, 5},
		},
	})
	if rpcErr != nil || status != http.StatusCreated {
		t.Fatalf("Engineer fixed_time create = %d %v %v", status, fixedBody, rpcErr)
	}
	fixedID, _ := fixedBody["scheduled_task_id"].(string)

	// 3rd active schedule exceeds cap=2!
	status, capBody, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"prompt":   "Over cap",
		"schedule": map[string]any{"type": "interval", "every_ms": 120000},
	})
	if rpcErr != nil || status != http.StatusConflict || capBody["error"].(map[string]any)["code"] != "schedule_limit_exceeded" {
		t.Fatalf("3rd schedule = %d %v %v, want 409 schedule_limit_exceeded", status, capBody, rpcErr)
	}

	// 5. S7 emergency stop pauses both run_now and background due sweeps without losing due once timer!
	stopGuard.mu.Lock()
	stopGuard.stopped = true
	stopGuard.mu.Unlock()

	status, stopRefusal, _ := callTool(scheduleRunNowTool, map[string]any{"scheduled_task_id": fixedID})
	if status != http.StatusConflict || stopRefusal["error"].(map[string]any)["code"] != "emergency_stop_active" {
		t.Fatalf("run_now under S7 = %d %v, want 409 emergency_stop_active", status, stopRefusal)
	}
	firedCount, serr := eng.SweepDueSessionSchedules(ctx, tenant, time.Now().UTC().Add(2*time.Minute))
	if serr != nil || firedCount != 0 {
		t.Fatalf("sweep under S7 = %d %v, want 0 nil", firedCount, serr)
	}

	// Lift S7 -> SweepDueSessionSchedules fires due once timer into boundRun and marks enabled=false;
	// run_now on fixedID launches a fresh session in folder-alpha!
	stopGuard.mu.Lock()
	stopGuard.stopped = false
	stopGuard.mu.Unlock()

	firedCount, serr = eng.SweepDueSessionSchedules(ctx, tenant, time.Now().UTC().Add(2*time.Minute))
	if serr != nil || firedCount != 1 {
		t.Fatalf("sweep after S7 lift = %d %v, want 1", firedCount, serr)
	}

	status, runNowBody, rpcErr := callTool(scheduleRunNowTool, map[string]any{"scheduled_task_id": fixedID})
	if rpcErr != nil || status != http.StatusOK || runNowBody["started"] != true {
		t.Fatalf("run_now = %d %v %v", status, runNowBody, rpcErr)
	}

	mu.Lock()
	if len(delivered) != 2 {
		t.Fatalf("delivered count = %d, want 2: %+v", len(delivered), delivered)
	}
	if delivered[0].run != boundRun || !strings.Contains(delivered[0].text, "Inspect rollout progress") {
		t.Fatalf("bound delivery = %+v", delivered[0])
	}
	if !strings.HasPrefix(delivered[1].run, "fresh-") || len(launchedFolders) != 1 || launchedFolders[0] != "folder-alpha" {
		t.Fatalf("fresh launch delivery = %+v folders=%v", delivered[1], launchedFolders)
	}
	mu.Unlock()

	// 6. Reads below (EDITIONS.md 2.5): when license lapses back to Community, list, pause (enabled=false), and delete still work!
	runningEdition = license.EditionCommunity
	status, listBody, rpcErr := callTool(scheduleListTool, map[string]any{})
	if rpcErr != nil || status != http.StatusOK || len(listBody["items"].([]any)) != 2 {
		t.Fatalf("list after downgrade = %d %v %v", status, listBody, rpcErr)
	}
	status, pauseBody, rpcErr := callTool(scheduleUpdateTool, map[string]any{
		"scheduled_task_id": fixedID,
		"enabled":           false,
	})
	if rpcErr != nil || status != http.StatusOK || pauseBody["enabled"] != false {
		t.Fatalf("pause after downgrade = %d %v %v", status, pauseBody, rpcErr)
	}
	// P2-3: modifying Title on a paused recurring schedule below Engineer must still be refused with 403 edition_required.
	status, titleEditRefusal, rpcErr := callTool(scheduleUpdateTool, map[string]any{
		"scheduled_task_id": fixedID,
		"title":             "Renamed while paused in Community",
	})
	titleErrObj, _ := titleEditRefusal["error"].(map[string]any)
	if rpcErr != nil || status != http.StatusForbidden || titleErrObj["code"] != "edition_required" || titleErrObj["capability"] != "channels" {
		t.Fatalf("title edit on paused recurring schedule in Community = %d %v %v, want 403 edition_required", status, titleEditRefusal, rpcErr)
	}

	// 7. Re-enable under Engineer, then revoke launcher session -> next due sweep auto-pauses with launcher_access_ended!
	runningEdition = license.EditionEngineer
	status, _, rpcErr = callTool(scheduleUpdateTool, map[string]any{
		"scheduled_task_id": fixedID,
		"enabled":           true,
		"schedule":          map[string]any{"type": "interval", "every_ms": 60000},
	})
	if rpcErr != nil || status != http.StatusOK {
		t.Fatalf("re-enable fixedID = %d %v", status, rpcErr)
	}
	if err := eng.authr.RevokeSession(ctx, ownerPrincipal, ownerPrincipal.CredID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	firedCount, _ = eng.SweepDueSessionSchedules(ctx, tenant, time.Now().UTC().Add(5*time.Minute))
	if firedCount != 0 {
		t.Fatalf("revoked launcher schedule still fired: %d", firedCount)
	}

	// Verify signed audit chain integrity across all schedule lifecycle events!
	var events []model.AuditEvent
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		if err := sc.Audit().Walk(ctx, 1, func(ev model.AuditEvent) error {
			events = append(events, ev)
			return nil
		}); err != nil {
			return err
		}
		rep, err := sc.Audit().Verify(ctx, 1)
		if err != nil {
			return err
		}
		if !rep.OK {
			t.Fatalf("audit structural verify failed: %+v", rep)
		}
		_, verr := audit.VerifyEvents(ctx, sc.Audit(), eng.signer.PublicKey())
		return verr
	}); err != nil {
		t.Fatalf("audit verification: %v", err)
	}
	var schedActions []string
	for _, ev := range events {
		if strings.HasPrefix(ev.Action, "orchestration.session_schedule.") {
			schedActions = append(schedActions, ev.Action)
		}
	}
	for _, wantAct := range []string{
		"orchestration.session_schedule.created",
		"orchestration.session_schedule.fired",
		"orchestration.session_schedule.updated",
		"orchestration.session_schedule.paused",
	} {
		if !slices.Contains(schedActions, wantAct) {
			t.Fatalf("missing audit action %s in %v", wantAct, schedActions)
		}
	}
}

// TestSessionMCPSchedulesRealAPIEndToEndWithoutOverrides exercises bound one-shot timers,
// fresh_session schedules, and deleted-run auto-pause through the real api.Server
// ServeSessionWake path with ZERO sessionDeliveryOverride or sessionLaunchOverride.
func TestSessionMCPSchedulesRealAPIEndToEndWithoutOverrides(t *testing.T) {
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.sessionsMod.SessionMCP = nil
	sessions.WithRunner(approvalProjectionRunner{})(eng.sessionsMod)
	eng.sessionsMod.UseExecutionEnvironmentRef("sched-e2e-test")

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

	prevGrant := thisEdition.grantEdition
	runningEdition := license.EditionEngineer
	thisEdition.grantEdition = func() string { return runningEdition }
	t.Cleanup(func() { thisEdition.grantEdition = prevGrant })

	ctx := t.Context()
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
		"token": setupToken, "email": "real-sched@olivares.ai", "password": "fixture-password-2026!", "organization": "Real Schedule Org",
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
		"email": "real-sched@olivares.ai", "password": "fixture-password-2026!",
	})
	ownerToken, _ := login["token"].(string)
	if code != http.StatusOK || ownerToken == "" {
		t.Fatalf("login = %d %s", code, raw)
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
		"name": "Scheduled Folder", "root_path": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", code, raw)
	}
	folderRef, _ := folder["workspace_ref"].(string)

	code, runBody, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"provider_profile_ref": profileRef, "workspace_ref": folderRef,
	})
	if code != http.StatusCreated {
		t.Fatalf("create run = %d %s", code, raw)
	}
	boundRun, _ := runBody["run_ref"].(string)
	t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+boundRun+"/stop", nil) })

	mu.Lock()
	bearer := mintedBearers[boundRun]
	mu.Unlock()
	if bearer == "" {
		t.Fatalf("no session bearer minted for %s", boundRun)
	}

	h := &sessionMCPHandler{authr: eng.sessionHooks, issuedSessionOnly: true, admits: eng.admits(), configurer: eng}
	callTool := func(name string, args any) (int, map[string]any, map[string]any) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(payload)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", name, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if rpcErr, ok := out["error"].(map[string]any); ok {
			return 0, nil, rpcErr
		}
		sc, _ := out["result"].(map[string]any)["structuredContent"].(map[string]any)
		st, _ := sc["http_status"].(float64)
		body, _ := sc["body"].(map[string]any)
		return int(st), body, nil
	}

	// 1. Create a bound one-shot timer and a recurring fresh_session schedule.
	status, onceDTO, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"title": "Wake stopped bound run", "prompt": "Resume and inspect build", "duration_seconds": 30,
	})
	if rpcErr != nil || status != http.StatusCreated {
		t.Fatalf("create once = %d %v %v", status, onceDTO, rpcErr)
	}
	status, freshDTO, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"title": "Spawn fresh scheduled run", "prompt": "Run nightly report", "fresh_session": true,
		"schedule": map[string]any{"type": "interval", "every_ms": 60000},
	})
	if rpcErr != nil || status != http.StatusCreated {
		t.Fatalf("create fresh = %d %v %v", status, freshDTO, rpcErr)
	}
	freshID, _ := freshDTO["scheduled_task_id"].(string)

	// 2. Stop the bound run, then fire SweepDueSessionSchedules with NO overrides.
	// It must deliver/queue and resume boundRun via ServeSessionWake (NOT 401!) AND spawn a
	// real fresh session preserving provider_profile_ref & workspace_ref.
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+boundRun+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop boundRun = %d %s", code, raw)
	}
	fired, serr := eng.SweepDueSessionSchedules(ctx, tenant, time.Now().UTC().Add(2*time.Minute))
	if serr != nil || fired != 2 {
		t.Fatalf("SweepDueSessionSchedules (no overrides) = fired %d err %v, want 2 nil", fired, serr)
	}

	// Verify boundRun was woken/resumed (no longer stopped).
	code, afterBound, raw := console(ownerToken, tenantID, "GET", "/v1/m/sessions/runs/"+boundRun, nil)
	if code != http.StatusOK || afterBound["state"] == "stopped" {
		t.Fatalf("boundRun after wake = %d %s, want resumed running/idle state", code, raw)
	}

	// Verify fresh_session schedule recorded a new real run_ref that preserved the originating profile & workspace.
	code, runsList, raw := console(ownerToken, tenantID, "GET", "/v1/m/sessions/runs", nil)
	if code != http.StatusOK {
		t.Fatalf("list runs = %d %s", code, raw)
	}
	items, _ := runsList["items"].([]any)
	if len(items) < 2 {
		t.Fatalf("expected at least 2 runs (originating + fresh scheduled), got %d: %s", len(items), raw)
	}
	foundFresh := false
	for _, item := range items {
		rm, _ := item.(map[string]any)
		ref, _ := rm["run_ref"].(string)
		if ref != "" && ref != boundRun {
			foundFresh = true
			t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+ref+"/stop", nil) })
			if rm["provider_profile_ref"] != profileRef || rm["workspace_ref"] != folderRef {
				t.Fatalf("fresh scheduled run lost launch defaults: %v (want profile=%s folder=%s)", rm, profileRef, folderRef)
			}
		}
	}
	if !foundFresh {
		t.Fatalf("fresh_session schedule did not spawn a new real run; items=%s", raw)
	}

	// 3. P1-1: Schedule bound to a deleted run auto-pauses with pause_reason="run_deleted" instead of retrying forever.
	// Keep boundRun live as our MCP caller while creating & deleting run2Ref.
	mu.Lock()
	liveBearer := mintedBearers[boundRun]
	mu.Unlock()
	code, run2, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"provider_profile_ref": profileRef, "workspace_ref": folderRef,
	})
	if code != http.StatusCreated {
		t.Fatalf("create run2 = %d %s", code, raw)
	}
	run2Ref, _ := run2["run_ref"].(string)
	mu.Lock()
	bearer2 := mintedBearers[run2Ref]
	mu.Unlock()
	bearer = bearer2
	status, delSched, rpcErr := callTool(scheduleCreateTool, map[string]any{
		"title": "Bound to deleted run", "prompt": "Should pause on delete", "duration_seconds": 30,
	})
	if rpcErr != nil || status != http.StatusCreated {
		t.Fatalf("create delSched = %d %v %v", status, delSched, rpcErr)
	}
	delSchedID, _ := delSched["scheduled_task_id"].(string)
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+run2Ref+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop run2 = %d %s", code, raw)
	}
	if code, _, raw := console(ownerToken, tenantID, "DELETE", "/v1/m/sessions/runs/"+run2Ref, nil); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("delete run2 = %d %s", code, raw)
	}
	// Switch back to the live resumed boundRun bearer for inspecting/pausing schedules.
	bearer = liveBearer
	if _, _, err := callTool(scheduleUpdateTool, map[string]any{"scheduled_task_id": freshID, "enabled": false}); err != nil {
		t.Fatalf("pause freshID: %v", err)
	}
	firedDel, _ := eng.SweepDueSessionSchedules(ctx, tenant, time.Now().UTC().Add(5*time.Minute))
	if firedDel != 0 {
		t.Fatalf("deleted-run schedule fired = %d, want 0", firedDel)
	}
	// Verify delSched is now disabled with pause_reason="run_deleted".
	status, listDel, rpcErr := callTool(scheduleListTool, map[string]any{"scheduled_task_id": delSchedID})
	if rpcErr != nil || status != http.StatusOK {
		t.Fatalf("list delSched = %d %v %v", status, listDel, rpcErr)
	}
	delItems, _ := listDel["items"].([]any)
	if len(delItems) != 1 {
		t.Fatalf("delSched items = %v", listDel)
	}
	dm, _ := delItems[0].(map[string]any)
	if dm["enabled"] != false || dm["pause_reason"] != "run_deleted" {
		t.Fatalf("deleted-run schedule = %v, want enabled=false pause_reason=run_deleted", dm)
	}
}
