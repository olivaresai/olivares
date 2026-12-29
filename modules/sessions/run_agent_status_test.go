// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func mintPeerSessionPrincipal(t *testing.T, x *peerOwnerFixture, owner auth.Principal, runRef string) auth.Principal {
	t.Helper()
	ctx := t.Context()
	live, ok := x.f.h.m.rt.getLive(x.f.tenant, runRef)
	if !ok {
		t.Fatalf("run %s has no supervised process", runRef)
	}
	authr := auth.NewAuthenticator(x.f.h.st, nil)
	issuer := auth.NewSessionCredentials(authr, func(context.Context, auth.SessionScope) error { return nil })
	bearer, err := issuer.Mint(ctx, owner, auth.SessionScope{
		TenantID:    x.f.tenant,
		WorkspaceID: x.f.workspace,
		FolderRef:   "test-folder",
		FolderPath:  live.companion.Dir,
		SessionRef:  live.claim.SID,
		RunRef:      runRef,
		AgentRef:    live.agentRef,
		Holder:      live.claim.Holder,
		Fence:       live.claim.Fence,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := issuer.Authenticate(ctx, bearer)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func loadStoredRunAgentStatus(t *testing.T, m *Module, tenant model.TenantID, runRef string) RunAgentStatus {
	t.Helper()
	rec, err := m.loadRun(api.EngineAuthority(t.Context()), tenant, runRef)
	if err != nil {
		t.Fatalf("loadRun(%s): %v", runRef, err)
	}
	return RunAgentStatusFromRecord(rec)
}

type failNextMutateData struct {
	base     api.ModuleData
	failNext atomic.Bool
}

func (f *failNextMutateData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return f.base.View(ctx, tenant, fn)
}

func (f *failNextMutateData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if f.failNext.CompareAndSwap(true, false) {
		return errors.New("injected transient database write error")
	}
	return f.base.Mutate(ctx, tenant, fn)
}

func TestSetRunAgentStatusOwnSessionLedgerAndEngineStateUnchanged(t *testing.T) {
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	clk := &testClock{now: now}
	x := newPeerOwnerFixture(t, false, WithClock(clk))
	m, tenant := x.f.h.m, x.f.tenant
	ctx := t.Context()

	beforeRec, err := m.loadRun(ctx, tenant, x.f.run)
	if err != nil {
		t.Fatal(err)
	}
	beforeState := m.deriveRunState(beforeRec)

	got, err := m.SetRunAgentStatus(ctx, tenant, x.session, "  running\tpackage\ntests\x07\u200b  ", "testing")
	if err != nil {
		t.Fatalf("SetRunAgentStatus: %v", err)
	}
	wantTS := model.NewTimestamp(now).String()
	if got.RunRef != x.f.run || got.StatusLine != "running package tests" || got.Phase != "testing" || got.UpdatedAt != wantTS {
		t.Fatalf("unexpected status result: got %+v, want UpdatedAt=%q", got, wantTS)
	}

	readBack := loadStoredRunAgentStatus(t, m, tenant, x.f.run)
	if readBack.StatusLine != "running package tests" || readBack.Phase != "testing" || readBack.UpdatedAt != got.UpdatedAt {
		t.Fatalf("stored status mismatch: got %+v, want %+v", readBack, got)
	}

	afterRec, err := m.loadRun(ctx, tenant, x.f.run)
	if err != nil {
		t.Fatal(err)
	}
	if afterRec.String(colState) != beforeRec.String(colState) || m.deriveRunState(afterRec) != beforeState {
		t.Fatalf("engine state altered by agent status: stored %q->%q derived %q->%q",
			beforeRec.String(colState), afterRec.String(colState), beforeState, m.deriveRunState(afterRec))
	}

	// Verify run_event persistence and signed audit ledger entry.
	var runEvents []model.Record
	if err := x.f.h.st.View(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(runEventKind)
		if rerr != nil {
			return rerr
		}
		rows, _, rerr := repo.List(ctx, model.Query{
			Filters: []model.Filter{eq(colEvRunRef, x.f.run), eq(colEvEvent, eventAgentStatus)},
			Limit:   10,
		})
		runEvents = rows
		return rerr
	}); err != nil {
		t.Fatal(err)
	}
	if len(runEvents) != 1 || runEvents[0].String(colEvDetail) != "testing: running package tests" {
		t.Fatalf("expected 1 agent_status run_event, got %d (%+v)", len(runEvents), runEvents)
	}
	audits := agentAudit(t, x.f.h.st, tenant, "sessions.run.agent_status")
	if len(audits) != 1 {
		t.Fatalf("expected 1 signed audit entry for sessions.run.agent_status, got %d", len(audits))
	}
}

func TestSetRunAgentStatusRefusesCrossSessionAndNonSessionCredentials(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, ana := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	ctx := t.Context()

	// 1. Ordinary user/API principals (not an issued session token) cannot set status.
	for name, p := range map[string]auth.Principal{"luis-user": luis, "ana-user": ana} {
		if _, err := m.SetRunAgentStatus(ctx, tenant, p, "forged status", "editing"); agentStatus(err) != http.StatusForbidden {
			t.Fatalf("%s SetRunAgentStatus = %v (code %d), want 403", name, err, agentStatus(err))
		}
	}

	// 2. Cross-tenant call with an issued session token is refused.
	otherTenant := model.TenantID(model.NewID())
	if _, err := m.SetRunAgentStatus(ctx, otherTenant, x.session, "wrong tenant", "editing"); agentStatus(err) != http.StatusForbidden {
		t.Fatalf("cross-tenant SetRunAgentStatus = %v (code %d), want 403", err, agentStatus(err))
	}

	// 3. Forged / swapped target run_ref (same owner peer session OR another user's session)
	// fails claim SID/fence binding and never alters the other session.
	for name, targetRun := range map[string]string{"same-owner-peer": x.luisPeer, "other-person-run": x.anaRun} {
		tampered := x.session
		tampered.SessionRunRef = targetRun
		_, err := m.SetRunAgentStatus(ctx, tenant, tampered, "hijacked status", "editing")
		if code := agentStatus(err); code != http.StatusForbidden && code != http.StatusUnauthorized {
			t.Fatalf("%s tampered run_ref = %v (code %d), want 401/403", name, err, code)
		}
		otherStatus := loadStoredRunAgentStatus(t, m, tenant, targetRun)
		if otherStatus.StatusLine != "" || otherStatus.Phase != "" {
			t.Fatalf("%s status modified by foreign credential: %+v", name, otherStatus)
		}
	}

	// 4. Stale fence on the session's own run is refused.
	staleFence := x.session
	staleFence.SessionFence = x.session.SessionFence + 99
	if _, err := m.SetRunAgentStatus(ctx, tenant, staleFence, "stale generation", "editing"); err == nil {
		t.Fatal("stale session fence unexpectedly succeeded")
	}
}

func TestSetRunAgentStatusValidationBoundsAndRateLimit(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC)
	clk := &testClock{now: t0}
	x := newPeerOwnerFixture(t, false, WithClock(clk))
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	ctx := t.Context()

	// Invalid status_line and phase inputs are refused with 400 before consuming rate-limit budget.
	badCases := []struct {
		name  string
		line  string
		phase string
	}{
		{"empty", "", "reading"},
		{"controls-only", "\r\n\t\x00\x1b\u200b", "reading"},
		{"ascii-81", strings.Repeat("a", 81), "reading"},
		{"utf8-81-runes", strings.Repeat("\u00e9", 81), "reading"},
		{"phase-two-words", "checking layout", "code review"},
		{"phase-bad-char", "checking layout", "step/1"},
		{"phase-25-chars", "checking layout", strings.Repeat("p", 25)},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := m.SetRunAgentStatus(ctx, tenant, x.session, tc.line, tc.phase); agentStatus(err) != http.StatusBadRequest {
				t.Fatalf("%s: err=%v (code=%d), want 400", tc.name, err, agentStatus(err))
			}
		})
	}

	// Exactly 80 multi-byte runes and 24-char phase succeed at t0.
	maxUTF8 := strings.Repeat("\u00e9", 80)
	maxPhase := "phase_transition-step_01" // 24 chars
	first, err := m.SetRunAgentStatus(ctx, tenant, x.session, maxUTF8, maxPhase)
	if err != nil {
		t.Fatalf("80-rune status failed: %v", err)
	}
	if first.StatusLine != maxUTF8 || first.Phase != maxPhase {
		t.Fatalf("unexpected normalized values: %+v", first)
	}

	// Rapid updates within < 2s are throttled with 429 and do not overwrite stored status.
	for _, delta := range []time.Duration{0, 500 * time.Millisecond, 1999 * time.Millisecond} {
		clk.set(t0.Add(delta))
		if _, err := m.SetRunAgentStatus(ctx, tenant, x.session, "flood update", "testing"); agentStatus(err) != http.StatusTooManyRequests {
			t.Fatalf("at +%s: err=%v (code=%d), want 429", delta, err, agentStatus(err))
		}
	}
	if stillFirst := loadStoredRunAgentStatus(t, m, tenant, x.f.run); stillFirst.StatusLine != maxUTF8 {
		t.Fatalf("throttled flood altered stored status: %+v", stillFirst)
	}

	// Another session is unaffected by x.f.run's 2-second throttle window.
	peerSession := mintPeerSessionPrincipal(t, x, luis, x.luisPeer)
	if _, err := m.SetRunAgentStatus(ctx, tenant, peerSession, "peer independent work", "reading"); err != nil {
		t.Fatalf("peer session throttled by sibling session: %v", err)
	}

	// Advancing to t0 + 2s permits the next update, and an empty phase clears the old phase.
	clk.set(t0.Add(2 * time.Second))
	second, err := m.SetRunAgentStatus(ctx, tenant, x.session, "final verification pass", "")
	if err != nil {
		t.Fatalf("update after 2s window failed: %v", err)
	}
	if second.StatusLine != "final verification pass" || second.Phase != "" {
		t.Fatalf("expected updated line with cleared phase, got %+v", second)
	}
}

