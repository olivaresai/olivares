// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// revocations collects what Dependencies.OnSessionRevoked is told.
type revocations struct {
	mu   sync.Mutex
	told []SessionRevocation
}

func watchRevocations(m *Module) *revocations {
	r := &revocations{}
	m.rt.OnSessionRevoked = func(rev SessionRevocation) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.told = append(r.told, rev)
	}
	return r
}

func (r *revocations) all() []SessionRevocation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.told)
}

// want fails unless exactly these were told, in any order, and nothing after them.
func (r *revocations) want(t *testing.T, want ...SessionRevocation) {
	t.Helper()
	if len(want) > 0 {
		waitFor(t, "the revoked sessions to be told", func() bool { return len(r.all()) >= len(want) })
	}
	settle()
	bySession := func(a, b SessionRevocation) int { return strings.Compare(a.SessionRef, b.SessionRef) }
	got := r.all()
	slices.SortFunc(got, bySession)
	slices.SortFunc(want, bySession)
	if !slices.Equal(got, want) {
		t.Fatalf("told %+v, want %+v", got, want)
	}
}

// scope is the exact supervised generation of the fixture's run, as its session credential
// carries it.
func (f *denialFixture) scope() auth.SessionScope {
	f.t.Helper()
	lr := f.live()
	rec, err := f.h.m.loadRun(f.t.Context(), f.tenant, f.run)
	if err != nil {
		f.t.Fatal(err)
	}
	workspace, err := model.ParseID(rec.String(colRunAuthzWorkspaceID))
	if err != nil {
		f.t.Fatalf("the run's workspace: %v", err)
	}
	return auth.SessionScope{
		TenantID: f.tenant, WorkspaceID: workspace, SessionRef: lr.claim.SID, RunRef: f.run,
		Holder: lr.claim.Holder, Fence: lr.claim.Fence,
	}
}

func (f *denialFixture) stopAs(token string) {
	f.t.Helper()
	if r := f.h.do("POST", "/v1/m/sessions/runs/"+f.run+"/stop", token, tenantHdr(f.tenant)); r.code != http.StatusOK {
		f.t.Fatalf("stop = %d %s", r.code, r.raw)
	}
}

func (f *denialFixture) waitEnded() {
	f.t.Helper()
	waitFor(f.t, "the run to end", func() bool {
		d, err := f.h.m.getRun(f.t.Context(), f.tenant, f.run)
		return err == nil && (d.State == stateStopped || d.State == stateFailed)
	})
}

// A session taken from the person who started it is told once, with its cause: whoever shares
// security signals with other systems has nothing else to read it from.
func TestASessionTakenFromItsLauncherIsTold(t *testing.T) {
	must := func(f *denialFixture, err error) {
		f.t.Helper()
		if err != nil {
			f.t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		take func(ctx context.Context, f *denialFixture)
		want SessionRevocationCause
	}{
		{"another person stops it", func(_ context.Context, f *denialFixture) {
			// Another person stops it only as an administrator under Business oversight.
			f.h.m.rt.SteerOthers = steerOthersLicensed
			f.stopAs(f.h.userToken(f.admin, f.tenant, "stopper@revoked.test", auth.RoleAdmin))
		}, RevokedByAnotherPerson},
		{"the launcher's access ended", func(ctx context.Context, f *denialFixture) {
			must(f, f.h.m.StopForAccessEnded(ctx, f.scope(), "Ana"))
		}, RevokedAccessEnded},
		{"the launcher's access ended and the exact generation cannot be admitted", func(ctx context.Context, f *denialFixture) {
			f.h.m.stopForEndedAccess(ctx, f.live(), auth.SessionScope{}, "Ana")
		}, RevokedAccessEnded},
		{"the launcher's access changed", func(ctx context.Context, f *denialFixture) {
			must(f, f.h.m.StopForAccessChange(ctx, f.scope(), "Ana"))
		}, RevokedAccessChanged},
		{"a secret it holds is no longer granted", func(_ context.Context, f *denialFixture) {
			f.h.m.stopForSecret(f.live(), "env/facturas")
		}, RevokedSecretGrant},
		{"its launcher may no longer use its folder", func(ctx context.Context, f *denialFixture) {
			f.h.m.stopInFolder(ctx, f.live(), errSessionFolderLost)
		}, RevokedAccessChanged},
		{"its folder is taken out of the server", func(ctx context.Context, f *denialFixture) {
			f.h.m.stopInFolder(ctx, f.live(), errFolderRemoved)
		}, RevokedAccessChanged},
		{"its folder is lost because its launcher left", func(ctx context.Context, f *denialFixture) {
			scope := f.scope()
			f.h.m.SetSessionAccessCheck(func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
				return scope, "Ana", auth.ErrSessionAccessEnded
			})
			f.h.m.stopInFolder(ctx, f.live(), errSessionFolderLost)
		}, RevokedAccessEnded},
		{"an emergency stop", func(ctx context.Context, f *denialFixture) {
			gate := &flipStopGate{}
			gate.flip()
			f.h.m.rt.StopGate = gate
			f.h.m.sweepKillSwitch(ctx)
		}, RevokedEmergencyStop},
		{"a policy on what it did", func(_ context.Context, f *denialFixture) {
			must(f, f.h.m.StopSessionForPolicy(f.principal, "a decoy credential in the session home was touched"))
		}, RevokedByPolicy},
		{"too many denials with nobody watching", func(_ context.Context, f *denialFixture) {
			f.deny(3)
		}, RevokedRepeatedDenials},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDenialFixture(t, false)
			told := watchRevocations(f.h.m)
			session := f.live().claim.SID
			tc.take(t.Context(), f)
			f.waitEnded()
			told.want(t, SessionRevocation{Tenant: f.tenant, SessionRef: session, Cause: tc.want})
		})
	}
}

