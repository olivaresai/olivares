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
)

// the Business distribution row 1: the one local-group writer asks what the
// Business build's own copy asks, so the overlay copy can go. Every write needs an
// administrator; a name is trimmed and an empty one refused; a join to a group that holds
// an admin-capable scoped grant, or whose grants cannot be asked, needs the owner.
func TestLocalGroupWriterAsksAdministratorAndOwnerAuthority(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	login := func(email, role string) auth.Principal {
		t.Helper()
		if _, err := a.CreateUser(ctx, super, auth.NewUser{Email: email, Password: "fixturepass1", Tenant: tenant, Role: role}); err != nil {
			t.Fatal(err)
		}
		tok, _, err := a.Login(ctx, email, "fixturepass1", "1.1.1.1")
		if err != nil {
			t.Fatal(err)
		}
		p, err := a.Authenticate(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	admin := login("adm@acme.test", auth.RoleAdmin)
	owner := login("own@acme.test", auth.RoleOwner)
	editor := login("ed@acme.test", auth.RoleEditor)

	if _, err := a.CreateLocalGroup(ctx, editor, tenant, "Legal"); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an editor making a group: %v, want ErrRoleCeiling", err)
	}
	if _, err := a.CreateLocalGroup(ctx, admin, tenant, "   "); !errors.Is(err, auth.ErrLocalGroupNameEmpty) {
		t.Fatalf("a blank name: %v, want ErrLocalGroupNameEmpty", err)
	}
	g, err := a.CreateLocalGroup(ctx, admin, tenant, "  Legal  ")
	if err != nil || g.DisplayName != "Legal" {
		t.Fatalf("an administrator making « Legal »: %+v %v, want the trimmed name", g, err)
	}

	held := func(answer bool) func(context.Context, model.TenantID, []string) (bool, error) {
		return func(_ context.Context, _ model.TenantID, groups []string) (bool, error) {
			if len(groups) == 0 || groups[0] != g.ID.String() {
				t.Errorf("the grant question named %v, want the group's chain starting at %s", groups, g.ID)
			}
			return answer, nil
		}
	}
	if err := a.SetLocalGroupMember(ctx, editor, tenant, g.ID, editor.UserID, true, held(false)); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an editor filling a group: %v, want ErrRoleCeiling", err)
	}
	if err := a.SetLocalGroupMember(ctx, admin, tenant, g.ID, editor.UserID, true, held(true)); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an administrator adding to a group that holds an admin grant: %v, want ErrRoleCeiling", err)
	}
	if err := a.SetLocalGroupMember(ctx, admin, tenant, g.ID, editor.UserID, true, nil); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an administrator adding with no answer about the grants: %v, want ErrRoleCeiling", err)
	}
	if err := a.SetLocalGroupMember(ctx, owner, tenant, g.ID, editor.UserID, true, held(true)); err != nil {
		t.Fatalf("the owner adding to a group that holds an admin grant: %v", err)
	}
	if err := a.SetLocalGroupMember(ctx, admin, tenant, g.ID, admin.UserID, true, held(false)); err != nil {
		t.Fatalf("an administrator adding to a group with no admin grant: %v", err)
	}
	failing := func(context.Context, model.TenantID, []string) (bool, error) {
		return false, errors.New("grants unreadable")
	}
	if err := a.SetLocalGroupMember(ctx, owner, tenant, g.ID, owner.UserID, true, failing); err == nil {
		t.Fatal("a join whose grants cannot be read was admitted")
	}
	if err := a.DeleteLocalGroup(ctx, editor, tenant, g.ID); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("an editor removing the group: %v, want ErrRoleCeiling", err)
	}
	if err := a.DeleteLocalGroup(ctx, admin, tenant, g.ID); err != nil {
		t.Fatalf("an administrator removing the group: %v", err)
	}
}
