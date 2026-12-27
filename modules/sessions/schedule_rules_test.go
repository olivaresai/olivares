// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// fakeScheduleRules is the organization's rules as a test sets them: each check answers what
// the test put in its field.
type fakeScheduleRules struct {
	err, keep, room, due error
	needsApproval        bool
	approval             ScheduleApproval
	approveErr           error

	asked    []string // what was asked, in order
	lastSeen time.Time
}

func (f *fakeScheduleRules) RulesFor(context.Context, model.TenantID, model.ID, model.ID) (ScheduleRuling, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f, nil
}

func (f *fakeScheduleRules) Keep(Schedule) error { return f.keep }

func (f *fakeScheduleRules) Room(_ context.Context, sc store.Scope, _ Schedule, starting bool) error {
	if starting {
		f.asked = append(f.asked, "place kept")
	} else {
		if _, ok := sc.(store.TransactionLocker); !ok {
			return errors.New("the activation cannot lock its transaction")
		}
		f.asked = append(f.asked, "place taken")
	}
	return f.room
}

func (f *fakeScheduleRules) Approved(s Schedule) error {
	if !f.needsApproval || s.ApprovedPlan == SchedulePlan(s) {
		return nil
	}
	return ruleRefusal(http.StatusForbidden, "test_approval_required")
}

func (f *fakeScheduleRules) Approve(context.Context, Schedule, string) (ScheduleApproval, error) {
	f.asked = append(f.asked, "approval")
	return f.approval, f.approveErr
}

func (f *fakeScheduleRules) Due(last, _ time.Time, _ time.Duration) error {
	f.lastSeen = last
	return f.due
}

func ruleRefusal(status int, code string) *ScheduleRefusal {
	return &ScheduleRefusal{Status: status, Code: code, Message: "refused by " + code, PolicyRefs: []string{"policy-1"}, PolicyDigest: "digest-1"}
}

type scheduleRulesHarness struct {
	*harness
	rules  *fakeScheduleRules
	ctrl   *fakeScheduleRunController
	tenant model.TenantID
	owner  string
}

