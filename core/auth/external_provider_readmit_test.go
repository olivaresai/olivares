// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// externalTrail is what the store holds of user in the fixture's organization: its
// memberships there and its sign-in sessions that are not revoked.
func externalTrail(t *testing.T, f *externalFixture, user model.ID) (memberships []model.Membership, liveSessions int) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.AuthView(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: user.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: f.tenant.String()},
		}, Limit: 10})
		if err != nil {
			return err
		}
		memberships = ms
		ss, _, err := as.Sessions().List(ctx, model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: user.String()}}, Limit: 100})
		for _, s := range ss {
			if !s.Revoked {
				liveSessions++
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return memberships, liveSessions
}

// retireNow marks user's retirement from the fixture's organization complete, as the
// retirement pass does once every module is clean.
func retireNow(t *testing.T, f *externalFixture, user model.ID) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.TenantExclusions().List(ctx, model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: user.String()}}, Limit: 10})
		if err != nil {
			return err
		}
		for _, rec := range rows {
			if rec.TargetTenantID == f.tenant && rec.Kind == model.ExclusionOffboard {
				rec.RetirementState = model.RetirementRetired
				_, err = as.TenantExclusions().Update(ctx, rec)
				return err
			}
		}
		return errors.New("no offboard record to retire")
	}); err != nil {
		t.Fatal(err)
	}
}

// fixtureConnector is the connector reference of the fixture's directory.
const fixtureConnector = "connector-revision-owner"

// withdrawByDirectory removes user from the fixture's organization as its directory does when
// it no longer lists them: the offboard, recorded as the directory's own withdrawal
// (auth.DirectoryWithdrawalActor, the actor the enterprise's LDAP sync records).
func withdrawByDirectory(t *testing.T, f *externalFixture, user model.ID) {
	t.Helper()
	withdrawByConnector(t, f, user, fixtureConnector)
}

func withdrawByConnector(t *testing.T, f *externalFixture, user model.ID, connectorRef string) {
	t.Helper()
	actor, err := auth.DirectoryWithdrawalActor(connectorRef)
	if err != nil {
		t.Fatal(err)
	}
	offboardAs(t, f, user, actor, "ldap.withdraw")
}

// eraseFromTenant erases user from the fixture's organization as the tenant's erasure request does
// (cmd/olivares erasurewiring.go) and says whether it anonymized the account.
func eraseFromTenant(t *testing.T, f *externalFixture, user model.ID) (anonymized bool) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		seen, err := as.Users().Get(ctx, user)
		if err != nil {
			return err
		}
		erased, err := f.a.EraseFromTenant(ctx, as, seen, f.tenant)
		anonymized = erased.Anonymized
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return anonymized
}

// eraseWhileHeldElsewhere erases user from the fixture's organization while another organization
// holds the account, so the account keeps its names; then that organization lets the person go.
func eraseWhileHeldElsewhere(t *testing.T, f *externalFixture, user model.ID) {
	t.Helper()
	ctx := context.Background()
	other := provisionTenant(t, f.st, "holds-the-account")
	membership := func(write func(as store.AuthScope) error) {
		t.Helper()
		if err := f.st.AuthMutate(ctx, write); err != nil {
			t.Fatal(err)
		}
	}
	var held model.Membership
	membership(func(as store.AuthScope) (err error) {
		held, err = as.Memberships().Create(ctx, model.Membership{UserID: user, TargetTenantID: other, Role: auth.RoleViewer})
		return err
	})
	if eraseFromTenant(t, f, user) {
		t.Fatal("the erasure anonymized an account another organization holds")
	}
	membership(func(as store.AuthScope) error { return as.Memberships().Delete(ctx, held.ID) })
}

