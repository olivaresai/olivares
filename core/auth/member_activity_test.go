// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// putSession stores one session row for a user, as a sign-in would have left it.
func putSession(t *testing.T, st store.Store, userID model.ID, selector string, mut func(*model.AuthSession)) model.ID {
	t.Helper()
	s := model.AuthSession{
		UserID:     userID,
		Selector:   selector,
		SecretHash: []byte(selector),
		ExpiresAt:  model.NewTimestamp(time.Now().Add(time.Hour)),
		AAL:        1,
	}
	if mut != nil {
		mut(&s)
	}
	var id model.ID
	if err := st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		created, err := as.Sessions().Create(context.Background(), s)
		id = created.ID
		return err
	}); err != nil {
		t.Fatalf("put session %s: %v", selector, err)
	}
	return id
}

// TestMemberActivityCountsLiveSessionsThatActInTheTenant: the People table shows how
// many sessions a member holds and when they were last active. A session counts when it
// is live and can act in THIS tenant (its own scope or an account-scope one); another
// tenant's scoped session, a revoked or expired one and a pairing link never do, and
// never leak another tenant's activity.
func TestMemberActivityCountsLiveSessionsThatActInTheTenant(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme := provisionTenant(t, st, "acme")
	globex := provisionTenant(t, st, "globex")
	const password = "dev-password-1"
	ed, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ed@acme.com", Password: password, Tenant: acme, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	vw, err := a.CreateUser(ctx, super, auth.NewUser{Email: "vw@acme.com", Password: password, Tenant: acme, Role: auth.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}

	// A member who never signed in: no sessions and no last-active time (never invented).
	got, err := a.MemberActivity(ctx, acme, []model.ID{ed.ID, vw.ID})
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	if n := got[ed.ID].ActiveSessions; n != 0 {
		t.Fatalf("ed sessions before any sign-in = %d, want 0", n)
	}
	if got[ed.ID].LastActiveAt != nil {
		t.Fatalf("ed last active before any sign-in = %v, want nil", got[ed.ID].LastActiveAt)
	}

	// Two sign-ins of ed.
	if _, _, err := a.Login(ctx, "ed@acme.com", password, "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	token, _, err := a.Login(ctx, "ed@acme.com", password, "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	// Rows that must NOT count: another tenant's scoped session, an expired one, a revoked
	// one, and a pending pairing link.
	putSession(t, st, ed.ID, "other-tenant", func(s *model.AuthSession) { s.TenantScope = globex })
	source := putSession(t, st, ed.ID, "expired", func(s *model.AuthSession) { s.ExpiresAt = model.NewTimestamp(time.Now().Add(-time.Hour)) })
	putSession(t, st, ed.ID, "revoked", func(s *model.AuthSession) { s.Revoked = true })
	putSession(t, st, ed.ID, "pairing", func(s *model.AuthSession) { s.PairingSourceID = source })

	got, err = a.MemberActivity(ctx, acme, []model.ID{ed.ID, vw.ID})
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	if n := got[ed.ID].ActiveSessions; n != 2 {
		t.Fatalf("ed live sessions = %d, want 2 (the two sign-ins)", n)
	}
	last := got[ed.ID].LastActiveAt
	if last == nil || time.Since(last.Time()) > time.Minute {
		t.Fatalf("ed last active = %v, want just now", last)
	}
	if n := got[vw.ID].ActiveSessions; n != 0 || got[vw.ID].LastActiveAt != nil {
		t.Fatalf("vw = %+v, want no sessions and no last active", got[vw.ID])
	}

	// Signing one out leaves the other.
	p, err := a.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RevokeSession(ctx, p, p.CredID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	got, err = a.MemberActivity(ctx, acme, []model.ID{ed.ID})
	if err != nil {
		t.Fatal(err)
	}
	if n := got[ed.ID].ActiveSessions; n != 1 {
		t.Fatalf("ed live sessions after one sign-out = %d, want 1", n)
	}
}

// TestMemberActivityIsTenantBound: a user who is not a member of the tenant gets no entry,
// so no activity of another tenant's people is readable through it, and the system and
// zero tenants are never enumerable.
func TestMemberActivityIsTenantBound(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme := provisionTenant(t, st, "acme")
	globex := provisionTenant(t, st, "globex")
	const password = "dev-password-1"
	if _, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ed@acme.com", Password: password, Tenant: acme, Role: auth.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	ow, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ow@globex.com", Password: password, Tenant: globex, Role: auth.RoleOwner})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Login(ctx, "ow@globex.com", password, "10.0.0.3"); err != nil {
		t.Fatal(err)
	}
	got, err := a.MemberActivity(ctx, acme, []model.ID{ow.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := got[ow.ID]; leaked {
		t.Fatalf("acme read globex member's activity: %+v", got[ow.ID])
	}
	for _, tenant := range []model.TenantID{model.SystemTenantID, model.TenantID("")} {
		if got, err := a.MemberActivity(ctx, tenant, []model.ID{ow.ID}); err != nil || len(got) != 0 {
			t.Errorf("tenant %q activity = (%d, %v), want (0, nil)", tenant, len(got), err)
		}
	}
}