func newScheduleRulesHarness(t *testing.T) *scheduleRulesHarness {
	t.Helper()
	e := &scheduleRulesHarness{rules: &fakeScheduleRules{}, ctrl: newFakeScheduleRunController()}
	m := New()
	m.ScheduleRunController = e.ctrl
	m.ScheduleRules = e.rules
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	e.harness = newHarness(t, m, func(opts *api.Options) {
		opts.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := e.adminLogin()
	e.tenant = e.createOrg(admin, "acme")
	e.owner = e.userToken(admin, e.tenant, "owner@acme.com", auth.RoleEditor)
	return e
}

func (e *scheduleRulesHarness) call(method, path string, body any) resp {
	e.t.Helper()
	if body == nil {
		return e.do(method, "/v1/m/sessions/schedules"+path, e.owner, tenantHdr(e.tenant))
	}
	return e.doJSON(method, "/v1/m/sessions/schedules"+path, e.owner, body, tenantHdr(e.tenant))
}

func (e *scheduleRulesHarness) want(status int, method, path string, body any) resp {
	e.t.Helper()
	r := e.call(method, path, body)
	if r.code != status {
		e.t.Fatalf("%s %s = %d %s, want %d", method, path, r.code, r.raw, status)
	}
	return r
}

func (e *scheduleRulesHarness) create(name string) string {
	e.t.Helper()
	id, _ := e.want(http.StatusCreated, "POST", "", scheduleRulesBody(name)).body["id"].(string)
	return id
}

func scheduleRulesBody(name string) map[string]any {
	return map[string]any{
		"name": name, "workspace_ref": "ws-1", "driver": "claude", "prompt": "Review",
		"schedule_kind": "interval", "interval_seconds": 600,
	}
}

func (e *scheduleRulesHarness) audited(action string) bool {
	e.t.Helper()
	return slices.Contains(collectScheduleAuditActions(e.t, e.st, e.tenant), action)
}

func wantRefusal(t *testing.T, r resp, code string) {
	t.Helper()
	problem, _ := r.body["error"].(map[string]any)
	refs, _ := r.body["policy_refs"].([]any)
	if problem["code"] != code || problem["message"] != "refused by "+code || r.body["code"] != code || len(refs) != 1 || r.body["policy_digest"] != "digest-1" {
		t.Fatalf("refusal = %s, want code %s with its message, its policies and their digest", r.raw, code)
	}
}

// A schedule the organization's rules do not allow is neither saved, changed nor activated, and
// the answer names the rule. Each refusal is in the audit ledger.
func TestScheduleRulesRefuseWhatTheyDoNotAllow(t *testing.T) {
	e := newScheduleRulesHarness(t)
	id := e.create("kept")
	e.want(http.StatusOK, "POST", "/"+id+"/pause", nil)

	e.rules.keep = ruleRefusal(http.StatusUnprocessableEntity, "test_floor")
	wantRefusal(t, e.want(http.StatusUnprocessableEntity, "POST", "", scheduleRulesBody("too often")), "test_floor")
	wantRefusal(t, e.want(http.StatusUnprocessableEntity, "PATCH", "/"+id, map[string]any{"interval_seconds": 300}), "test_floor")
	wantRefusal(t, e.want(http.StatusUnprocessableEntity, "POST", "/"+id+"/resume", nil), "test_floor")

	e.rules.keep, e.rules.room = nil, ruleRefusal(http.StatusUnprocessableEntity, "test_cap")
	wantRefusal(t, e.want(http.StatusUnprocessableEntity, "POST", "", scheduleRulesBody("one too many")), "test_cap")
	wantRefusal(t, e.want(http.StatusUnprocessableEntity, "POST", "/"+id+"/resume", nil), "test_cap")
	// A change of a schedule that is not active takes no place.
	e.want(http.StatusOK, "PATCH", "/"+id, map[string]any{"description": "paused"})

	items, _ := e.want(http.StatusOK, "GET", "", nil).body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("%d schedules, want only the one the rules allowed", len(items))
	}
	kept := e.want(http.StatusOK, "GET", "/"+id, nil).body
	if kept["interval_seconds"] != float64(600) || kept["state"] != ScheduleStatePaused {
		t.Fatalf("the refused requests changed the schedule: %v", kept)
	}
	for _, verb := range []string{"create", "update", "resume"} {
		if action := "sessions.schedule." + verb + ".routine_policy_denied"; !e.audited(action) {
			t.Errorf("no %s in the audit ledger", action)
		}
	}
}

// Rules that cannot be read allow nothing; pausing and deleting a schedule never wait on them.
func TestUnreadableScheduleRulesFailClosed(t *testing.T) {
	e := newScheduleRulesHarness(t)
	id := e.create("kept")
	for _, unreadable := range []error{ruleRefusal(http.StatusServiceUnavailable, "test_unreadable"), errors.New("no answer")} {
		e.rules.err = unreadable
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"POST", "", scheduleRulesBody("unread")},
			{"PATCH", "/" + id, map[string]any{"interval_seconds": 900}},
			{"POST", "/" + id + "/resume", nil},
			{"POST", "/" + id + "/run-now", nil},
		} {
			if r := e.call(c.method, c.path, c.body); r.code < http.StatusInternalServerError {
				t.Errorf("%v: %s %s = %d %s, want a refusal", unreadable, c.method, c.path, r.code, r.raw)
			}
		}
	}
	if len(e.ctrl.launched) != 0 {
		t.Fatalf("%d sessions started on rules nobody could read", len(e.ctrl.launched))
	}
	e.want(http.StatusOK, "POST", "/"+id+"/pause", nil)
	e.want(http.StatusOK, "DELETE", "/"+id, nil)
}

