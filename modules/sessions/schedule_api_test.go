// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

func TestScheduleAPICRUDOwnershipAndRunNow(t *testing.T) {
	m := New()
	ctrl := newFakeScheduleRunController()
	m.ScheduleRunController = ctrl
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	h := newHarness(t, m, func(opts *api.Options) {
		opts.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	alice := h.userToken(admin, tenant, "alice@acme.com", auth.RoleEditor)
	bob := h.userToken(admin, tenant, "bob@acme.com", auth.RoleEditor)
	hdr := tenantHdr(tenant)

	// Reject remote run_on below Business with 403 edition_required naming Business.
	r := h.doJSON("POST", "/v1/m/sessions/schedules", alice, map[string]any{
		"name":             "remote-job",
		"workspace_ref":    "ws-1",
		"driver":           "claude",
		"prompt":           "Run remotely",
		"schedule_kind":    "interval",
		"interval_seconds": 600,
		"run_on":           "node-2",
	}, hdr)
	if r.code != http.StatusForbidden {
		t.Fatalf("run_on create = %d %s, want 403", r.code, r.raw)
	}
	errObj, _ := r.body["error"].(map[string]any)
	if errObj["code"] != "edition_required" || errObj["edition"] != license.EditionBusiness {
		t.Fatalf("run_on error = %s, want edition_required naming business", r.raw)
	}

	// Create schedule as Alice.
	r = h.doJSON("POST", "/v1/m/sessions/schedules", alice, map[string]any{
		"name":           "daily-digest",
		"description":    "Morning repository digest",
		"workspace_ref":  "ws-1",
		"driver":         "claude",
		"prompt":         "Summarize open PRs",
		"schedule_kind":  "cron",
		"cron_expr":      "0 8 * * 1,2,3,4,5",
		"timezone":       "Europe/Madrid",
		"overlap_policy": "skip",
	}, hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("create = %d %s, want 201", r.code, r.raw)
	}
	schedID, _ := r.body["id"].(string)
	if schedID == "" || r.body["state"] != ScheduleStateActive || r.body["next_run_at"] == "" {
		t.Fatalf("unexpected create response: %s", r.raw)
	}
	if preview, _ := r.body["preview_next_5"].([]any); len(preview) != 5 {
		t.Fatalf("preview_next_5 = %v, want 5 entries", r.body["preview_next_5"])
	}

	// List as Alice returns 1; list as Bob returns 0 (ownership isolation).
	r = h.do("GET", "/v1/m/sessions/schedules", alice, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("alice list = %d %s", r.code, r.raw)
	}
	if items, _ := r.body["items"].([]any); len(items) != 1 {
		t.Fatalf("alice list items = %d, want 1", len(items))
	}
	r = h.do("GET", "/v1/m/sessions/schedules", bob, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("bob list = %d %s", r.code, r.raw)
	}
	if items, _ := r.body["items"].([]any); len(items) != 0 {
		t.Fatalf("bob list items = %d, want 0", len(items))
	}
	// Bob cannot read or mutate Alice's schedule (concealed as 404).
	if r := h.do("GET", "/v1/m/sessions/schedules/"+schedID, bob, hdr); r.code != http.StatusNotFound {
		t.Fatalf("bob get alice schedule = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/pause", bob, hdr); r.code != http.StatusNotFound {
		t.Fatalf("bob pause alice schedule = %d %s, want 404", r.code, r.raw)
	}

	// PATCH schedule as Alice.
	r = h.doJSON("PATCH", "/v1/m/sessions/schedules/"+schedID, alice, map[string]any{
		"overlap_policy": "cancel_previous",
		"description":    "Updated morning digest",
	}, hdr)
	if r.code != http.StatusOK || r.body["overlap_policy"] != ScheduleOverlapCancelPrevious {
		t.Fatalf("patch = %d %s, want 200 with cancel_previous", r.code, r.raw)
	}

	// Run-now triggers immediately and records run history.
	r = h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/run-now", alice, hdr)
	if r.code != http.StatusOK || r.body["outcome"] != ScheduleOutcomeLaunched {
		t.Fatalf("run-now = %d %s, want 200 launched", r.code, r.raw)
	}
	r = h.do("GET", "/v1/m/sessions/schedules/"+schedID+"/runs", alice, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("runs = %d %s", r.code, r.raw)
	}
	if items, _ := r.body["items"].([]any); len(items) != 1 {
		t.Fatalf("runs items = %d, want 1", len(items))
	}

	// Pause, verify paused, resume, verify active, then delete.
	r = h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/pause", alice, hdr)
	if r.code != http.StatusOK || r.body["state"] != ScheduleStatePaused {
		t.Fatalf("pause = %d %s, want 200 paused", r.code, r.raw)
	}
	r = h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/resume", alice, hdr)
	if r.code != http.StatusOK || r.body["state"] != ScheduleStateActive {
		t.Fatalf("resume = %d %s, want 200 active", r.code, r.raw)
	}
	r = h.do("DELETE", "/v1/m/sessions/schedules/"+schedID, alice, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("delete = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/schedules/"+schedID, alice, hdr); r.code != http.StatusNotFound {
		t.Fatalf("get after delete = %d %s, want 404", r.code, r.raw)
	}
}

func TestScheduleAPIRule25EditionGates(t *testing.T) {
	m := New()
	ctrl := newFakeScheduleRunController()
	m.ScheduleRunController = ctrl
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	var liveEdition atomic.Value
	liveEdition.Store(license.EditionEngineer)

	h := newHarness(t, m, func(opts *api.Options) {
		opts.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(liveEdition.Load().(string), method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	user := h.userToken(admin, tenant, "dev@acme.com", auth.RoleEditor)
	hdr := tenantHdr(tenant)

	// Under Engineer: create schedule and trigger one run so stored data exists.
	r := h.doJSON("POST", "/v1/m/sessions/schedules", user, map[string]any{
		"name":             "nightly-audit",
		"workspace_ref":    "ws-1",
		"driver":           "claude",
		"prompt":           "Run dependency audit",
		"schedule_kind":    "interval",
		"interval_seconds": 3600,
	}, hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("engineer create = %d %s, want 201", r.code, r.raw)
	}
	schedID, _ := r.body["id"].(string)
	if r := h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/run-now", user, hdr); r.code != http.StatusOK {
		t.Fatalf("engineer run-now = %d %s, want 200", r.code, r.raw)
	}

	// Simulate license downgrade / lapse to Community (Rule 2.5).
	for _, degraded := range []string{license.EditionCommunity, ""} {
		liveEdition.Store(degraded)

		// Writes / new work must be refused with 403 edition_required naming Engineer.
		for _, tc := range []struct {
			name, method, path string
			body               any
		}{
			{"create", "POST", "/v1/m/sessions/schedules", map[string]any{
				"name": "blocked", "workspace_ref": "ws-1", "driver": "claude",
				"prompt": "x", "schedule_kind": "interval", "interval_seconds": 300,
			}},
			{"patch", "PATCH", "/v1/m/sessions/schedules/" + schedID, map[string]any{"description": "edit"}},
			{"resume", "POST", "/v1/m/sessions/schedules/" + schedID + "/resume", nil},
			{"run-now", "POST", "/v1/m/sessions/schedules/" + schedID + "/run-now", nil},
		} {
			var res resp
			if tc.body != nil {
				res = h.doJSON(tc.method, tc.path, user, tc.body, hdr)
			} else {
				res = h.do(tc.method, tc.path, user, hdr)
			}
			if res.code != http.StatusForbidden {
				t.Errorf("edition=%q %s (%s %s) = %d %s, want 403", degraded, tc.name, tc.method, tc.path, res.code, res.raw)
				continue
			}
			errObj, _ := res.body["error"].(map[string]any)
			if errObj["code"] != "edition_required" || errObj["edition"] != license.EditionEngineer || errObj["capability"] != "channels" {
				t.Errorf("edition=%q %s error = %s, want edition_required (engineer/channels)", degraded, tc.name, res.raw)
			}
		}

		// Rule 2.5: GET list, GET detail, GET runs, and POST pause stay OPEN below Engineer.
		if res := h.do("GET", "/v1/m/sessions/schedules", user, hdr); res.code != http.StatusOK {
			t.Errorf("edition=%q GET list = %d %s, want 200", degraded, res.code, res.raw)
		}
		if res := h.do("GET", "/v1/m/sessions/schedules/"+schedID, user, hdr); res.code != http.StatusOK {
			t.Errorf("edition=%q GET detail = %d %s, want 200", degraded, res.code, res.raw)
		}
		if res := h.do("GET", "/v1/m/sessions/schedules/"+schedID+"/runs", user, hdr); res.code != http.StatusOK {
			t.Errorf("edition=%q GET runs = %d %s, want 200", degraded, res.code, res.raw)
		}
		if res := h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/pause", user, hdr); res.code != http.StatusOK || res.body["state"] != ScheduleStatePaused {
			t.Errorf("edition=%q POST pause = %d %s, want 200 paused", degraded, res.code, res.raw)
		}
	}

	// Rule 2.5: DELETE stays OPEN below Engineer so owners can remove stored schedules.
	liveEdition.Store(license.EditionCommunity)
	if res := h.do("DELETE", "/v1/m/sessions/schedules/"+schedID, user, hdr); res.code != http.StatusOK {
		t.Fatalf("community DELETE = %d %s, want 200", res.code, res.raw)
	}
}

func TestScheduleAPIAdminCannotImpersonateOwnerAndAgentIdentityRefused(t *testing.T) {
	m := New()
	ctrl := newFakeScheduleRunController()
	m.ScheduleRunController = ctrl
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	h := newHarness(t, m, func(opts *api.Options) {
		opts.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	alice := h.userToken(admin, tenant, "alice@acme.com", auth.RoleEditor)
	tenantAdmin := h.userToken(admin, tenant, "tenant-admin@acme.com", auth.RoleAdmin)
	hdr := tenantHdr(tenant)

	// Alice creates her own schedule.
	r := h.doJSON("POST", "/v1/m/sessions/schedules", alice, map[string]any{
		"name":             "alice-job",
		"workspace_ref":    "ws-1",
		"driver":           "claude",
		"prompt":           "Run alice check",
		"schedule_kind":    "interval",
		"interval_seconds": 600,
	}, hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("alice create = %d %s, want 201", r.code, r.raw)
	}
	schedID, _ := r.body["id"].(string)

	// Admin CAN inspect (?owner=all, GET detail, GET runs) and pause Alice's schedule.
	if res := h.do("GET", "/v1/m/sessions/schedules?owner=all", tenantAdmin, hdr); res.code != http.StatusOK {
		t.Fatalf("admin list all = %d %s, want 200", res.code, res.raw)
	}
	if res := h.do("GET", "/v1/m/sessions/schedules/"+schedID, tenantAdmin, hdr); res.code != http.StatusOK {
		t.Fatalf("admin get = %d %s, want 200", res.code, res.raw)
	}
	if res := h.do("GET", "/v1/m/sessions/schedules/"+schedID+"/runs", tenantAdmin, hdr); res.code != http.StatusOK {
		t.Fatalf("admin runs = %d %s, want 200", res.code, res.raw)
	}

	// Admin CANNOT PATCH, run-now, or resume another user's schedule (403 Forbidden).
	if res := h.doJSON("PATCH", "/v1/m/sessions/schedules/"+schedID, tenantAdmin, map[string]any{
		"prompt": "Injected prompt",
	}, hdr); res.code != http.StatusForbidden {
		t.Fatalf("admin PATCH alice schedule = %d %s, want 403", res.code, res.raw)
	}
	if res := h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/run-now", tenantAdmin, hdr); res.code != http.StatusForbidden {
		t.Fatalf("admin run-now alice schedule = %d %s, want 403", res.code, res.raw)
	}
	if res := h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/pause", tenantAdmin, hdr); res.code != http.StatusOK || res.body["state"] != ScheduleStatePaused {
		t.Fatalf("admin pause alice schedule = %d %s, want 200 paused", res.code, res.raw)
	}
	if res := h.do("POST", "/v1/m/sessions/schedules/"+schedID+"/resume", tenantAdmin, hdr); res.code != http.StatusForbidden {
		t.Fatalf("admin resume alice schedule = %d %s, want 403", res.code, res.raw)
	}

	// Admin CAN delete another user's schedule for emergency cleanup.
	if res := h.do("DELETE", "/v1/m/sessions/schedules/"+schedID, tenantAdmin, hdr); res.code != http.StatusOK {
		t.Fatalf("admin delete alice schedule = %d %s, want 200", res.code, res.raw)
	}

	// Narrowed agent credentials (AgentIdentity != "") MUST be refused with 403 on create, PATCH, resume, and run-now.
	agentMC := api.ModuleContext{
		Tenant: tenant,
		Principal: auth.Principal{
			Kind:          auth.KindUser,
			UserID:        model.NewID(),
			AgentIdentity: "agent-narrowed-1",
		},
	}
	for _, tc := range []struct {
		name    string
		method  string
		path    string
		body    string
		handler func(http.ResponseWriter, *http.Request, api.ModuleContext)
	}{
		{"create", http.MethodPost, "/schedules", `{"name":"x"}`, m.handleCreateSchedule},
		{"patch", http.MethodPatch, "/schedules/" + schedID, `{"description":"x"}`, m.handleUpdateSchedule},
		{"resume", http.MethodPost, "/schedules/" + schedID + "/resume", "", m.handleResumeSchedule},
		{"run-now", http.MethodPost, "/schedules/" + schedID + "/run-now", "", m.handleRunNowSchedule},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		tc.handler(rec, req, agentMC)
		if rec.Code != http.StatusForbidden {
			t.Errorf("agent %s = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
	}
}

// TestAScheduleNamesAProviderProfileItsOwnerCanUse: a provider_ref of another kind, or of
// somebody else's profile, was stored and failed only when the schedule fired.
func TestAScheduleNamesAProviderProfileItsOwnerCanUse(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	alice := h.userToken(admin, tenant, "alice@acme.com", auth.RoleEditor)
	hdr := tenantHdr(tenant)

	body := func(ref string) map[string]any {
		return map[string]any{
			"name": "nightly " + ref, "workspace_ref": "ws-1", "driver": "claude", "prompt": "say hello",
			"schedule_kind": "cron", "cron_expr": "0 3 * * *", "provider_ref": ref,
		}
	}
	first := h.doJSON("POST", "/v1/m/sessions/schedules", alice, body(""), hdr)
	aliceID, _ := first.body["owner_user_id"].(string)
	if first.code != http.StatusCreated || aliceID == "" {
		t.Fatalf("create without a profile = %d %s, want 201", first.code, first.raw)
	}
	m.UseExecutionEnvironmentRef(testEnvRef)
	owned := func(owner string) string {
		ref := mustCreateProfile(t, m, tenant, CreateProfileInput{
			Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "login of " + owner,
		}).Ref
		setProfileOwner(t, m, tenant, ref, owner)
		return ref
	}
	hers, theirs := owned(aliceID), owned(model.NewID().String())

	bad := map[string]string{
		"a provider, not a profile":   "prv_01a",
		"a profile that is not there": profileRefPrefix + model.NewID().String(),
		"another person's profile":    theirs,
	}
	for name, ref := range bad {
		r := h.doJSON("POST", "/v1/m/sessions/schedules", alice, body(ref), hdr)
		if r.code != http.StatusBadRequest || !strings.Contains(r.raw, "provider_ref") {
			t.Errorf("create with %s = %d %s, want 400 that names provider_ref", name, r.code, r.raw)
		}
	}
	r := h.do("GET", "/v1/m/sessions/schedules", alice, hdr)
	if items, _ := r.body["items"].([]any); r.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("a refused schedule was stored: %d %s", r.code, r.raw)
	}

	r = h.doJSON("POST", "/v1/m/sessions/schedules", alice, body(hers), hdr)
	id, _ := r.body["id"].(string)
	if r.code != http.StatusCreated || r.body["provider_ref"] != hers {
		t.Fatalf("create with her own profile = %d %s, want 201", r.code, r.raw)
	}
	for name, ref := range bad {
		if r := h.doJSON("PATCH", "/v1/m/sessions/schedules/"+id, alice, map[string]any{"provider_ref": ref}, hdr); r.code != http.StatusBadRequest {
			t.Errorf("edit to %s = %d %s, want 400", name, r.code, r.raw)
		}
	}
	for _, patch := range []map[string]any{{"provider_ref": hers, "description": "same"}, {"provider_ref": ""}} {
		if r := h.doJSON("PATCH", "/v1/m/sessions/schedules/"+id, alice, patch, hdr); r.code != http.StatusOK {
			t.Errorf("edit %v = %d %s, want 200", patch, r.code, r.raw)
		}
	}

	// One stored before this was checked keeps its other settings editable.
	sid, _ := model.ParseID(id)
	stale := "prv_01a"
	if _, err := m.updateSchedule(context.Background(), tenant, sid, "user:x", model.ActorUser, UpdateScheduleInput{ProviderRef: &stale}); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON("PATCH", "/v1/m/sessions/schedules/"+id, alice, map[string]any{"provider_ref": stale, "description": "kept"}, hdr); r.code != http.StatusOK {
		t.Errorf("edit of a schedule with a stored bad ref = %d %s, want 200", r.code, r.raw)
	}
}
