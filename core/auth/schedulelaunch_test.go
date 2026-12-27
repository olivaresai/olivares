// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// scheduleLaunchFixture is one organization with an editor who owns a recurring session
// schedule, signed in once (their own session) so each check compares the schedule's
// credential with the person's own.
type scheduleLaunchFixture struct {
	ctx       context.Context
	st        store.Store
	a         *auth.Authenticator
	admin     auth.Principal
	tenant    model.TenantID
	workspace model.ID
	owner     model.User
	person    auth.Principal
	service   *auth.SessionCredentials
}

func newScheduleLaunchFixture(t *testing.T) *scheduleLaunchFixture {
	t.Helper()
	f := &scheduleLaunchFixture{ctx: context.Background(), st: testStore(t)}
	f.a = auth.NewAuthenticator(f.st, nil)
	f.admin = mustSuperadmin(t, f.ctx, f.a)
	f.tenant = provisionTenant(t, f.st, "schedule-launch")
	var err error
	f.owner, err = f.a.CreateUser(f.ctx, f.admin, auth.NewUser{Email: "owner@example.invalid", Password: "owner-password-1", Tenant: f.tenant, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	login, _, err := f.a.Login(f.ctx, f.owner.Email, "owner-password-1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if f.person, err = f.a.Authenticate(f.ctx, login); err != nil {
		t.Fatal(err)
	}
	if err := f.st.View(f.ctx, f.tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(f.ctx)
		f.workspace = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.service = auth.NewSessionCredentials(f.a, func(context.Context, auth.SessionScope) error { return nil })
	return f
}

func (f *scheduleLaunchFixture) spec(run string) auth.ScheduleLaunchSpec {
	return auth.ScheduleLaunchSpec{
		Tenant: f.tenant, OwnerUserID: f.owner.ID, RunRef: run,
		ScheduleRef: "sched-1", ScheduleName: "nightly review", Node: "node-a",
	}
}

func (f *scheduleLaunchFixture) scope(run string) auth.SessionScope {
	return auth.SessionScope{TenantID: f.tenant, WorkspaceID: f.workspace, FolderRef: "folder-" + run, SessionRef: "session-" + run, RunRef: run}
}

func systemWorker(t *testing.T) auth.Principal {
	t.Helper()
	p, err := auth.NewSystemOperator("sessions.schedule-worker", "a recurring session schedule starts its session for its owner")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *scheduleLaunchFixture) issue(t *testing.T, run string) auth.Principal {
	t.Helper()
	p, err := f.a.IssueScheduleLaunchCredential(f.ctx, systemWorker(t), f.spec(run))
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	return p
}

func (f *scheduleLaunchFixture) membership(t *testing.T, edit func(*model.Membership)) {
	t.Helper()
	if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
		rows, _, err := as.Memberships().List(f.ctx, model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: f.owner.ID.String()}}, Limit: 10})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.TargetTenantID == f.tenant {
				edit(&row)
				_, err = as.Memberships().Update(f.ctx, row)
				return err
			}
		}
		return store.ErrNotFound
	}); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleLaunchCredentialIsIssuedOnlyByTheEngineAndCarriesTheOwnersPresentRights(t *testing.T) {
	f := newScheduleLaunchFixture(t)
	// Nobody but a locally authenticated system path mints it: not the owner, not an
	// administrator, not a token.
	for name, actor := range map[string]auth.Principal{"owner": f.person, "superadmin": f.admin, "zero": {}} {
		if _, err := f.a.IssueScheduleLaunchCredential(f.ctx, actor, f.spec("run-1")); !errors.Is(err, auth.ErrRoleCeiling) {
			t.Fatalf("%s issued a schedule-launch credential: %v", name, err)
		}
	}
	p := f.issue(t, "run-1")
	if p.Kind != auth.KindToken || p.UserID != f.owner.ID || p.Superadmin || p.AAL != auth.AAL1 || p.IsPurposeRestricted() {
		t.Fatalf("schedule-launch principal = %+v", p)
	}
	if role, ok := p.RoleIn(f.tenant); !ok || role != auth.RoleEditor || len(p.Tenants()) != 1 {
		t.Fatalf("schedule-launch rights = %v %v %v, want the owner's editor role in one tenant", role, ok, p.Tenants())
	}
	if _, ok := p.Ref(); !ok || p.ScheduleLaunchRun() != "run-1" {
		t.Fatalf("schedule-launch credential not bound: ref? run=%q", p.ScheduleLaunchRun())
	}
	// A superadmin who holds no role in the organization gets nothing there: the
	// credential never carries administration the owner lacks in it.
	spec := f.spec("run-2")
	spec.OwnerUserID = f.admin.UserID
	if _, err := f.a.IssueScheduleLaunchCredential(f.ctx, systemWorker(t), spec); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("superadmin without a role there = %v, want unauthenticated", err)
	}
	// The issue is in the signed ledger as a scheduled start on behalf of the owner.
	// The canonical walk: a ledger with metadata blinding actuated keeps the metadata there.
	var found map[string]any
	if err := f.st.AuthView(f.ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("audit lacks canonical metadata")
		}
		return walker.WalkCanonical(f.ctx, 0, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action == "schedule_launch_credential.issue" {
				found = map[string]any{}
				return json.Unmarshal([]byte(meta), &found)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"started_by": "schedule", "on_behalf_of": f.owner.ID.String(), "schedule_ref": "sched-1",
		"schedule_name": "nightly review", "run_ref": "run-1", "worker": "node-a",
	} {
		if found == nil || found[key] != want {
			t.Fatalf("issue audit %s = %v, want %q (meta %v)", key, found[key], want, found)
		}
	}
}

