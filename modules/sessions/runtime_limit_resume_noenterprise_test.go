// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Continuing a session after its usage limit resets is part of a person's own limits,
// Olivares AI Engineer (key usage). The Community build refuses each
// way to turn it on with the usage row's refusal, and keeps every way to turn it off: the
// setting set to off, a scheduled resume canceled, a plain resume. The licensed build's
// answers are runtime_limit_resume_enterprise_test.go's.

const limitResumeRefusalSentence = "Usage and limit management is part of Olivares AI Engineer."

// wantLimitResumeRefusal fails unless r is the usage row's refusal: 403 edition_required
// naming Engineer, capability usage.
func wantLimitResumeRefusal(t *testing.T, what string, r resp) {
	t.Helper()
	e, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != "engineer" ||
		e["capability"] != "usage" || e["message"] != limitResumeRefusalSentence {
		t.Fatalf("%s in Community = %d %s; want 403 edition_required naming Engineer, capability usage", what, r.code, r.raw)
	}
}

// storeAutomaticLimitResume stores the automatic setting turned on for user, as a server
// upgraded from a build that offered it holds it. It writes as the engine does
// (handleSetLimitResumeSettings): the owner column names an account, so the store admits the
// row only in a transaction that pinned that account's authority (auth.FencedWrite).
func storeAutomaticLimitResume(t *testing.T, h *harness, tenant model.TenantID, user model.ID) {
	t.Helper()
	ctx := context.Background()
	mutate := func(write func(store.Scope) error) error { return h.m.Data.Mutate(ctx, tenant, write) }
	if err := auth.FencedWrite(ctx, h.m.Standing, tenant, []model.ID{user}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext(limitResumeSettingsKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(context.Background(), model.Record{colLimitResumeOwner: user.String(), colLimitResumeAutomatic: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The Community twin answers the refusal the route gate gives for the usage row, so the two
// never say different things.
func TestCommunityLimitResumeEditionIsTheUsageRefusal(t *testing.T) {
	var refusal *api.EditionRequiredError
	if err := limitResumeEdition(); !errors.As(err, &refusal) || refusal.Edition != license.EditionEngineer ||
		refusal.Capability != "usage" || refusal.Error() != limitResumeRefusalSentence {
		t.Fatalf("limitResumeEdition() in Community = %v; want the usage row's refusal naming Engineer", err)
	}
}

func TestCommunityRefusesTurningAutomaticResumeOnAndKeepsItRemovable(t *testing.T) {
	m := New()
	m.log = slog.Default()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "limit-community")
	path := "/v1/m/sessions/limit-resume-settings"

	if r := h.do("GET", path, admin, tenantHdr(tenant)); r.code != 200 || r.body["automatic"] != false {
		t.Fatalf("default=%d %s", r.code, r.raw)
	}
	wantLimitResumeRefusal(t, "PUT automatic true", h.doJSON("PUT", path, admin, map[string]any{"automatic": true}, tenantHdr(tenant)))
	if r := h.do("GET", path, admin, tenantHdr(tenant)); r.code != 200 || r.body["automatic"] != false {
		t.Fatalf("a refused setting was stored: %d %s", r.code, r.raw)
	}
	if r := h.doJSON("PUT", path, admin, map[string]any{"automatic": false}, tenantHdr(tenant)); r.code != 200 || r.body["automatic"] != false {
		t.Fatalf("turning it off=%d %s", r.code, r.raw)
	}
	// A setting stored before stays readable and is removed by turning it off.
	p, err := auth.NewAuthenticator(h.st, nil).Authenticate(context.Background(), admin)
	if err != nil || p.UserID.IsZero() {
		t.Fatalf("admin principal = %q, %v", p.UserID, err)
	}
	storeAutomaticLimitResume(t, h, tenant, p.UserID)
	if r := h.do("GET", path, admin, tenantHdr(tenant)); r.code != 200 || r.body["automatic"] != true {
		t.Fatalf("the stored setting is not readable: %d %s", r.code, r.raw)
	}
	if r := h.doJSON("PUT", path, admin, map[string]any{"automatic": false}, tenantHdr(tenant)); r.code != 200 || r.body["automatic"] != false {
		t.Fatalf("turning a stored setting off=%d %s", r.code, r.raw)
	}
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(limitResumeSettingsKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(context.Background(), model.Query{Limit: 1})
		if len(rows) != 0 {
			t.Error("turning the setting off left its row")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The body is validated before the edition is asked.
	if r := h.doJSON("PUT", path, admin, map[string]any{}, tenantHdr(tenant)); r.code != 400 {
		t.Fatalf("missing choice=%d %s", r.code, r.raw)
	}
}

func TestCommunityRefusesResumeAtResetAndKeepsCancelAndPlainResume(t *testing.T) {
	ctx := context.Background()
	clock := &limitResumeClock{at: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)}
	runner := &fakeRunner{initSID: "community-limit-conversation"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithClock(clock))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "limit-community-resume")
	issuer := auth.NewAuthenticator(h.st, nil)
	m.WorkAuthorizer = auth.NewAuthorizer(nil)
	m.QueuedCredentialCapture = issuer.BindQueuedCredential
	m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, c)
	}
	p, err := issuer.Authenticate(ctx, admin)
	if err != nil || p.UserID.IsZero() {
		t.Fatalf("admin principal = %q, %v", p.UserID, err)
	}
	// The automatic setting stored before: in the licensed build the sweep schedules a resume
	// for it (TestUsageLimitAutomaticSchedulesAndUserActionsCancel).
	storeAutomaticLimitResume(t, h, tenant, p.UserID)

	created := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant), "transport": "stream-json"}, tenantHdr(tenant))
	if created.code != 201 {
		t.Fatalf("create=%d %s", created.code, created.raw)
	}
	ref := created.body["run_ref"].(string)
	path := "/v1/m/sessions/runs/" + ref
	reset := clock.at.Add(time.Hour)
	frame, _ := json.Marshal(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "resetsAt": reset.Unix()}})
	runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: frame}
	runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","is_error":true,"api_error":"usage_limit_reached"}`)}
	waitFor(t, "the recorded usage limit", func() bool { d, _ := m.getRun(ctx, tenant, ref); return d.Limit != nil })

	// Scheduling the resume for the reset is refused, and nothing is scheduled.
	wantLimitResumeRefusal(t, "POST resume at_reset", h.doJSON("POST", path+"/resume", admin, map[string]any{"at_reset": true}, tenantHdr(tenant)))
	if d, err := m.getRun(ctx, tenant, ref); err != nil || d.ResumeAt != "" {
		t.Fatalf("a refused at_reset scheduled a resume: %+v %v", d, err)
	}
	// The sweep schedules nothing for the stored setting.
	m.sweepLimitResumes(ctx, []model.TenantID{tenant})
	if d, err := m.getRun(ctx, tenant, ref); err != nil || d.ResumeAt != "" {
		t.Fatalf("the sweep scheduled a resume for a setting Community does not honor: %+v %v", d, err)
	}

	// The run can be scheduled (the engine's own scheduler, as a resume stored before an
	// upgrade is), so the two answers above are the edition's, not the run's. Canceling that
	// stored resume stays open.
	credential, _ := auth.QueuedCredentialFrom(p)
	if _, err := m.scheduleLimitResume(ctx, tenant, ref, p, credential); err != nil {
		t.Fatalf("the run cannot be scheduled at all: %v", err)
	}
	if d, err := m.getRun(ctx, tenant, ref); err != nil || d.ResumeAt == "" {
		t.Fatalf("scheduled resume missing: %+v %v", d, err)
	}
	// Even with a pre-scheduled resume_at past due, Community sweep and resumeLimitedRun
	// must NOT auto-resume the run.
	beforeLaunches := launchCount(runner)
	clock.mu.Lock()
	clock.at = reset.Add(10 * time.Second)
	clock.mu.Unlock()
	m.sweepLimitResumes(ctx, []model.TenantID{tenant})
	if got := launchCount(runner); got != beforeLaunches {
		t.Fatalf("Community sweep auto-resumed pre-scheduled run: launches=%d want=%d", got, beforeLaunches)
	}
	row, err := m.loadRun(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	var refusal *api.EditionRequiredError
	if err := m.resumeLimitedRun(ctx, tenant, row); !errors.As(err, &refusal) || refusal.Edition != license.EditionEngineer {
		t.Fatalf("Community resumeLimitedRun = %v, want Engineer EditionRequiredError", err)
	}
	if r := h.doJSON("POST", path+"/resume", admin, map[string]any{"cancel_reset": true}, tenantHdr(tenant)); r.code != 200 {
		t.Fatalf("canceling a scheduled resume in Community=%d %s; want 200", r.code, r.raw)
	}
	if d, err := m.getRun(ctx, tenant, ref); err != nil || d.ResumeAt != "" {
		t.Fatalf("cancel left the scheduled resume: %+v %v", d, err)
	}

	// A plain resume, with no reset choice, stays open.
	if r := h.doJSON("POST", path+"/resume", admin, nil, tenantHdr(tenant)); r.code != 200 {
		t.Fatalf("a plain resume in Community=%d %s; want 200", r.code, r.raw)
	}
}