func offboardAs(t *testing.T, f *externalFixture, user model.ID, actor auth.Principal, cause string) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := f.a.OffboardFromTenant(ctx, as, actor, user, f.tenant, cause)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// signIn signs the fixture's person in through the directory to a session.
func signIn(t *testing.T, f *externalFixture) model.User {
	t.Helper()
	user, admission, err := f.prepare()
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.a.CompleteExternalLogin(context.Background(), user, "10.0.0.4", admission, "auth.directory.login", nil)
	if err != nil || result.Session.ID.IsZero() {
		t.Fatalf("the sign-in issued no session: %+v, %v", result.Session, err)
	}
	return user
}

// TestExternalProviderReadmitsAPersonTheDirectoryListsAgain:
// the directory that signed a person in withdrew them. When it lists them again and verifies
// their sign-in, the sign-in re-admits them as SCIM re-provision does: while the withdrawal's
// retirement has not completed it is refused with ErrRetirementPending and writes nothing; once
// it has, they come back as a new member and the record is lifted. A person an administrator
// removed stays removed whatever the directory says, and so does anyone where SCIM is the
// authority.
func TestExternalProviderReadmitsAPersonTheDirectoryListsAgain(t *testing.T) {
	ctx := context.Background()
	f := newExternalFixture(t)
	f.activate(t)
	user := signIn(t, f)
	first, live := externalTrail(t, f, user.ID)
	if len(first) != 1 || live != 1 {
		t.Fatalf("the first sign-in left %d memberships and %d live sessions, want 1 and 1", len(first), live)
	}
	withdrawByDirectory(t, f, user.ID)
	withdrawn, found, err := f.a.RetirementRecord(ctx, user.ID, f.tenant)
	if err != nil || !found {
		t.Fatalf("no retirement record after the directory's withdrawal (%v)", err)
	}

	// The directory lists the person again before the withdrawal's retirement has completed.
	if again, _, err := f.prepare(); !errors.Is(err, auth.ErrRetirementPending) || !again.ID.IsZero() {
		t.Fatalf("a sign-in during the retirement = %v, %v; want ErrRetirementPending", again.ID, err)
	}
	if ms, live := externalTrail(t, f, user.ID); len(ms) != 0 || live != 0 {
		t.Fatalf("the refused sign-in left %d memberships and %d live sessions", len(ms), live)
	}
	if rec, _, err := f.a.RetirementRecord(ctx, user.ID, f.tenant); err != nil || rec.RetirementState != withdrawn.RetirementState || rec.RetirementGeneration != withdrawn.RetirementGeneration || rec.CreatedBy != withdrawn.CreatedBy {
		t.Fatalf("the refused sign-in changed the retirement record: %+v, was %+v (%v)", rec, withdrawn, err)
	}

	// The retirement completes: the next sign-in re-admits them, as a new member.
	retireNow(t, f, user.ID)
	again, admission, err := f.prepare()
	if err != nil || again.ID != user.ID || admission == nil || admission.SessionScope() != f.tenant {
		t.Fatalf("the sign-in once the retirement completed = %v, %v; want the same account re-admitted", again.ID, err)
	}
	ms, live := externalTrail(t, f, user.ID)
	if len(ms) != 1 || ms[0].ID == first[0].ID {
		t.Fatalf("after the re-admission the person holds %+v, want one new membership", ms)
	}
	if live != 0 {
		t.Errorf("the re-admitted person holds %d sign-in sessions from before", live)
	}
	// The organization reads the readmission, by the directory's operator, on its own ledger.
	if readmits := tenantEventsNamed(t, ctx, f.st, f.tenant, "membership.readmit"); len(readmits) != 1 || readmits[0].TargetID != user.ID || readmits[0].Meta["role"] != ms[0].Role {
		t.Errorf("the organization's ledger holds the readmissions %+v, want this one with role %s", readmits, ms[0].Role)
	}
	if _, err := f.a.CompleteExternalLogin(ctx, again, "10.0.0.4", admission, "auth.directory.login", nil); err != nil {
		t.Fatalf("the re-admitted person's sign-in did not complete: %v", err)
	}
	if _, live := externalTrail(t, f, user.ID); live != 1 {
		t.Errorf("after the re-admitted sign-in the person holds %d live sessions, want the new one", live)
	}
	if rec, found, err := f.a.RetirementRecord(ctx, user.ID, f.tenant); err != nil || !found || rec.RetirementState != model.RetirementLifted {
		t.Errorf("the retirement record after the re-admission = %+v (found %v, %v), want lifted", rec, found, err)
	}

	// An administrator removes the person: the directory listing them does not bring them back.
	if err := f.a.RemoveMember(ctx, f.super, f.tenant, user.ID); err != nil {
		t.Fatal(err)
	}
	retireNow(t, f, user.ID)
	if again, _, err := f.prepare(); !errors.Is(err, auth.ErrUnauthenticated) || !again.ID.IsZero() {
		t.Fatalf("a sign-in after an administrator's removal = %v, %v; want refused", again.ID, err)
	}
	if ms, _ := externalTrail(t, f, user.ID); len(ms) != 0 {
		t.Fatalf("a sign-in re-admitted a person an administrator removed: %+v", ms)
	}

	// Where SCIM is the authority, a sign-in admits nobody, a person the directory withdrew
	// included. The administrator re-admits the person first, so the directory can withdraw them.
	if _, err := f.a.GrantMembership(ctx, f.super, user.ID, f.tenant, auth.RoleViewer, model.ID("")); err != nil {
		t.Fatalf("the administrator re-admits the person: %v", err)
	}
	withdrawByDirectory(t, f, user.ID)
	retireNow(t, f, user.ID)
	in := externalInput(true)
	in.SCIMAuthoritative = true
	if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "corp", in); err != nil {
		t.Fatal(err)
	}
	if again, _, err := f.prepare(); !errors.Is(err, auth.ErrUnauthenticated) || !again.ID.IsZero() {
		t.Fatalf("a sign-in where SCIM is the authority = %v, %v; want refused", again.ID, err)
	}
	if ms, _ := externalTrail(t, f, user.ID); len(ms) != 0 {
		t.Fatalf("a sign-in where SCIM is the authority re-admitted the person: %+v", ms)
	}
}