func TestScheduleLaunchCredentialIsNeverABearer(t *testing.T) {
	f := newScheduleLaunchFixture(t)
	// A row of this purpose whose secret somebody knew (the issuer discards it) still
	// authenticates to nothing over HTTP.
	cred, err := auth.NewCredential(auth.PrefixToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
		expires := model.NewTimestamp(time.Now().Add(time.Hour))
		_, err := as.Tokens().Create(f.ctx, model.APIToken{
			Name: "schedule-launch:run-1", Selector: cred.Selector, SecretHash: cred.SecretHash,
			UserID: f.owner.ID, BoundTenantID: f.tenant, Role: auth.RoleEditor, ExpiresAt: &expires,
			Purpose: auth.ScheduleLaunchCredentialPurpose, SessionRunRef: "run-1",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Authenticate(f.ctx, cred.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("schedule-launch row as a bearer = %v, want unauthenticated", err)
	}
}

func TestScheduleLaunchCredentialStartsOnlyItsOwnRun(t *testing.T) {
	f := newScheduleLaunchFixture(t)
	p := f.issue(t, "run-1")
	if _, err := f.service.Mint(f.ctx, p, f.scope("run-2")); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("mint for another run = %v, want unauthenticated", err)
	}
	token, err := f.service.Mint(f.ctx, p, f.scope("run-1"))
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := f.service.Resolve(f.ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if session.AAL != auth.AAL1 || session.Superadmin || session.SessionRunRef != "run-1" || session.ScheduleLaunchRun() != "" {
		t.Fatalf("scheduled session principal = %+v", session)
	}
	if _, ok := session.Ref(); ok {
		t.Fatal("the session kept a reusable credential")
	}
	// The run's end withdraws it: the session's bearer and the owner binding end with it.
	if err := f.a.RevokeScheduleLaunchCredentials(f.ctx, f.tenant, "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.service.Resolve(f.ctx, token); err == nil {
		t.Fatal("the session's bearer outlived its schedule-launch credential")
	}
	if _, _, err := f.service.CheckOwnerAccess(f.ctx, f.tenant, "run-1"); !errors.Is(err, auth.ErrSessionAccessEnded) {
		t.Fatalf("owner access after withdrawal = %v, want ended", err)
	}
	if _, err := f.service.Mint(f.ctx, p, f.scope("run-1")); err == nil {
		t.Fatal("a withdrawn schedule-launch credential minted again")
	}
}

// TestScheduledSessionEndsWithTheOwnersRightsAsTheirOwnSessionDoes runs one session on the
// owner's own sign-in and one on the schedule's credential, changes the owner's account, and
// requires the same answer from both: the scheduled session ends exactly when, and as, the
// person's own does.
func TestScheduledSessionEndsWithTheOwnersRightsAsTheirOwnSessionDoes(t *testing.T) {
	cases := map[string]func(t *testing.T, f *scheduleLaunchFixture){
		"suspended": func(t *testing.T, f *scheduleLaunchFixture) {
			if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
				_, err := as.TenantExclusions().Create(f.ctx, model.TenantExclusion{UserID: f.owner.ID, TargetTenantID: f.tenant, Kind: model.ExclusionSuspend, CreatedBy: f.admin.Actor()})
				return err
			}); err != nil {
				t.Fatal(err)
			}
		},
		"removed": func(t *testing.T, f *scheduleLaunchFixture) {
			if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
				_, err := as.TenantExclusions().Create(f.ctx, model.TenantExclusion{UserID: f.owner.ID, TargetTenantID: f.tenant, Kind: model.ExclusionOffboard, CreatedBy: f.admin.Actor()})
				return err
			}); err != nil {
				t.Fatal(err)
			}
		},
		"account disabled": func(t *testing.T, f *scheduleLaunchFixture) {
			if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
				u, err := as.Users().Get(f.ctx, f.owner.ID)
				if err != nil {
					return err
				}
				u.Status = model.StatusInactive
				_, err = as.Users().Update(f.ctx, u)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		},
		"right revoked": func(t *testing.T, f *scheduleLaunchFixture) {
			f.membership(t, func(m *model.Membership) { m.Role = auth.RoleViewer })
		},
		"confined elsewhere": func(t *testing.T, f *scheduleLaunchFixture) {
			var other model.ID
			if err := f.st.Mutate(f.ctx, f.tenant, func(sc store.Scope) error {
				ws, err := sc.Workspaces().Create(f.ctx, model.Workspace{Name: "elsewhere", Slug: "elsewhere", Status: model.StatusActive})
				other = ws.ID
				return err
			}); err != nil {
				t.Fatal(err)
			}
			f.membership(t, func(m *model.Membership) { m.WorkspaceID = other })
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newScheduleLaunchFixture(t)
			own, err := f.service.Mint(f.ctx, f.person, f.scope("own"))
			if err != nil {
				t.Fatal(err)
			}
			scheduled, err := f.service.Mint(f.ctx, f.issue(t, "scheduled"), f.scope("scheduled"))
			if err != nil {
				t.Fatal(err)
			}
			change(t, f)
			ownP, _, ownErr := f.service.Resolve(f.ctx, own)
			schedP, _, schedErr := f.service.Resolve(f.ctx, scheduled)
			if name == "right revoked" {
				// A demotion narrows a running session to the new role at once, the owner's
				// own and the scheduled one alike: it writes nothing more.
				ownRole, _ := ownP.RoleIn(f.tenant)
				schedRole, _ := schedP.RoleIn(f.tenant)
				if ownErr != nil || schedErr != nil || ownRole != auth.RoleViewer || schedRole != auth.RoleViewer {
					t.Fatalf("after %s: own %s %v, scheduled %s %v; want both narrowed to viewer", name, ownRole, ownErr, schedRole, schedErr)
				}
			} else if ownErr == nil || schedErr == nil || !sameCause(ownErr, schedErr) {
				t.Fatalf("after %s: own session %v, scheduled session %v; want both refused alike", name, ownErr, schedErr)
			}
			_, _, ownSweep := f.service.CheckOwnerAccess(f.ctx, f.tenant, "own")
			_, _, schedSweep := f.service.CheckOwnerAccess(f.ctx, f.tenant, "scheduled")
			if !sameCause(ownSweep, schedSweep) {
				t.Fatalf("after %s: owner sweep own=%v scheduled=%v; want the same", name, ownSweep, schedSweep)
			}
			// And the worker's next start is refused before anything is minted.
			if _, err := f.a.IssueScheduleLaunchCredential(f.ctx, systemWorker(t), f.spec("next")); err == nil && name != "right revoked" && name != "confined elsewhere" {
				t.Fatalf("after %s the worker still issued a schedule-launch credential", name)
			}
		})
	}
}

func sameCause(a, b error) bool {
	for _, cause := range []error{auth.ErrSessionAccessEnded, auth.ErrSessionAccessChanged, auth.ErrUnauthenticated, auth.ErrSessionCredentialExpired} {
		if errors.Is(a, cause) != errors.Is(b, cause) {
			return false
		}
	}
	return (a == nil) == (b == nil)
}