// A session that ends for the person who started it, or by the engine's own housekeeping, was
// taken from nobody.
func TestASessionThatEndsForItsLauncherIsNotTold(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(ctx context.Context, f *denialFixture) error
	}{
		{"its launcher stops it", func(_ context.Context, f *denialFixture) error { f.stopAs(f.admin); return nil }},
		{"its launcher stops it with an API token of their own", func(ctx context.Context, f *denialFixture) error {
			launcher, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(ctx, f.admin)
			if err != nil {
				return err
			}
			token := auth.Principal{Kind: auth.KindToken, UserID: launcher.UserID, CredID: model.NewID()}
			_, err = f.h.m.stopRun(withStopper(ctx, token), f.tenant, f.run, token.Actor(), token.ActorKind())
			return err
		}},
		{"the engine ends what it could not continue", func(ctx context.Context, f *denialFixture) error {
			_, err := f.h.m.stopRun(ctx, f.tenant, f.run, model.ActorSystem, model.ActorSystem)
			return err
		}},
		{"its credential reached its deadline", func(ctx context.Context, f *denialFixture) error {
			return f.h.m.StopForCredentialExpiry(ctx, f.scope())
		}},
		{"its duration ceiling", func(_ context.Context, f *denialFixture) error {
			f.h.m.stopOwnedRun(f.live(), "max session duration reached", "")
			return nil
		}},
		{"the server cannot check the folder", func(ctx context.Context, f *denialFixture) error {
			f.h.m.stopInFolder(ctx, f.live(), errFolderUndecided)
			return nil
		}},
		{"the engine stops", func(ctx context.Context, f *denialFixture) error { return f.h.m.stopAllRuns(ctx) }},
		{"its tool ends", func(_ context.Context, f *denialFixture) error { f.proc.finish(0); return nil }},
		{"its tool fails", func(_ context.Context, f *denialFixture) error { f.proc.finish(1); return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDenialFixture(t, false)
			told := watchRevocations(f.h.m)
			if err := tc.end(t.Context(), f); err != nil {
				t.Fatal(err)
			}
			f.waitEnded()
			told.want(t)
		})
	}
}

// The sessions an agent started below a session that is taken away end with it, and each is
// told: a system that acts on one signal per session must not keep trusting the others. The
// session of another person is not touched.
func TestTheSessionsAnAgentStartedAreTakenWithTheirParent(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	told := watchRevocations(m)
	for _, child := range []string{x.luisPeer, x.anaRun} {
		if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, child, AgentRelationChild); err != nil {
			t.Fatal(err)
		}
	}
	m.rt.SteerOthers = steerOthersLicensed
	stopper := x.f.h.userToken(x.f.admin, tenant, "stopper@revoked.test", auth.RoleAdmin)
	if r := x.f.h.do("POST", "/v1/m/sessions/runs/"+x.f.run+"/stop", stopper, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	told.want(t,
		SessionRevocation{Tenant: tenant, SessionRef: x.f.sid, Cause: RevokedByAnotherPerson},
		SessionRevocation{Tenant: tenant, SessionRef: x.luisSID, Cause: RevokedByAnotherPerson},
	)
}
