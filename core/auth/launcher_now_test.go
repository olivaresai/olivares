// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A grant asked after a launch is asked with the launch's principal holding the groups the
// person is in now: Ana launched while in Accounting; once she leaves it, the
// principal the grant is asked with is in no group there, and once she leaves the
// organization, in none at all. Her role and everything else of the launch stay as they were.
func TestLauncherNowReadsTheGroupsAPersonIsInNow(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme := provisionTenant(t, st, "acme")
	ana, _ := mustMember(t, ctx, a, super, acme, "ana@acme.test", auth.RoleEditor)
	accounting := authtest.Group(t, st, acme, "Accounting", "accounting", ana).Group.ID
	launch, found, err := a.PrincipalForUser(ctx, ana.String(), auth.AAL1)
	if err != nil || !found || !slices.Contains(launch.GroupsIn(acme), accounting.String()) {
		t.Fatalf("Ana's principal at the launch = %v (found %v, %v), want her in Accounting", launch.GroupsIn(acme), found, err)
	}
	now, err := a.LauncherNow(ctx, acme, launch)
	if err != nil || !slices.Equal(now.GroupsIn(acme), launch.GroupsIn(acme)) {
		t.Fatalf("while nothing changed LauncherNow = %v, %v; want the launch's groups", now.GroupsIn(acme), err)
	}

	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.GroupMembers().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "group_id", Op: model.OpEq, Value: accounting.String()},
			{Column: "user_id", Op: model.OpEq, Value: ana.String()},
		}, Limit: 1})
		if err != nil || len(rows) != 1 {
			t.Fatalf("Ana is in Accounting %d times: %v", len(rows), err)
		}
		return as.GroupMembers().Delete(ctx, rows[0].ID)
	}); err != nil {
		t.Fatal(err)
	}
	now, err = a.LauncherNow(ctx, acme, launch)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(now.GroupsIn(acme), accounting.String()) {
		t.Errorf("after Ana left Accounting the principal a grant is asked with is still in it: %v", now.GroupsIn(acme))
	}
	if !slices.Contains(launch.GroupsIn(acme), accounting.String()) {
		t.Error("LauncherNow changed the launch's own principal")
	}
	if role, _ := now.RoleIn(acme); now.UserID != ana || role != auth.RoleEditor {
		t.Errorf("LauncherNow changed more than the groups: user %v, role %q", now.UserID, role)
	}

	if err := a.RemoveMember(ctx, super, acme, ana); err != nil {
		t.Fatal(err)
	}
	if now, err = a.LauncherNow(ctx, acme, launch); err != nil || len(now.GroupsIn(acme)) != 0 {
		t.Errorf("after Ana left the organization LauncherNow = %v, %v; want no group", now.GroupsIn(acme), err)
	}
	if same, err := a.LauncherNow(ctx, acme, super); err != nil || !same.Superadmin || !slices.Equal(same.GroupsIn(acme), super.GroupsIn(acme)) {
		t.Errorf("a superadmin is not returned as it is: %v", err)
	}
}
