// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestSCIMDeleteStopsEveryOwnedIdleSessionAndKeepsOtherOwnerRunning(t *testing.T) {
	runSessionOwnerOffboard(t, "scim_delete", 5*time.Millisecond, 2*time.Second)
}

func TestDirectoryDisableStopsEveryOwnedIdleSessionAndKeepsOtherOwnerRunning(t *testing.T) {
	runSessionOwnerOffboard(t, "directory_disable", 5*time.Millisecond, 2*time.Second)
}

func TestGlobalDirectoryDisableStopsEveryOwnedIdleSessionAndKeepsOtherOwnerRunning(t *testing.T) {
	runSessionOwnerOffboard(t, "global_directory_disable", 5*time.Millisecond, 2*time.Second)
}

func TestStandingRevokeStopsEveryOwnedIdleSessionAndKeepsOtherOwnerRunning(t *testing.T) {
	runSessionOwnerOffboard(t, "standing_revoke", 5*time.Millisecond, 2*time.Second)
}

func TestOwnerOffboardStopAuditBindsNonSensitiveCause(t *testing.T) {
	runSessionOwnerOffboard(t, "scim_delete", 5*time.Millisecond, 2*time.Second)
}

func TestOwnerOffboardStopRefusesForeignScopesAndResumedSuccessor(t *testing.T) {
	runSessionOwnerOffboard(t, "foreign_successor", 5*time.Millisecond, 2*time.Second)
}

func TestOwnerOffboardAuditCauseSurvivesGracefulStopAdmissionFailure(t *testing.T) {
	runSessionOwnerOffboard(t, "ended_fallback", 5*time.Millisecond, 2*time.Second)
}

func TestOwnerStandingSweepStaysActiveWithEmergencySweepDisabled(t *testing.T) {
	runSessionOwnerOffboard(t, "scim_delete", 0, 7*time.Second)
}

func TestOwnerStandingFailureDoesNotPoisonOtherLiveChecks(t *testing.T) {
	t.Run("transient recovery", func(t *testing.T) {
		runSessionOwnerOffboard(t, "unavailable", 5*time.Millisecond, 12*time.Second)
	})
	t.Run("persistent failure beyond grace", func(t *testing.T) {
		runSessionOwnerOffboard(t, "unavailable_persistent", 5*time.Millisecond, 12*time.Second)
	})
}

func TestOwnerSweepPreservesNonMultipleEmergencyStopCadence(t *testing.T) {
	runSessionOwnerOffboard(t, "kill_cadence", 6*time.Second, 7500*time.Millisecond)
}

func TestOwnerStandingReadCannotDelayEmergencyStopCheck(t *testing.T) {
	runSessionOwnerOffboard(t, "kill_slow", 6*time.Second, 7500*time.Millisecond)
}

func TestOwnerOffboardReasonSurvivesExpiredCheckContext(t *testing.T) {
	runSessionOwnerOffboard(t, "ended_deadline", 5*time.Millisecond, 7*time.Second)
}

func TestOwnerWithdrawalStopsLiveRunAfterBearerExpiryAndMintCleanup(t *testing.T) {
	runSessionOwnerOffboard(t, "expired_binding", 5*time.Millisecond, 2*time.Second)
}

type ownerCadenceStopGate struct {
	armed atomic.Bool
	seen  chan time.Time
}

func (g *ownerCadenceStopGate) Check(context.Context, model.TenantID, sessions.StopDims) (sessions.StopDecision, error) {
	if g.armed.Load() {
		select {
		case g.seen <- time.Now():
		default:
		}
	}
	return sessions.StopDecision{}, nil
}

// enableOversightForTest lets this test's administrator read sessions other people
// launched, as Business oversight does (: in Community another person's run is
// absent to an administrator). These tests watch an offboarded person's runs stop, which
// only an overseer can read once its owner has lost access. The harness mirrors boot
// without bindSessionGovernance, so the port is set on its own session dependencies.
func enableOversightForTest(h *harness) {
	h.set.sessions.SteerOthers = func() error { return nil }
}