// TestExternalProviderKeepsOutAPersonAnErasureRemoved: a person a tenant's erasure removed is not
// re-admitted whatever the directory says, when the account kept its names because another
// organization held it. Whichever came first: the erasure of a member, or the erasure of a person
// the directory had already withdrawn, whose offboard otherwise writes nothing and leaves the
// directory's name on the record. A withdrawal by another directory is not this directory's to
// undo either.
func TestExternalProviderKeepsOutAPersonAnErasureRemoved(t *testing.T) {
	for name, remove := range map[string]func(*testing.T, *externalFixture, model.ID){
		"erased a member": func(t *testing.T, f *externalFixture, user model.ID) {
			eraseWhileHeldElsewhere(t, f, user)
		},
		"erased after the directory withdrew them": func(t *testing.T, f *externalFixture, user model.ID) {
			withdrawByDirectory(t, f, user)
			eraseWhileHeldElsewhere(t, f, user)
		},
		"the directory withdrew them after the erasure": func(t *testing.T, f *externalFixture, user model.ID) {
			eraseWhileHeldElsewhere(t, f, user)
			withdrawByDirectory(t, f, user)
		},
		"another directory withdrew them": func(t *testing.T, f *externalFixture, user model.ID) {
			withdrawByConnector(t, f, user, "another-connector")
		},
		"a connector whose reference extends this one's withdrew them": func(t *testing.T, f *externalFixture, user model.ID) {
			withdrawByConnector(t, f, user, fixtureConnector+":b")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newExternalFixture(t)
			f.activate(t)
			user := signIn(t, f)
			remove(t, f, user.ID)
			retireNow(t, f, user.ID)
			if again, _, err := f.prepare(); !errors.Is(err, auth.ErrUnauthenticated) || !again.ID.IsZero() {
				t.Fatalf("a sign-in through the directory = %v, %v; want refused", again.ID, err)
			}
			if ms, live := externalTrail(t, f, user.ID); len(ms) != 0 || live != 0 {
				t.Fatalf("the refused sign-in left %d memberships and %d live sessions", len(ms), live)
			}
		})
	}
}