// A schedule that needs an approval is kept paused, starts nothing, and becomes active with the
// resume that finds the approval given. The approval is for that schedule and that activation:
// a change of what it does, or a pause, needs another.
func TestScheduleWaitsForTheApprovalItsRulesRequire(t *testing.T) {
	e := newScheduleRulesHarness(t)
	e.rules.needsApproval = true
	e.rules.approval = ScheduleApproval{Ref: "approval-1", Status: ScheduleApprovalPending, Detail: "waits"}

	waits := func(r resp) {
		t.Helper()
		approval, _ := r.body["approval"].(map[string]any)
		if r.body["state"] != ScheduleStatePaused || r.body["next_run_at"] != nil || r.body["preview_next_5"] != nil ||
			r.body["awaits_approval"] != true || approval["ref"] != "approval-1" || approval["status"] != ScheduleApprovalPending {
			t.Fatalf("%s, want a paused schedule that says it waits for its approval", r.raw)
		}
	}
	made := e.want(http.StatusCreated, "POST", "", scheduleRulesBody("needs approval"))
	waits(made)
	id, _ := made.body["id"].(string)
	waits(e.want(http.StatusAccepted, "POST", "/"+id+"/resume", nil))
	wantRefusal(t, e.want(http.StatusForbidden, "POST", "/"+id+"/run-now", nil), "test_approval_required")
	if len(e.ctrl.launched) != 0 {
		t.Fatal("a schedule that waits for its approval started a session")
	}

	active := func(r resp) {
		t.Helper()
		if r.body["state"] != ScheduleStateActive || r.body["next_run_at"] == nil || r.body["awaits_approval"] != nil || r.body["approval"] != nil {
			t.Fatalf("%s, want an active schedule that waits for nothing", r.raw)
		}
	}
	e.rules.approval.Status = ScheduleApprovalApproved
	active(e.want(http.StatusOK, "POST", "/"+id+"/resume", nil))

	e.rules.approval.Status = ScheduleApprovalPending
	active(e.want(http.StatusOK, "PATCH", "/"+id, map[string]any{"name": "renamed"}))
	waits(e.want(http.StatusOK, "PATCH", "/"+id, map[string]any{"prompt": "Do something else"}))

	e.rules.approval.Status = ScheduleApprovalApproved
	active(e.want(http.StatusOK, "POST", "/"+id+"/resume", nil))
	e.want(http.StatusOK, "POST", "/"+id+"/pause", nil)
	e.rules.approval.Status = ScheduleApprovalPending
	waits(e.want(http.StatusAccepted, "POST", "/"+id+"/resume", nil)) // The one before it is spent.
	if listed := e.want(http.StatusOK, "GET", "/"+id, nil).body; listed["awaits_approval"] != true || listed["approval"] != nil {
		t.Fatalf("%v, want every read of the schedule to say it waits", listed)
	}

	// Nobody is asked to approve what the rules refuse anyway.
	e.rules.asked, e.rules.room = nil, ruleRefusal(http.StatusUnprocessableEntity, "test_cap")
	e.want(http.StatusUnprocessableEntity, "POST", "/"+id+"/resume", nil)
	if slices.Contains(e.rules.asked, "approval") {
		t.Fatalf("asked %v: an approval for a schedule with no place", e.rules.asked)
	}
	e.rules.room = nil

	// The approvals cannot be reached: the schedule is kept, says so, and is not active.
	e.rules.approveErr = ruleRefusal(http.StatusServiceUnavailable, "test_approvals")
	unasked := e.want(http.StatusCreated, "POST", "", scheduleRulesBody("unasked"))
	if approval, _ := unasked.body["approval"].(map[string]any); unasked.body["state"] != ScheduleStatePaused || approval["status"] != ScheduleApprovalUnavailable {
		t.Fatalf("%s, want a paused schedule whose approval could not be requested", unasked.raw)
	}
}

