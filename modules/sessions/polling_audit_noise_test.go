// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type pollingAuthzCapture struct {
	mu      sync.Mutex
	records []auth.AuthorizationRecord
}

func (c *pollingAuthzCapture) RecordAuthorization(_ context.Context, record auth.AuthorizationRecord) error {
	c.mu.Lock()
	c.records = append(c.records, record)
	c.mu.Unlock()
	return nil
}

func (c *pollingAuthzCapture) reset() {
	c.mu.Lock()
	c.records = nil
	c.mu.Unlock()
}

func (c *pollingAuthzCapture) snapshot() []auth.AuthorizationRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]auth.AuthorizationRecord, len(c.records))
	copy(out, c.records)
	return out
}

// Idle browser polling (GET /runs, /live, /workspaces, /tools, /provider-profiles,
// /runs/{ref}/queue) must not write authorization_decision / policy_artifact audit
// noise for internal list-filtering or field-redaction probes, while real refusals
// (403) and mutations (POST/PATCH/DELETE) remain recorded.
func TestIdlePollingWritesNoAuthorizationAuditNoise(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	cap := &pollingAuthzCapture{}
	fr := &fakeRunner{initSID: "poll-noise"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	if err := m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m, func(o *api.Options) { o.AuthorizationRecorder = cap })
	authr := auth.NewAuthenticator(h.st, nil)
	m.WorkAuthorizer = auth.NewAuthorizer(nil)
	m.UsePeopleWhoLeft(authr.PeopleWhoLeft)
	m.UseOwnerNames(storeOwnerNames(h.st))

	admin := h.adminLogin()
	tenant := h.createOrg(admin, "poll-noise-org")
	hdr := tenantHdr(tenant)

	// Create a second user (editor) and a third user (viewer) so workspaces and runs
	// include other people's rows and non-admin callers.
	mkUser := func(email, role string) string {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/users", admin, map[string]any{
			"email": email, "password": "memberpass1", "tenant": tenant.String(), "role": role,
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", email, r.code, r.raw)
		}
		l := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": email, "password": "memberpass1"}, nil)
		if l.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, l.code, l.raw)
		}
		return l.body["token"].(string)
	}
	editor := mkUser("editor@poll.test", auth.RoleEditor)
	viewer := mkUser("viewer@poll.test", auth.RoleViewer)

	// Trigger personal folders for all three users + one shared folder + one run.
	for _, tok := range []string{admin, editor, viewer} {
		if r := h.do(http.MethodGet, "/v1/m/sessions/workspaces", tok, hdr); r.code != http.StatusOK {
			t.Fatalf("bootstrap workspaces = %d %s", r.code, r.raw)
		}
	}
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"name": "shared", "root_path": t.TempDir(),
	}, hdr); r.code != http.StatusCreated {
		t.Fatalf("create shared workspace = %d %s", r.code, r.raw)
	}

	adminP, err := authr.Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	editorP, err := authr.Authenticate(t.Context(), editor)
	if err != nil {
		t.Fatal(err)
	}
	dto, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: adminP.Actor(), ActorKind: adminP.ActorKind(),
		queuedCredential: auth.QueuedCredential{UserID: adminP.UserID},
	})
	if err != nil {
		t.Fatal(err)
	}
	editorRun, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: editorP.Actor(), ActorKind: editorP.ActorKind(),
		queuedCredential: auth.QueuedCredential{UserID: editorP.UserID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reset capture after setup; now simulate idle polling by admin, editor, and viewer.
	cap.reset()
	pollPaths := []string{
		"/v1/m/sessions/runs",
		"/v1/m/sessions/live",
		"/v1/m/sessions/workspaces",
		"/v1/m/sessions/tools",
		"/v1/m/sessions/provider-profiles",
	}
	for _, caller := range []struct {
		name, tok string
	}{{"admin", admin}, {"editor", editor}, {"viewer", viewer}} {
		for _, path := range pollPaths {
			r := h.do(http.MethodGet, path, caller.tok, hdr)
			if r.code != http.StatusOK {
				t.Fatalf("%s GET %s = %d %s", caller.name, path, r.code, r.raw)
			}
		}
	}
	for _, tc := range []struct {
		name, tok, ref string
	}{
		{"admin own run", admin, dto.RunRef},
		{"editor own run", editor, editorRun.RunRef},
	} {
		if r := h.do(http.MethodGet, "/v1/m/sessions/runs/"+tc.ref, tc.tok, hdr); r.code != http.StatusOK {
			t.Fatalf("%s GET run = %d %s", tc.name, r.code, r.raw)
		}
		if r := h.do(http.MethodGet, "/v1/m/sessions/runs/"+tc.ref+"/queue", tc.tok, hdr); r.code != http.StatusOK {
			t.Fatalf("%s GET queue = %d %s", tc.name, r.code, r.raw)
		}
	}

	if got := cap.snapshot(); len(got) != 0 {
		for _, rec := range got {
			t.Errorf("unexpected poll authorization record: perm=%s outcome=%v actor=%s resource=%+v",
				rec.Snapshot.Permission, rec.Outcome, rec.Actor, rec.Snapshot.Resource)
		}
		t.Fatalf("idle polling wrote %d authorization_decision records, want 0", len(got))
	}

	// Real security decisions MUST still be recorded:
	// 1. A forbidden write (viewer trying to register a folder -> 403).
	cap.reset()
	refused := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", viewer, map[string]any{
		"name": "forbidden", "root_path": t.TempDir(),
	}, hdr)
	if refused.code != http.StatusForbidden {
		t.Fatalf("viewer POST /workspaces = %d %s, want 403", refused.code, refused.raw)
	}
	if got := cap.snapshot(); len(got) == 0 {
		t.Fatalf("forbidden write recorded 0 authorization decisions, want >= 1")
	}

	// 2. An allowed write (admin registering a folder -> 201).
	cap.reset()
	allowed := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"name": "recorded-write", "root_path": t.TempDir(),
	}, hdr)
	if allowed.code != http.StatusCreated {
		t.Fatalf("admin POST /workspaces = %d %s, want 201", allowed.code, allowed.raw)
	}
	if got := cap.snapshot(); len(got) == 0 {
		t.Fatalf("allowed write recorded 0 authorization decisions, want >= 1")
	}
}

