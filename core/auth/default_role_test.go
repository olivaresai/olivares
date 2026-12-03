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

// An organization's default role is viewer until an administrator chooses another
// one of the existing roles, never above admin. Each change is on the tenant's ledger,
// and another organization keeps its own.
func TestDefaultRoleIsViewerUntilAnAdministratorChoosesAnother(t *testing.T) {
	f := newScopeFixture(t)
	ctx := context.Background()
	if got, err := f.a.DefaultRole(ctx, f.tA); err != nil || got != auth.RoleViewer {
		t.Fatalf("unset default role = %q (%v), want viewer", got, err)
	}
	for _, refused := range []string{auth.RoleOwner, "", "boss", "Editor"} {
		if err := f.a.SetDefaultRole(ctx, f.super, f.tA, refused); !errors.Is(err, auth.ErrInvalidRole) {
			t.Errorf("SetDefaultRole(%q) = %v, want ErrInvalidRole", refused, err)
		}
	}
	// The member role exists only where the build offers it.
	if err := f.a.SetDefaultRole(ctx, f.super, f.tA, auth.RoleMember); !errors.Is(err, auth.ErrRoleUnavailable) {
		t.Errorf("SetDefaultRole(member) without the member role = %v, want ErrRoleUnavailable", err)
	}
	for _, role := range []string{auth.RoleEditor, auth.RoleAdmin, auth.RoleViewer, auth.RoleEditor} {
		if err := f.a.SetDefaultRole(ctx, f.super, f.tA, role); err != nil {
			t.Fatalf("SetDefaultRole(%s) = %v", role, err)
		}
		if got, err := f.a.DefaultRole(ctx, f.tA); err != nil || got != role {
			t.Fatalf("default role after setting %s = %q (%v)", role, got, err)
		}
	}
	if got, err := f.a.DefaultRole(ctx, f.tB); err != nil || got != auth.RoleViewer {
		t.Fatalf("another organization's default role = %q (%v), want viewer", got, err)
	}
	n := 0
	if err := f.st.View(ctx, f.tA, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(e model.AuditEvent) error {
			if e.Action == "membership.default_role.set" {
				n++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("%d membership.default_role.set events, want 4 (one per change)", n)
	}
}

// A tenant administrator may set any default up to admin; a principal may not set a
// default above its own role.
func TestDefaultRoleNeverAboveTheActor(t *testing.T) {
	f := newScopeFixture(t)
	ctx := context.Background()
	_, admin := mustMember(t, ctx, f.a, f.super, f.tA, "admin@a.test", auth.RoleAdmin)
	if err := f.a.SetDefaultRole(ctx, admin, f.tA, auth.RoleAdmin); err != nil {
		t.Fatalf("an admin setting admin = %v", err)
	}
	_, editor := mustMember(t, ctx, f.a, f.super, f.tA, "editor@a.test", auth.RoleEditor)
	if err := f.a.SetDefaultRole(ctx, editor, f.tA, auth.RoleAdmin); err == nil {
		t.Fatal("an editor set the default role to admin")
	}
}

// A person's first sign-in through the organization's identity provider lands with the
// configured default role, in that organization only.
func TestSSOFirstSignInLandsWithTheDefaultRole(t *testing.T) {
	f := newScopeFixture(t)
	ctx := context.Background()
	seedConfig(t, f.st, f.tA, "default", "https://idp.a.test", "a.test")
	if err := f.a.SetDefaultRole(ctx, f.super, f.tA, auth.RoleEditor); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.a.CompleteSSO(ctx, auth.FederatedIdentity{
		Issuer: "https://idp.a.test", Subject: "keycloak-1", Email: "new@a.test",
	}, scopeIP, f.tA, false); err != nil {
		t.Fatalf("first sign-in: %v", err)
	}
	u, ok := f.account(t, "new@a.test")
	if !ok {
		t.Fatal("no account provisioned")
	}
	ms := f.memberships(t, u.ID)
	if len(ms) != 1 || ms[0].TargetTenantID != f.tA || ms[0].Role != auth.RoleEditor {
		t.Fatalf("memberships = %+v, want one editor membership in the provider's tenant", ms)
	}
}

// A person's first sign-in through the organization's directory (LDAP, AD) lands with
// the configured default role.
func TestDirectoryFirstSignInLandsWithTheDefaultRole(t *testing.T) {
	f := newExternalFixture(t)
	f.activate(t)
	ctx := context.Background()
	if err := f.a.SetDefaultRole(ctx, f.super, f.tenant, auth.RoleEditor); err != nil {
		t.Fatal(err)
	}
	user, _, err := f.prepare()
	if err != nil {
		t.Fatalf("first directory sign-in: %v", err)
	}
	var ms []model.Membership
	if err := f.st.AuthView(ctx, func(as store.AuthScope) error {
		var e error
		ms, e = rowsWhere(ctx, as.Memberships().List, "user_id", user.ID.String())
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].Role != auth.RoleEditor || ms[0].TargetTenantID != f.tenant {
		t.Fatalf("memberships = %+v, want one editor membership in the directory's tenant", ms)
	}
}

// A tenant with no organization row has no setting to read: the role a person created
// there receives stays viewer, as it was before the setting existed, and the read is
// not a refusal.
func TestDefaultRoleOfATenantWithoutAnOrganizationIsViewer(t *testing.T) {
	f := newScopeFixture(t)
	got, err := f.a.DefaultRole(context.Background(), model.NewTenantID())
	if err != nil || got != auth.RoleViewer {
		t.Fatalf("default role of a tenant with no organization = %q (%v), want viewer and no error", got, err)
	}
}

// Where no administrator chose a default, a new person is a member on a server that gives
// the member role (a Business license), and a viewer where it does not: without the
// member role (Community) and where its gate refuses it (an Engineer license). An
// administrator's choice wins in each, viewer included, and it is on the ledger with the
// default it replaced.
func TestAnUnsetDefaultRoleIsMemberOnlyWhereTheServerGivesTheMemberRole(t *testing.T) {
	ctx := context.Background()
	refused := errors.New("the member role needs Business")
	for _, tc := range []struct {
		name string
		gate func() error
		want string
	}{
		{"no member role (Community)", nil, auth.RoleViewer},
		{"a gate that refuses it (Engineer)", func() error { return refused }, auth.RoleViewer},
		{"a gate that gives it (Business)", func() error { return nil }, auth.RoleMember},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopeFixture(t)
			if tc.gate != nil {
				f.a.SetMemberRoleGate(tc.gate)
			}
			if got, err := f.a.DefaultRole(ctx, f.tA); err != nil || got != tc.want {
				t.Fatalf("unset default role = %q (%v), want %s", got, err, tc.want)
			}
			if got, err := f.a.DefaultRole(ctx, model.NewTenantID()); err != nil || got != tc.want {
				t.Fatalf("default role of a tenant with no organization = %q (%v), want %s", got, err, tc.want)
			}
			seedConfig(t, f.st, f.tA, "default", "https://idp.a.test", "a.test")
			if _, _, err := f.a.CompleteSSO(ctx, auth.FederatedIdentity{
				Issuer: "https://idp.a.test", Subject: "unset-1", Email: "unset@a.test",
			}, scopeIP, f.tA, false); err != nil {
				t.Fatalf("first sign-in: %v", err)
			}
			u, ok := f.account(t, "unset@a.test")
			if !ok {
				t.Fatal("no account provisioned")
			}
			if ms := f.memberships(t, u.ID); len(ms) != 1 || ms[0].Role != tc.want {
				t.Fatalf("a new person with the default unset = %+v, want one %s membership", ms, tc.want)
			}

			// The administrator's choice wins: viewer stays viewer where the unset default is member.
			if err := f.a.SetDefaultRole(ctx, f.super, f.tA, auth.RoleViewer); err != nil {
				t.Fatal(err)
			}
			if got, err := f.a.DefaultRole(ctx, f.tA); err != nil || got != auth.RoleViewer {
				t.Fatalf("default role after choosing viewer = %q (%v), want viewer", got, err)
			}
			if _, _, err := f.a.CompleteSSO(ctx, auth.FederatedIdentity{
				Issuer: "https://idp.a.test", Subject: "chosen-1", Email: "chosen@a.test",
			}, scopeIP, f.tA, false); err != nil {
				t.Fatalf("first sign-in after the choice: %v", err)
			}
			u, _ = f.account(t, "chosen@a.test")
			if ms := f.memberships(t, u.ID); len(ms) != 1 || ms[0].Role != auth.RoleViewer {
				t.Fatalf("a new person after the administrator chose viewer = %+v, want one viewer membership", ms)
			}
			// A walked event carries no Meta: the record's details are read as the ledger stores them.
			var previous any
			if err := f.st.View(ctx, f.tA, func(sc store.Scope) error {
				walker, ok := sc.Audit().(store.CanonicalWalker)
				if !ok {
					t.Fatal("the store's audit log does not read its stored metadata")
				}
				return walker.WalkCanonical(ctx, 0, func(e model.AuditEvent, meta string, _ []byte) error {
					if e.Action != "membership.default_role.set" {
						return nil
					}
					var m map[string]any
					if err := json.Unmarshal([]byte(meta), &m); err != nil {
						return err
					}
					previous = m["previous"]
					return nil
				})
			}); err != nil {
				t.Fatal(err)
			}
			if previous != tc.want {
				t.Fatalf("the ledger says the choice replaced %v, want the unset default %s", previous, tc.want)
			}
		})
	}
}