func runSessionOwnerOffboard(t *testing.T, cause string, interval, wait time.Duration) {
	logs := &loopLog{}
	h := newHarnessWithRecorder(t, nil, slog.New(logs))
	enableOversightForTest(h)
	ownerToken := h.newUser("offboard-owner@e2e.test", "offboard-owner-password", h.tenantA, auth.RoleAdmin)
	owner, err := h.authr.Authenticate(t.Context(), ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	otherToken := h.newUser("offboard-other@e2e.test", "offboard-other-password", h.tenantA, auth.RoleAdmin)
	m := h.set.sessions
	unavailable := cause == "unavailable" || cause == "unavailable_persistent"
	var sweepClock *nondisclosureClock
	if unavailable {
		sweepClock = &nondisclosureClock{}
		sessions.WithClock(sweepClock)(m)
	}
	sessions.WithRunner(approvalProjectionRunner{})(m)
	sessions.WithKillSwitchSweep(interval)(m)
	m.UseExecutionEnvironmentRef("offboard-test")
	var gate *ownerCadenceStopGate
	if cause == "kill_cadence" || cause == "kill_slow" {
		gate = &ownerCadenceStopGate{seen: make(chan time.Time, 1)}
		sessions.WithStopGate(gate)(m)
	}
	issuerAuth := h.authr
	var issuerClock *nondisclosureClock
	if cause == "expired_binding" {
		issuerClock = &nondisclosureClock{}
		issuerAuth = auth.NewAuthenticator(h.st, issuerClock)
		// Keep the native launcher logins valid beyond the child's 24-hour TTL.
		// Update before launch so mint captures the current credential versions.
		for _, token := range []string{ownerToken, otherToken} {
			principal, err := h.authr.Authenticate(t.Context(), token)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
				row, err := as.Sessions().Get(t.Context(), principal.CredID)
				if err != nil {
					return err
				}
				row.ExpiresAt = model.NewTimestamp(time.Now().Add(72 * time.Hour))
				_, err = as.Sessions().Update(t.Context(), row)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	credentials := newSessionHookCredentials(issuerAuth, h.st, m, h.set.gov)
	var expiredBearer string
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		token, err := credentials.mint(ctx, tenant, intent)
		if cause == "expired_binding" && expiredBearer == "" {
			expiredBearer = token
		}
		return sessions.LaunchDecision{Allowed: err == nil}, err
	}))(m)
	var profile struct {
		Ref string `json:"profile_ref"`
	}
	if code := h.reqInto(http.MethodPost, "/v1/m/sessions/provider-profiles", h.adminToken, h.tenantA, map[string]any{"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir()}, &profile); code != http.StatusCreated {
		t.Fatalf("profile=%d", code)
	}
	shareProfile(t, h.st, model.TenantID(h.tenantA), profile.Ref)
	launch := func(token string) string {
		t.Helper()
		var run struct {
			Ref string `json:"run_ref"`
		}
		if code := h.reqInto(http.MethodPost, "/v1/m/sessions/runs", token, h.tenantA, map[string]any{"transport": "stream-json", "permission_mode": "plan", "isolation": "native", "provider_profile_ref": profile.Ref}, &run); code != http.StatusCreated {
			t.Fatalf("launch=%d", code)
		}
		t.Cleanup(func() { h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/stop", h.adminToken, h.tenantA, nil) })
		return run.Ref
	}
	owned := []string{launch(ownerToken), launch(ownerToken)}
	var other string
	if issuerClock != nil {
		issuerClock.advance.Store(int64(25 * time.Hour))
		other = launch(otherToken) // A current unrelated Mint runs expired-entry cleanup.
		if _, _, err := credentials.CheckOwnerAccess(t.Context(), model.TenantID(h.tenantA), owned[0]); !errors.Is(err, auth.ErrSessionCredentialExpired) {
			t.Fatalf("expired generation lost typed deadline: %v", err)
		}
	} else {
		other = launch(otherToken)
	}

	var selected chan string
	var recovered chan struct{}
	if unavailable {
		selected = make(chan string, 1)
		recovered = make(chan struct{}, 1)
		var first atomic.Bool
		var failedRef string // only the one serialized owner-sweep pass accesses it
		m.SessionAccessCheck = func(ctx context.Context, tenant model.TenantID, ref string) (auth.SessionScope, string, error) {
			if first.CompareAndSwap(false, true) {
				failedRef = ref
				selected <- ref
				if budget, ok := store.ReadBudget(ctx); ok {
					bctx, cancel := context.WithTimeout(ctx, budget)
					defer cancel()
					<-bctx.Done()
					return auth.SessionScope{}, "", bctx.Err()
				}
				<-ctx.Done()
				return auth.SessionScope{}, "", ctx.Err()
			}
			if ref == failedRef && cause == "unavailable_persistent" {
				return auth.SessionScope{}, "", context.DeadlineExceeded
			}
			scope, user, err := credentials.CheckOwnerAccess(ctx, tenant, ref)
			if ref == failedRef && err == nil {
				select {
				case recovered <- struct{}{}:
				default:
				}
			}
			return scope, user, err
		}
	}
	if gate != nil {
		gate.armed.Store(true)
	}
	if cause == "kill_slow" {
		m.SessionAccessCheck = func(ctx context.Context, tenant model.TenantID, ref string) (auth.SessionScope, string, error) {
			select {
			case <-time.After(4 * time.Second):
			case <-ctx.Done():
				return auth.SessionScope{}, "", ctx.Err()
			}
			return credentials.CheckOwnerAccess(ctx, tenant, ref)
		}
	}
	if cause == "ended_deadline" {
		var first atomic.Bool
		m.SessionAccessCheck = func(ctx context.Context, tenant model.TenantID, ref string) (auth.SessionScope, string, error) {
			scope, user, err := credentials.CheckOwnerAccess(ctx, tenant, ref)
			if errors.Is(err, auth.ErrSessionAccessEnded) && first.CompareAndSwap(false, true) {
				if budget, ok := store.ReadBudget(ctx); ok {
					bctx, cancel := context.WithTimeout(ctx, budget)
					defer cancel()
					<-bctx.Done()
				} else {
					<-ctx.Done()
				}
			}
			return scope, user, err
		}
	}
	if cause == "ended_fallback" {
		m.SessionAccessCheck = func(ctx context.Context, tenant model.TenantID, ref string) (auth.SessionScope, string, error) {
			scope, user, err := credentials.CheckOwnerAccess(ctx, tenant, ref)
			if errors.Is(err, auth.ErrSessionAccessEnded) {
				// The native issuer proves the withdrawal, while a deliberately
				// mismatched runtime admission forces the captured-handle fallback.
				scope.WorkspaceID = model.NewID()
			}
			return scope, user, err
		}
	}
	if cause != "expired_binding" {
		if err := m.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if cause == "foreign_successor" {
		assertAccessEndedScopeAndSuccessor(t, h, credentials, m, ownerToken, owned[0], owned[1], other)
		return
	}
	if cause == "kill_cadence" || cause == "kill_slow" {
		select {
		case <-gate.seen:
		case <-time.After(wait):
			t.Fatal("existing emergency-stop cadence rounded up by the owner schedule")
		}
		return
	}
	if unavailable {
		failed := <-selected
		deadline := time.Now().Add(wait)
		for {
			warning, found := logs.find("sessions: owner access check failed", "")
			if found {
				if warning.attrs["run_ref"] != failed || warning.attrs["attempt"] != int64(1) || warning.attrs["cause"] != "deadline_exceeded" {
					t.Fatalf("owner timeout log lacks cause/run/attempt: %v", warning.attrs)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("owner read timeout was not logged")
			}
			time.Sleep(10 * time.Millisecond)
		}
		var view map[string]any
		h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+failed, h.adminToken, h.tenantA, nil, &view)
		if view["process_state"] != "running" {
			t.Fatal("owner read timeout stopped the live session within grace")
		}
		if cause == "unavailable" {
			select {
			case <-recovered:
			case <-time.After(wait):
				t.Fatal("transient owner read did not recover through a retry")
			}
			view = nil
			h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+failed, h.adminToken, h.tenantA, nil, &view)
			if view["process_state"] != "running" {
				t.Fatal("recovered owner read stopped the live session")
			}
		} else {
			// Advance only the existing module clock; no five-minute wall sleep.
			sweepClock.advance.Store(int64(5 * time.Minute))
			deadline = time.Now().Add(wait)
			for {
				view = nil
				h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+failed, h.adminToken, h.tenantA, nil, &view)
				if view["state"] == "stopped" {
					if view["reason"] != "owner access could not be checked for 5 minutes" {
						t.Fatalf("persistent owner read stop reason=%v", view["reason"])
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("persistent owner read errors outlived the five-minute grace")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		time.Sleep(30 * time.Millisecond)
		for _, ref := range append(owned, other) {
			if ref == failed {
				continue
			}
			var view map[string]any
			h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+ref, h.adminToken, h.tenantA, nil, &view)
			if view["process_state"] != "running" {
				t.Fatalf("expired check poisoned another run: %v", view["process_state"])
			}
		}
		return
	}
	switch cause {
	case "scim_delete", "ended_deadline", "ended_fallback":
		deprovisionMember(t, h.authr, principalOfToken(t, h.authr, h.adminToken), model.TenantID(h.tenantA), owner.UserID)
	case "directory_disable":
		if err := patchDirectoryUserErr(h.st, h.authr, principalOfToken(t, h.authr, h.adminToken), model.TenantID(h.tenantA), owner.UserID, func(in *directoryAttrs) { in.Active = false }); err != nil {
			t.Fatalf("directory disable: %v", err)
		}
	case "global_directory_disable":
		// The public auth store is the directory reconciler's resolved account
		// lifecycle seam. This is a disabled-account fixture, not an AD/LDAP wire test.
		if err := h.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
			user, err := as.Users().Get(t.Context(), owner.UserID)
			if err != nil {
				return err
			}
			user.Status = model.StatusInactive
			_, err = as.Users().Update(t.Context(), user)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	case "standing_revoke", "expired_binding":
		admin, err := h.authr.Authenticate(t.Context(), h.adminToken)
		if err != nil {
			t.Fatal(err)
		}
		if err = h.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
			_, err := h.authr.OffboardFromTenant(t.Context(), as, admin, owner.UserID, model.TenantID(h.tenantA), "standing_withdrawal_test")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown offboard cause")
	}
	// No hook, approval or session-credential resolution drives this lifecycle check.
	if cause == "expired_binding" {
		// Apply proven withdrawal before starting the monitor, so the retained
		// owner cause takes precedence over the already reached bearer deadline.
		if err := m.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	committed := time.Now()
	deadline := time.Now().Add(wait)
	for _, ref := range owned {
		var view map[string]any
		for {
			view = nil
			if code := h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+ref, h.adminToken, h.tenantA, nil, &view); code != http.StatusOK {
				t.Fatalf("run=%d", code)
			}
			if view["state"] == "stopped" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("offboarded idle run remains %v (process=%v)", view["state"], view["process_state"])
			}
			time.Sleep(10 * time.Millisecond)
		}
		want := "Access ended for " + owner.DisplayName
		if view["reason"] != want || view["pid"] != nil {
			t.Fatalf("unclean offboard stop: reason=%v pid=%v", view["reason"], view["pid"])
		}

		// The run's ledger is its content, the owner's: the administrator who oversees the run
		// reaches what it is, never its events, so the terminal event is read from the store.
		if code, _ := h.req(http.MethodGet, "/v1/m/sessions/runs/"+ref+"/events", h.adminToken, h.tenantA, nil); code != http.StatusNotFound {
			t.Fatalf("administrator read another person's run events: %d, want 404", code)
		}
		terminal := 0
		for _, event := range storedRunEvents(t, h.st, model.TenantID(h.tenantA), ref) {
			if event.String("event") == "stopped" {
				terminal++
				if detail := event.String("detail"); detail != want {
					t.Fatalf("terminal detail=%q", detail)
				}
			}
		}
		if terminal != 1 {
			t.Fatalf("terminal events=%d", terminal)
		}
		t.Logf("owner access-ended stop: cause=%s elapsed=%s", cause, time.Since(committed))
		assertOwnerEndedAudit(t, h.st, model.TenantID(h.tenantA), ref, owner)
		if code, _ := h.req(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/resume", ownerToken, h.tenantA, nil); code != http.StatusUnauthorized && code != http.StatusForbidden && code != http.StatusNotFound {
			t.Fatalf("offboarded owner resume=%d", code)
		}
	}
	var otherView map[string]any
	h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+other, h.adminToken, h.tenantA, nil, &otherView)
	if otherView["process_state"] != "running" {
		t.Fatalf("other owner's process=%v", otherView["process_state"])
	}
	if cause == "expired_binding" {
		if _, _, err := credentials.Resolve(t.Context(), expiredBearer); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("expired session bearer retained authority: %v", err)
		}
	}
	if current, err := h.authr.Authenticate(t.Context(), ownerToken); err == nil {
		// An account-scope login may still identify the user in another tenant. It
		// cannot recover withdrawn standing or launch/resume in this tenant.
		if _, admitted := current.RoleIn(model.TenantID(h.tenantA)); admitted && !current.ExcludedFrom(model.TenantID(h.tenantA)) {
			t.Fatal("offboarded owner retained tenant standing")
		}
	}
}

func assertAccessEndedScopeAndSuccessor(t *testing.T, h *harness, credentials *sessionHookCredentials, m *sessions.Module, ownerToken, ref, otherOwned, otherOwner string) {
	t.Helper()
	_, original, err := credentials.ResolveRun(t.Context(), model.TenantID(h.tenantA), ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*auth.SessionScope)
	}{
		{"tenant", func(s *auth.SessionScope) { s.TenantID = model.TenantID(h.tenantB) }},
		{"workspace", func(s *auth.SessionScope) { s.WorkspaceID = model.NewID() }},
		{"session", func(s *auth.SessionScope) { s.SessionRef = model.NewID().String() }},
		{"run", func(s *auth.SessionScope) { s.RunRef = otherOwned }},
		{"holder", func(s *auth.SessionScope) { s.Holder = model.NewID().String() }},
		{"fence", func(s *auth.SessionScope) { s.Fence++ }},
	} {
		t.Run(test.name, func(t *testing.T) {
			foreign := original
			test.change(&foreign)
			if err := m.StopForAccessEnded(t.Context(), foreign, "fixture owner"); err == nil {
				t.Fatal("foreign scope stopped an owned run")
			}
		})
	}
	assertRunning := func(ref string) {
		t.Helper()
		var view map[string]any
		if code := h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+ref, h.adminToken, h.tenantA, nil, &view); code != http.StatusOK || view["process_state"] != "running" {
			t.Fatalf("unaffected run=%s status=%d process=%v", ref, code, view["process_state"])
		}
	}
	for _, ref := range []string{ref, otherOwned, otherOwner} {
		assertRunning(ref)
	}
	if code, _ := h.req(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", ownerToken, h.tenantA, nil); code != http.StatusOK {
		t.Fatalf("operator stop=%d", code)
	}
	if code, _ := h.req(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/resume", ownerToken, h.tenantA, nil); code != http.StatusOK {
		t.Fatalf("active owner resume=%d", code)
	}
	_, current, err := credentials.ResolveRun(t.Context(), model.TenantID(h.tenantA), ref)
	if err != nil || current.Fence == original.Fence {
		t.Fatalf("resume did not rotate generation: fence=%d err=%v", current.Fence, err)
	}
	if err := m.StopForAccessEnded(t.Context(), original, "fixture owner"); err == nil {
		t.Fatal("retired generation stopped its resumed successor")
	}
	for _, ref := range []string{ref, otherOwned, otherOwner} {
		assertRunning(ref)
	}
}