func TestRunAgentStatusClearsOnTurnEndRetriesOnFailureAndLeaksZeroSlots(t *testing.T) {
	clk := &testClock{now: time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)}
	x := newPeerOwnerFixture(t, false, WithClock(clk))
	m, tenant := x.f.h.m, x.f.tenant
	ctx := t.Context()

	live, ok := m.rt.getLive(tenant, x.f.run)
	if !ok {
		t.Fatal("missing live run")
	}
	peerLive, ok := m.rt.getLive(tenant, x.luisPeer)
	if !ok {
		t.Fatal("missing peer live run")
	}
	t.Cleanup(func() {
		m.dropRunAgentStatus(live)
		m.dropRunAgentStatus(peerLive)
	})

	// A session that never sets a status allocates zero slots even when turns end.
	baselineSlots := globalAgentStatusGate.count()
	m.finishSessionCalls(peerLive, "", 1)
	if afterIdleTurn := globalAgentStatusGate.count(); afterIdleTurn != baselineSlots {
		t.Fatalf("turn end on session without status leaked slot: baseline=%d got=%d", baselineSlots, afterIdleTurn)
	}

	if _, err := m.SetRunAgentStatus(ctx, tenant, x.session, "editing session handler", "editing"); err != nil {
		t.Fatalf("SetRunAgentStatus: %v", err)
	}
	if withActive := globalAgentStatusGate.count(); withActive != baselineSlots+1 {
		t.Fatalf("expected +1 active status slot, baseline=%d got=%d", baselineSlots, withActive)
	}

	// Inject a transient DB write failure on the first turn-end clear (R8): the slot
	// MUST stay dirty so the next turn-end clear retries and removes the stale status.
	origData := m.Data
	wrapper := &failNextMutateData{base: origData}
	m.Data = wrapper
	t.Cleanup(func() { m.Data = origData })

	wrapper.failNext.Store(true)
	m.clearRunAgentStatus(ctx, live)
	if stillStored := loadStoredRunAgentStatus(t, m, tenant, x.f.run); stillStored.StatusLine != "editing session handler" {
		t.Fatalf("expected failed DB write to leave stored row intact prior to retry, got %+v", stillStored)
	}
	if _, dirty := globalAgentStatusGate.peekDirty(live); !dirty {
		t.Fatal("failed clearRunAgentStatus prematurely marked slot clean")
	}

	// Next turn end succeeds, clearing DB columns AND deleting the slot from memory (R7 & R8).
	m.finishSessionCalls(live, "", 1)
	cleared := loadStoredRunAgentStatus(t, m, tenant, x.f.run)
	if cleared.StatusLine != "" || cleared.Phase != "" || cleared.UpdatedAt != "" {
		t.Fatalf("expected agent status cleared on retry at turn end, got %+v", cleared)
	}
	if afterClear := globalAgentStatusGate.count(); afterClear != baselineSlots {
		t.Fatalf("status slot leaked after successful clear: baseline=%d got=%d", baselineSlots, afterClear)
	}

	// Even if a process exits abruptly while dirty and DB clear fails, dropRunAgentStatus
	// (called unconditionally in finalize) releases the in-memory slot.
	if err := live.beginSessionTurn(ctx); err != nil {
		t.Fatalf("next turn: %v", err)
	}
	clk.advance(5 * time.Second)
	if _, err := m.SetRunAgentStatus(ctx, tenant, x.session, "before abrupt exit", "running"); err != nil {
		t.Fatalf("second SetRunAgentStatus: %v", err)
	}
	m.dropRunAgentStatus(live)
	if afterDrop := globalAgentStatusGate.count(); afterDrop != baselineSlots {
		t.Fatalf("status slot leaked after process exit drop: baseline=%d got=%d", baselineSlots, afterDrop)
	}
}
