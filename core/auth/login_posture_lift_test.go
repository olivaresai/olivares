// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A stored login posture this build cannot enforce, over a deployment that recorded a build
// that did: sign-in stays open to the administrators (superadmin, a tenant's owner or admin)
// and only to them, so they can lift it; everyone else is refused with the reason and the two
// ways out.
func TestLoginComponentAbsent_AdministratorsKeepSigningIn(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	fed := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	super := mustSuperadmin(t, ctx, a)
	a.SetMemberRoleGate(func() error { return nil }) // a store a Business server wrote holds every role
	tenant := provisionTenant(t, st, "r5-roles")
	for _, role := range []string{auth.RoleOwner, auth.RoleAdmin, auth.RoleEditor, auth.RoleMember, auth.RoleViewer} {
		if _, err := a.CreateUser(ctx, super, auth.NewUser{Email: role + "@x.io", Password: "password-123", Tenant: tenant, Role: role}); err != nil {
			t.Fatalf("create the %s: %v", role, err)
		}
	}
	if _, err := a.CreateUser(ctx, super, auth.NewUser{Email: "confined-admin@x.io", Password: "password-123", Tenant: tenant, Role: auth.RoleAdmin, WorkspaceID: model.ID("ws-alpha")}); err != nil {
		t.Fatalf("create the confined admin: %v", err)
	}
	if _, err := a.CreateUser(ctx, super, auth.NewUser{Email: "nobody@x.io", Password: "password-123"}); err != nil {
		t.Fatalf("create the person without a membership: %v", err)
	}
	configureGlobalLoginPosture(t, st)
	recordLoginCapability(t, st)
	installClassified(t, a, fed, false, false, nil)

	if _, _, err := a.Login(ctx, "root@example.com", "bootstrap-pass-123", r5IP); err != nil {
		t.Fatalf("superadmin login = %v, want a session", err)
	}
	for _, email := range []string{auth.RoleOwner + "@x.io", auth.RoleAdmin + "@x.io"} {
		if _, _, err := a.Login(ctx, email, "password-123", r5IP); err != nil {
			t.Fatalf("%s login = %v, want a session", email, err)
		}
	}
	for _, email := range []string{auth.RoleEditor + "@x.io", auth.RoleMember + "@x.io", auth.RoleViewer + "@x.io", "confined-admin@x.io", "nobody@x.io"} {
		_, _, err := a.Login(ctx, email, "password-123", r5IP)
		if !errors.Is(err, auth.ErrSignInAdministratorsOnly) || !errors.Is(err, auth.ErrLoginEnforcementComponentAbsent) {
			t.Fatalf("%s login = %v, want ErrSignInAdministratorsOnly", email, err)
		}
	}
}

// The lift clears the stored posture, writes who lifted what to the audit log, and opens
// sign-in to everyone again; there is then nothing left to lift.
func TestLiftLoginPosture_OpensSignInAndIsAudited(t *testing.T) {
	liftLoginPostureOpensSignIn(t, testStore(t))
}

// The same lift on PostgreSQL, the application role apart from the owner, as a server runs it.
func TestLiftLoginPosture_PostgresOpensSignInAndIsAudited(t *testing.T) {
	st, _ := openLoginCapabilityPostgres(t)
	liftLoginPostureOpensSignIn(t, st)
}

func liftLoginPostureOpensSignIn(t *testing.T, st store.Store) {
	t.Helper()
	ctx := context.Background()
	a := auth.NewAuthenticator(st, nil)
	fed := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	if _, err := a.BootstrapSuperadmin(ctx, r5Email, r5Password); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	r5Member(t, a)
	configureGlobalLoginPosture(t, st)
	recordLoginCapability(t, st)
	installClassified(t, a, fed, false, false, nil)

	got, err := a.StoredLoginPosture(ctx)
	if err != nil || !got.RequireSSO || !got.Refused || got.Enforced {
		t.Fatalf("StoredLoginPosture = %+v, %v; want require-SSO stored and refused, not enforced", got, err)
	}
	if _, _, err := a.Login(ctx, r5MemberEmail, r5MemberPassword, r5IP); !errors.Is(err, auth.ErrSignInAdministratorsOnly) {
		t.Fatalf("member login before the lift = %v, want ErrSignInAdministratorsOnly", err)
	}
	tok, _, err := a.Login(ctx, r5Email, r5Password, r5IP)
	if err != nil {
		t.Fatalf("superadmin login: %v", err)
	}
	admin, err := a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatalf("authenticate the superadmin: %v", err)
	}
	lifted, err := fed.LiftLoginPosture(ctx, admin)
	if err != nil || !lifted {
		t.Fatalf("LiftLoginPosture = %t, %v; want lifted", lifted, err)
	}
	if _, _, err := a.Login(ctx, r5MemberEmail, r5MemberPassword, r5IP); err != nil {
		t.Fatalf("member login after the lift = %v, want a session", err)
	}
	got, err = a.StoredLoginPosture(ctx)
	if err != nil || got.Configured() || got.Refused {
		t.Fatalf("StoredLoginPosture after the lift = %+v, %v; want nothing stored", got, err)
	}
	if again, err := fed.LiftLoginPosture(ctx, admin); err != nil || again {
		t.Fatalf("second LiftLoginPosture = %t, %v; want nothing to lift", again, err)
	}

	var events []model.AuditEvent
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("audit lacks canonical metadata")
		}
		return walker.WalkCanonical(ctx, 0, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action != "auth.login_policy.lifted" {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &e.Meta); err != nil {
				return err
			}
			events = append(events, e)
			return nil
		})
	}); err != nil {
		t.Fatalf("walk the audit log: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("auth.login_policy.lifted events = %d, want 1", len(events))
	}
	if want := "user:" + admin.UserID.String(); events[0].Actor != want {
		t.Fatalf("lift audited under actor %q, want the superadmin %q", events[0].Actor, want)
	}
	if events[0].Meta["require_sso"] != true {
		t.Fatalf("lift audit meta = %v, want what was stored (require_sso true)", events[0].Meta)
	}
}

// Where the posture is enforced, the lift is refused: it is changed in the single sign-on
// settings there.
func TestLiftLoginPosture_RefusedWhereEnforced(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	fed := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	configureGlobalLoginPosture(t, st)
	recordLoginCapability(t, st)
	installClassified(t, a, fed, true, false, &fakeLoginPolicy{})

	lifted, err := fed.LiftLoginPosture(ctx, fedTestActor())
	var inForce interface{ EditionInForce() bool }
	if lifted || !errors.As(err, &inForce) || !inForce.EditionInForce() {
		t.Fatalf("LiftLoginPosture where enforced = %t, %v; want the edition-in-force refusal", lifted, err)
	}
	got, err := a.StoredLoginPosture(ctx)
	if err != nil || !got.RequireSSO || !got.Enforced || got.Refused {
		t.Fatalf("StoredLoginPosture where enforced = %+v, %v; want stored, enforced, not refused", got, err)
	}
}
