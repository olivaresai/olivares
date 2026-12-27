// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// fixedScheduleRules is the organization's rules for schedules as a test sets them.
type fixedScheduleRules struct {
	err, keep, room, approved, due error
	judged                         []sessions.Schedule
}

func (f *fixedScheduleRules) RulesFor(context.Context, model.TenantID, model.ID, model.ID) (sessions.ScheduleRuling, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f, nil
}

func (f *fixedScheduleRules) Keep(s sessions.Schedule) error {
	f.judged = append(f.judged, s)
	return f.keep
}

func (f *fixedScheduleRules) Room(context.Context, store.Scope, sessions.Schedule, bool) error {
	return f.room
}

func (f *fixedScheduleRules) Approved(sessions.Schedule) error { return f.approved }

func (f *fixedScheduleRules) Approve(context.Context, sessions.Schedule, string) (sessions.ScheduleApproval, error) {
	return sessions.ScheduleApproval{}, errors.New("a session asked for an approval")
}

func (f *fixedScheduleRules) Due(time.Time, time.Time, time.Duration) error { return f.due }

// The recurring schedules a session makes with its tools are held to the rules the organization
// sets for the ones a person makes: when they are made, changed and activated, and at every
// start. A one-time timer is not a recurring schedule, and pausing one never waits on the rules.
func TestSessionMCPSchedulesFollowTheOrganizationsRules(t *testing.T) {
	holdGrantEdition(t, license.EditionEngineer)
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.maxSessionSchedules = 20
	eng.sessionCallOverride = func(ctx context.Context, _ auth.Principal) (context.Context, func(), error) {
		return ctx, func() {}, nil
	}
	var started atomic.Int64
	eng.sessionLaunchOverride = func(context.Context, auth.Principal, string) (string, error) {
		return "fresh-" + model.NewID().String(), nil
	}
	eng.sessionDeliveryOverride = func(context.Context, auth.Principal, string, string, string) error {
		started.Add(1)
		return nil
	}
	rules := &fixedScheduleRules{}
	eng.sessionsMod.ScheduleRules = rules

	ctx := t.Context()
	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	const email, password = "sched-rules@olivares.ai", "fixture-password-2026!"
	_, setup, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/setup", "", "", map[string]any{"token": setupToken, "email": email, "password": password, "organization": "Schedule Rules"})
	org, _ := setup["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	tenant, err := model.ParseTenantID(tenantID)
	if err != nil {
		t.Fatalf("setup = %v: %v", setup, err)
	}
	_, login, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{"email": email, "password": password})
	token, _ := login["token"].(string)
	owner, err := eng.authr.Authenticate(ctx, token)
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
	bearer, err := issuer.Mint(ctx, owner, auth.SessionScope{
		TenantID: tenant, WorkspaceID: ws.ID, FolderRef: "folder-alpha",
		SessionRef: "osn_" + model.NewID().String(), RunRef: "run-" + model.NewID().String(), Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &sessionMCPHandler{authr: issuer, issuedSessionOnly: true, admits: eng.admits(), configurer: eng}
	call := func(name string, status int, args map[string]any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Result struct {
				StructuredContent struct {
					HTTPStatus int            `json:"http_status"`
					Body       map[string]any `json:"body"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Result.StructuredContent.HTTPStatus != status {
			t.Fatalf("%s %v = %s (%v), want %d", name, args, w.Body.String(), err, status)
		}
		return out.Result.StructuredContent.Body
	}
	refusal := func(status int, code string) *sessions.ScheduleRefusal {
		return &sessions.ScheduleRefusal{Status: status, Code: code, Message: "refused by " + code, PolicyRefs: []string{"policy-1"}, PolicyDigest: "digest-1"}
	}
	refused := func(body map[string]any, code string) {
		t.Helper()
		problem, _ := body["error"].(map[string]any)
		refs, _ := body["policy_refs"].([]any)
		if problem["code"] != code || problem["message"] == "" || len(refs) != 1 || body["policy_digest"] != "digest-1" {
			t.Fatalf("refusal = %v, want %s with its message and its policies", body, code)
		}
	}
	recurring := func(everyMs int) map[string]any {
		return map[string]any{"prompt": "Look at the queue", "fresh_session": true, "schedule": map[string]any{"type": "interval", "every_ms": everyMs}}
	}
	row := func(id string) map[string]any {
		t.Helper()
		items, _ := call(scheduleListTool, http.StatusOK, map[string]any{})["items"].([]any)
		for _, item := range items {
			if s, _ := item.(map[string]any); s["scheduled_task_id"] == id {
				return s
			}
		}
		t.Fatalf("schedule %s is not in %v", id, items)
		return nil
	}

	id, _ := call(scheduleCreateTool, http.StatusCreated, recurring(600000))["scheduled_task_id"].(string)
	if got := rules.judged[len(rules.judged)-1]; got.ScheduleKind != sessions.ScheduleKindInterval || got.IntervalSeconds != 600 || got.OwnerUserID != owner.UserID {
		t.Fatalf("the rules judged %+v, want every 600 seconds of its owner", got)
	}
	call(scheduleCreateTool, http.StatusCreated, map[string]any{"prompt": "Digest", "fresh_session": true, "enabled": false,
		"schedule": map[string]any{"type": "fixed_time", "time_of_day": "09:30", "weekdays": []int{1, 3, 5}}})
	if got := rules.judged[len(rules.judged)-1]; got.ScheduleKind != sessions.ScheduleKindCron || got.CronExpr != "30 9 * * 1,3,5" {
		t.Fatalf("the rules judged %+v, want 09:30 on three days a week", got)
	}

	// Made and changed.
	rules.keep = refusal(http.StatusUnprocessableEntity, "test_floor")
	refused(call(scheduleCreateTool, http.StatusUnprocessableEntity, recurring(60000)), "test_floor")
	refused(call(scheduleUpdateTool, http.StatusUnprocessableEntity, map[string]any{"scheduled_task_id": id, "schedule": map[string]any{"type": "interval", "every_ms": 60000}}), "test_floor")
	if s := row(id)["schedule"].(map[string]any); s["every_ms"] != float64(600000) {
		t.Fatalf("the refused change was saved: %v", s)
	}
	// A timer is not a recurring schedule.
	call(scheduleCreateTool, http.StatusCreated, map[string]any{"prompt": "Once", "duration_seconds": 30})
	rules.keep = nil

	// Active.
	rules.room = refusal(http.StatusUnprocessableEntity, "test_cap")
	refused(call(scheduleCreateTool, http.StatusUnprocessableEntity, recurring(600000)), "test_cap")
	rules.room, rules.approved = nil, refusal(http.StatusForbidden, "test_approval")
	body := call(scheduleCreateTool, http.StatusForbidden, recurring(600000))
	refused(body, "test_approval")
	if said, _ := body["error"].(map[string]any)["message"].(string); !strings.Contains(said, "olivares session schedule create") {
		t.Errorf("%q does not say how to make a schedule that can be approved", said)
	}
	rules.approved = nil

	// Rules that give no answer allow nothing. The log says why, and the session is not told.
	log, logged := captureLog()
	eng.log, rules.err = log, errors.New("no rules store")
	body = call(scheduleCreateTool, http.StatusServiceUnavailable, recurring(600000))
	if said, _ := body["error"].(map[string]any); said["code"] != "schedule_rules_unavailable" || strings.Contains(fmt.Sprint(body), "no rules store") || !strings.Contains(logged.String(), "no rules store") {
		t.Errorf("the answer is %v and the log %q, want what failed in the log only", body, logged)
	}

	// Pausing never waits on the rules; activating does.
	rules.err = refusal(http.StatusServiceUnavailable, "test_unreadable")
	call(scheduleUpdateTool, http.StatusOK, map[string]any{"scheduled_task_id": id, "enabled": false})
	refused(call(scheduleUpdateTool, http.StatusServiceUnavailable, map[string]any{"scheduled_task_id": id, "enabled": true}), "test_unreadable")
	rules.err, rules.room = nil, refusal(http.StatusUnprocessableEntity, "test_cap")
	refused(call(scheduleUpdateTool, http.StatusUnprocessableEntity, map[string]any{"scheduled_task_id": id, "enabled": true}), "test_cap")
	rules.room = nil
	call(scheduleUpdateTool, http.StatusOK, map[string]any{"scheduled_task_id": id, "enabled": true})

	// Every start: run now and when it is due.
	sweep := func(want int64) {
		t.Helper()
		before := started.Load()
		if _, err := eng.SweepDueSessionSchedules(ctx, tenant, time.Now().Add(11*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := started.Load() - before; got != want {
			t.Fatalf("%d starts, want %d", got, want)
		}
	}
	sweep(2) // The timer and the recurring schedule, both allowed.
	rules.keep = refusal(http.StatusUnprocessableEntity, "test_floor")
	refused(call(scheduleRunNowTool, http.StatusForbidden, map[string]any{"scheduled_task_id": id}), "test_floor")
	rules.keep = nil

	makeDue := func() {
		t.Helper()
		call(scheduleUpdateTool, http.StatusOK, map[string]any{"scheduled_task_id": id, "enabled": true, "schedule": map[string]any{"type": "interval", "every_ms": 600000}})
	}
	makeDue()
	early := refusal(http.StatusTooManyRequests, "test_early")
	early.RetryAfter = time.Minute
	rules.due = early
	if got := call(scheduleRunNowTool, http.StatusTooManyRequests, map[string]any{"scheduled_task_id": id}); got["retry_after_seconds"] != float64(60) {
		t.Fatalf("%v, want when to try again", got)
	}
	next := row(id)["next_run_at"]
	sweep(0)
	if s := row(id); s["enabled"] != true || s["next_run_at"] == next {
		t.Fatalf("%v, want it active at its next time", s)
	}
	rules.due = nil

	makeDue()
	rules.err = refusal(http.StatusServiceUnavailable, "test_unreadable")
	next = row(id)["next_run_at"]
	sweep(0)
	if s := row(id); s["enabled"] != true || s["next_run_at"] != next {
		t.Fatalf("%v, want it still due while the rules cannot be read", s)
	}
	rules.err, rules.keep = nil, refusal(http.StatusUnprocessableEntity, "test_floor")
	sweep(0)
	if s := row(id); s["enabled"] != false || s["pause_reason"] != "test_floor" {
		t.Fatalf("%v, want it paused with the rule as its reason", s)
	}

	audited := map[string]int{}
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		return walkCanonicalAudit(ctx, sc.Audit(), func(ev model.AuditEvent) {
			if verb, ok := strings.CutSuffix(ev.Action, ".routine_policy_denied"); ok && ev.Meta["policy_digest"] == "digest-1" {
				audited[strings.TrimPrefix(verb, "orchestration.session_schedule.")]++
			}
		})
	}); err != nil {
		t.Fatal(err)
	}
	if audited["create"] != 3 || audited["update"] != 2 || audited["fire"] != 4 {
		t.Errorf("audited refusals = %v, want 3 of create, 2 of update and 4 of fire", audited)
	}
}