// Every start, the worker's and the owner's, is judged on the rules as they are then: a
// schedule saved before a rule was set is held to it, and its history says why it did not start.
func TestScheduleRulesHoldEveryStart(t *testing.T) {
	e := newScheduleRulesHarness(t)
	id := e.create("held")
	tenant := e.tenant
	ctx := context.Background()
	sched, err := e.m.getSchedule(ctx, tenant, model.ID(id))
	if err != nil {
		t.Fatal(err)
	}
	early := ruleRefusal(http.StatusTooManyRequests, "test_early")
	early.RetryAfter = 90*time.Second + time.Millisecond
	slots := 0
	for _, c := range []struct {
		name    string
		set     func()
		status  int
		code    string
		outcome string
	}{
		{"what it declares", func() { e.rules.keep = ruleRefusal(http.StatusUnprocessableEntity, "test_floor") }, http.StatusForbidden, "test_floor", ScheduleOutcomeDenied},
		{"its place", func() { e.rules.room = ruleRefusal(http.StatusUnprocessableEntity, "test_cap") }, http.StatusForbidden, "test_cap", ScheduleOutcomeDenied},
		{"its approval", func() { e.rules.needsApproval = true }, http.StatusForbidden, "test_approval_required", ScheduleOutcomeDenied},
		{"too early", func() { e.rules.due = early }, http.StatusTooManyRequests, "test_early", ScheduleOutcomeSkippedRateLimit},
		{"unreadable", func() { e.rules.err = ruleRefusal(http.StatusServiceUnavailable, "test_unreadable") }, http.StatusServiceUnavailable, "test_unreadable", ScheduleOutcomeError},
	} {
		*e.rules = fakeScheduleRules{}
		c.set()
		r := e.want(c.status, "POST", "/"+id+"/run-now", nil)
		wantRefusal(t, r, c.code)
		if c.outcome == ScheduleOutcomeSkippedRateLimit && (r.header.Get("Retry-After") != "91" || r.body["retry_after_seconds"] != float64(91)) {
			t.Errorf("%s: Retry-After %q and %v, want 91", c.name, r.header.Get("Retry-After"), r.body["retry_after_seconds"])
		}
		slots++
		run, err := e.m.ScheduleWorker().executeClaimed(ctx, tenant, sched, model.NewTimestamp(time.Now().Add(time.Duration(slots)*time.Hour)).String())
		if err == nil || run.Outcome != c.outcome || run.Detail != "refused by "+c.code {
			t.Errorf("%s: the worker recorded %q %q (%v), want %q with the rule's reason", c.name, run.Outcome, run.Detail, err, c.outcome)
		}
		// Not the subject here: five refusals in a row pause a schedule.
		*e.rules = fakeScheduleRules{}
		e.want(http.StatusOK, "POST", "/"+id+"/resume", nil)
	}
	if len(e.ctrl.launched) != 0 {
		t.Fatalf("%d sessions started against the rules", len(e.ctrl.launched))
	}
	if !e.audited("sessions.schedule.fire.routine_policy_denied") {
		t.Error("the refused starts are not in the audit ledger")
	}

	// Allowed again, it starts, and the next start is judged on when this one was.
	e.want(http.StatusOK, "POST", "/"+id+"/run-now", nil)
	if len(e.ctrl.launched) != 1 || !e.rules.lastSeen.IsZero() {
		t.Fatalf("%d starts, previous one at %v; want the first one", len(e.ctrl.launched), e.rules.lastSeen)
	}
	e.want(http.StatusOK, "POST", "/"+id+"/run-now", nil)
	if e.rules.lastSeen.IsZero() {
		t.Error("the rules were not told when the schedule last started")
	}
	// The owner's run-now of a paused schedule takes no place among the active ones.
	e.want(http.StatusOK, "POST", "/"+id+"/pause", nil)
	e.rules.asked = nil
	e.want(http.StatusOK, "POST", "/"+id+"/run-now", nil)
	if slices.Contains(e.rules.asked, "place kept") {
		t.Error("a paused schedule was counted among the active ones")
	}
}