// TestADirectoryThatStillListsAnErasedPersonSignsInANewAccount: an erasure that anonymized the
// account keeps nothing to recognize the person by, so while the directory still lists them their
// next sign-in is a new person's: a new account, with the role a new person gets and nothing of
// the erased one, whose row stays as the erasure left it.
func TestADirectoryThatStillListsAnErasedPersonSignsInANewAccount(t *testing.T) {
	for name, before := range map[string]func(*testing.T, *externalFixture, model.ID){
		"a member":                      func(*testing.T, *externalFixture, model.ID) {},
		"someone the directory removed": withdrawByDirectory,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newExternalFixture(t)
			f.activate(t)
			erased := signIn(t, f)
			first, _ := externalTrail(t, f, erased.ID)
			if _, err := f.a.GrantMembership(ctx, f.super, erased.ID, f.tenant, auth.RoleAdmin, ""); err != nil {
				t.Fatal(err)
			}
			before(t, f, erased.ID)
			if !eraseFromTenant(t, f, erased.ID) {
				t.Fatal("the erasure left the account of a person no other organization has")
			}

			back := signIn(t, f)
			if back.ID == erased.ID || back.Email != f.builder.identity.Email {
				t.Fatalf("the directory's sign-in is account %s %q, want a new account of the person it lists", back.ID, back.Email)
			}
			if ms, live := externalTrail(t, f, back.ID); len(ms) != 1 || ms[0].Role != first[0].Role || live != 1 {
				t.Errorf("the new account holds %+v and %d sessions, want one membership with the role %s of a new person", ms, live, first[0].Role)
			}
			if ms, live := externalTrail(t, f, erased.ID); len(ms) != 0 || live != 0 {
				t.Errorf("the erased account holds %d memberships and %d live sessions", len(ms), live)
			}
			if err := f.st.AuthView(ctx, func(as store.AuthScope) error {
				u, err := as.Users().Get(ctx, erased.ID)
				if err == nil && !auth.AccountErased(u) {
					t.Errorf("the erased account reads %q %q after the sign-in", u.Email, u.DisplayName)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestTheDirectoryDoesNotReadmitAPersonWhoIsAMemberElsewhere: a person the directory withdrew
// may since have joined another organization, which signs her in with her own ways in. The
// directory listing her again does not re-admit her here on them: her sign-in is refused, as
// for any account this organization does not alone govern, and nothing is written (no
// membership, the retirement record not lifted).
func TestTheDirectoryDoesNotReadmitAPersonWhoIsAMemberElsewhere(t *testing.T) {
	ctx := context.Background()
	f := newExternalFixture(t)
	f.activate(t)
	user := signIn(t, f)
	withdrawByDirectory(t, f, user.ID)
	retireNow(t, f, user.ID)
	other := provisionTenant(t, f.st, "external-elsewhere")
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Memberships().Create(ctx, model.Membership{UserID: user.ID, TargetTenantID: other, Role: auth.RoleViewer})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	retired, _, err := f.a.RetirementRecord(ctx, user.ID, f.tenant)
	if err != nil {
		t.Fatal(err)
	}

	if again, _, err := f.prepare(); !errors.Is(err, auth.ErrUnauthenticated) || !again.ID.IsZero() {
		t.Fatalf("the directory's sign-in of a person who is a member elsewhere = %v, %v; want refused", again.ID, err)
	}
	if ms, live := externalTrail(t, f, user.ID); len(ms) != 0 || live != 0 {
		t.Fatalf("the refused sign-in left %d memberships and %d live sessions here", len(ms), live)
	}
	if rec, _, err := f.a.RetirementRecord(ctx, user.ID, f.tenant); err != nil || rec.RetirementState != model.RetirementRetired || rec.Version != retired.Version {
		t.Errorf("the refused sign-in wrote the retirement record: %+v, was %+v (%v)", rec, retired, err)
	}
}