// TestDirectDeniedReadsAndMutationsRecordAuthorizationDecisions proves that while idle
// list polling writes zero noise, every direct entity read refusal (ownedRunRoutes,
// live/stream?run_ref=, live/stream?live_ref=, live/{ref}, live/by-id/{live_ref},
// liveReach point reads) and every check on a mutating route (including permOversightRead
// and finops:spend:read on POST /runs/{ref}/stop) records its authorization decisions.
func TestDirectDeniedReadsAndMutationsRecordAuthorizationDecisions(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	cap := &pollingAuthzCapture{}
	fr := &fakeRunner{initSID: "direct-refusal"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	m.rt.SteerOthers = func() error { return nil }
	h := newHarness(t, m, func(o *api.Options) { o.AuthorizationRecorder = cap })
	authr := auth.NewAuthenticator(h.st, nil)
	az := auth.NewAuthorizer(nil)
	m.WorkAuthorizer = az

	admin := h.adminLogin()
	tenant := h.createOrg(admin, "direct-authz-org")
	hdr := tenantHdr(tenant)

	mkUser := func(email, role string) (string, auth.Principal) {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/users", admin, map[string]any{
			"email": email, "password": "memberpass1", "tenant": tenant.String(), "role": role,
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", email, r.code, r.raw)
		}
		l := h.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": email, "password": "memberpass1"}, nil)
		if l.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, l.code, l.raw)
		}
		tok := l.body["token"].(string)
		p, err := authr.Authenticate(t.Context(), tok)
		if err != nil {
			t.Fatal(err)
		}
		return tok, p
	}
	_, aliceP := mkUser("alice@direct.test", auth.RoleEditor)
	bobTok, bobP := mkUser("bob@direct.test", auth.RoleEditor)

	aliceRun, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: aliceP.Actor(), ActorKind: aliceP.ActorKind(),
		queuedCredential: auth.QueuedCredential{UserID: aliceP.UserID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed two live rows: one linked to Alice's run and one observed-only (empty run_ref)
	// for testing live point reads and liveReach.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var aliceLiveID, observedLiveID model.ID
	if err := h.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(liveKind)
		if err != nil {
			return err
		}
		rec1, err := repo.Create(t.Context(), model.Record{
			colSessionRef: "alice-sess-1", colLiveRunRef: aliceRun.RunRef, colState: stateRunning,
			colInputTokens: int64(0), colOutputTokens: int64(0), colCostMicroUSD: int64(0),
			colEventCount: int64(0), colToolCalls: int64(0), colFirstEventAt: now, colLastEventAt: now,
		})
		if err != nil {
			return err
		}
		aliceLiveID = model.ID(rec1.String(model.ColID))
		rec2, err := repo.Create(t.Context(), model.Record{
			colSessionRef: "observed-only-1", colState: stateRunning,
			colInputTokens: int64(0), colOutputTokens: int64(0), colCostMicroUSD: int64(0),
			colEventCount: int64(0), colToolCalls: int64(0), colFirstEventAt: now, colLastEventAt: now,
		})
		if err != nil {
			return err
		}
		observedLiveID = model.ID(rec2.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	hasPerm := func(recs []auth.AuthorizationRecord, perm auth.Permission) bool {
		for _, r := range recs {
			if r.Snapshot.Permission == perm {
				return true
			}
		}
		return false
	}

	// 1. Every direct GET/SSE read of Alice's run by Bob must return 404 AND record denials.
	directReads := []struct {
		name         string
		path         string
		wantOversite bool
	}{
		{"GET /runs/{ref}", "/v1/m/sessions/runs/" + aliceRun.RunRef, true},
		{"GET /runs/{ref}/queue", "/v1/m/sessions/runs/" + aliceRun.RunRef + "/queue", false},
		{"GET /runs/{ref}/messages", "/v1/m/sessions/runs/" + aliceRun.RunRef + "/messages", false},
		{"GET /runs/{ref}/activity", "/v1/m/sessions/runs/" + aliceRun.RunRef + "/activity", false},
		{"GET /runs/{ref}/events", "/v1/m/sessions/runs/" + aliceRun.RunRef + "/events", false},
		{"GET /runs/{ref}/attach", "/v1/m/sessions/runs/" + aliceRun.RunRef + "/attach?history=1", false},
		{"GET /live/stream?run_ref", "/v1/m/sessions/live/stream?run_ref=" + aliceRun.RunRef, true},
		{"GET /live/stream?live_ref", "/v1/m/sessions/live/stream?live_ref=" + aliceLiveID.String(), true},
		{"GET /live/{ref}", "/v1/m/sessions/live/alice-sess-1", true},
		{"GET /live/by-id/{live_ref}", "/v1/m/sessions/live/by-id/" + aliceLiveID.String(), true},
	}
	for _, tc := range directReads {
		cap.reset()
		r := h.do(http.MethodGet, tc.path, bobTok, hdr)
		if r.code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", tc.name, r.code, r.raw)
		}
		recs := cap.snapshot()
		if !hasPerm(recs, permRunAdmin) {
			t.Errorf("%s recorded %d decisions (%+v), want sessions:run:admin refusal", tc.name, len(recs), recs)
		}
		if tc.wantOversite && !hasPerm(recs, permOversightRead) {
			t.Errorf("%s recorded %d decisions, want sessions:oversight:read refusal", tc.name, len(recs))
		}
	}

	// 2. Mutating POST /runs/{ref}/stop must record stop:write, spend:read, run:admin, and oversight:read.
	cap.reset()
	stopResp := h.do(http.MethodPost, "/v1/m/sessions/runs/"+aliceRun.RunRef+"/stop", bobTok, hdr)
	if stopResp.code != http.StatusNotFound {
		t.Errorf("POST /runs/{ref}/stop = %d %s, want 404", stopResp.code, stopResp.raw)
	}
	stopRecs := cap.snapshot()
	for _, perm := range []auth.Permission{permRunStop, permSpendRead, permRunAdmin, permOversightRead} {
		if !hasPerm(stopRecs, perm) {
			t.Errorf("POST /runs/{ref}/stop missing authorization record for %s (got %d records)", perm, len(stopRecs))
		}
	}

	// 3. liveReach point reads (ReachesObservedSessionFor, ReplayTimelineFor) record denials,
	//    while list sampling (SampleLiveFor) remains silent.
	recCtx := auth.WithAuthorizationRecording(t.Context(), func(rec auth.AuthorizationRecord) {
		_ = cap.RecordAuthorization(t.Context(), rec)
	})
	bobReader := SessionReader{
		Principal: bobP,
		Admits: func(ctx context.Context, perm auth.Permission, res auth.ResourceAttrs) bool {
			return az.Authorize(ctx, auth.Request{Principal: bobP, Tenant: tenant, Permission: perm, Resource: res}).Allow
		},
	}
	cap.reset()
	reached, err := m.ReachesObservedSessionFor(recCtx, tenant, bobReader, "", observedLiveID.String())
	if err != nil || reached {
		t.Fatalf("ReachesObservedSessionFor = (%v, %v), want (false, nil)", reached, err)
	}
	if !hasPerm(cap.snapshot(), permRunAdmin) {
		t.Errorf("ReachesObservedSessionFor direct refusal recorded 0 sessions:run:admin decisions")
	}

	cap.reset()
	_, found, err := m.ReplayTimelineFor(recCtx, tenant, bobReader, "", observedLiveID.String(), 10)
	if err != nil || found {
		t.Fatalf("ReplayTimelineFor = (%v, %v), want (false, nil)", found, err)
	}
	if !hasPerm(cap.snapshot(), permRunAdmin) {
		t.Errorf("ReplayTimelineFor direct refusal recorded 0 sessions:run:admin decisions")
	}

	cap.reset()
	if _, err := m.SampleLiveFor(recCtx, tenant, bobReader, LiveSampleQuery{Limit: 10}); err != nil {
		t.Fatalf("SampleLiveFor: %v", err)
	}
	if got := cap.snapshot(); len(got) != 0 {
		t.Errorf("SampleLiveFor list filter recorded %d decisions, want 0", len(got))
	}
}