// storedRunEvents reads a run's lifecycle ledger from the store, where no reach rule applies.
func storedRunEvents(t *testing.T, st store.Store, tenant model.TenantID, ref string) []model.Record {
	t.Helper()
	var rows []model.Record
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run_event")
		if err != nil {
			return err
		}
		var page model.Page
		rows, page, err = repo.List(t.Context(), model.Query{
			Filters: []model.Filter{{Column: "run_ref", Op: model.OpEq, Value: ref}},
			Limit:   1000,
		})
		if err == nil && page.HasMore {
			err = errors.New("run ledger exceeded 1000 events")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

func assertOwnerEndedAudit(t *testing.T, st store.Store, tenant model.TenantID, ref string, owner auth.Principal) {
	t.Helper()
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		reader, ok := sc.Audit().(store.VerifiedAuditAnchorReader)
		if !ok {
			t.Fatal("store lacks the verified terminal audit reader")
		}
		var stopped []model.AuditEvent
		if err := sc.Audit().Walk(t.Context(), 1, func(event model.AuditEvent) error {
			if event.Action == "sessions.run.stopped" {
				stopped = append(stopped, event)
			}
			return nil
		}); err != nil {
			return err
		}
		matching := 0
		for _, event := range stopped {
			verified, canonical, found, err := reader.ReadVerifiedAuditAnchor(t.Context(), event.Seq)
			if err != nil {
				return err
			}
			if !found || verified.ID != event.ID {
				t.Fatal("terminal audit anchor was not retained")
			}
			var meta map[string]any
			if err := json.Unmarshal([]byte(canonical), &meta); err != nil {
				return err
			}
			if meta["run_ref"] != ref {
				continue
			}
			matching++
			if meta["stop_cause"] != "owner_access_ended" {
				t.Fatalf("terminal audit omits the access-ended cause: %v", meta)
			}
			if strings.Contains(canonical, owner.DisplayName) || strings.Contains(canonical, owner.UserID.String()) {
				t.Fatal("terminal audit retained the owner's name or subject ID")
			}
		}
		if matching != 1 {
			t.Fatalf("access-ended terminal audit anchors=%d", matching)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
