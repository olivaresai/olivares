// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person who left an organization is one removed from it, suspended in it, or whose
// account was deactivated, and an id no account holds. Everyone who still works in it
// stays out of the answer: the deployment's superadmin, who is no member of it, and a
// member whom only another organization suspended.
func TestPeopleWhoLeftAreTheRemovedSuspendedAndDeactivated(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "larkspur")
	other := provisionTenant(t, st, "harbor")
	ids := map[string]model.ID{}
	for _, who := range []string{"emma", "removed", "suspended", "deactivated", "elsewhere"} {
		ids[who], _ = mustMember(t, ctx, a, super, tenant, who+"@larkspur.example", auth.RoleEditor)
	}
	if err := a.RemoveMember(ctx, super, tenant, ids["removed"]); err != nil {
		t.Fatal(err)
	}
	for _, x := range []model.TenantExclusion{
		{UserID: ids["suspended"], TargetTenantID: tenant, Kind: model.ExclusionSuspend, CreatedBy: super.Actor()},
		{UserID: ids["elsewhere"], TargetTenantID: other, Kind: model.ExclusionSuspend, CreatedBy: super.Actor()},
	} {
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.TenantExclusions().Create(ctx, x)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		user, err := as.Users().Get(ctx, ids["deactivated"])
		if err != nil {
			return err
		}
		user.Status = model.StatusInactive
		_, err = as.Users().Update(ctx, user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	unknown := model.NewID()
	asked := []model.ID{super.UserID, ids["emma"], ids["removed"], ids["suspended"], ids["deactivated"], ids["elsewhere"], unknown, ids["removed"]}
	left, err := a.PeopleWhoLeft(ctx, tenant, asked)
	if err != nil {
		t.Fatal(err)
	}
	want := map[model.ID]bool{ids["removed"]: true, ids["suspended"]: true, ids["deactivated"]: true, unknown: true}
	if len(left) != len(want) {
		t.Errorf("people who left = %v, want %v", left, want)
	}
	for id := range want {
		if !left[id] {
			t.Errorf("%s is not among the people who left: %v", id, left)
		}
	}
	for _, who := range []string{"emma", "elsewhere"} {
		if left[ids[who]] {
			t.Errorf("%s still works in the organization, yet is among the people who left", who)
		}
	}
	if left[super.UserID] {
		t.Error("the deployment's superadmin is among the people who left")
	}
	if _, err := a.PeopleWhoLeft(ctx, model.SystemTenantID, asked); err == nil {
		t.Error("PeopleWhoLeft of the system tenant answered, want a refusal")
	}

	// PeopleRemoved excludes temporarily suspended active members: only removed,
	// deactivated, or unknown accounts have left.
	removed, err := a.PeopleRemoved(ctx, tenant, asked)
	if err != nil {
		t.Fatal(err)
	}
	wantRemoved := map[model.ID]bool{ids["removed"]: true, ids["deactivated"]: true, unknown: true}
	if len(removed) != len(wantRemoved) {
		t.Errorf("people removed = %v, want %v", removed, wantRemoved)
	}
	for id := range wantRemoved {
		if !removed[id] {
			t.Errorf("%s is not among the removed people: %v", id, removed)
		}
	}
	for _, who := range []string{"emma", "suspended", "elsewhere"} {
		if removed[ids[who]] {
			t.Errorf("%s is still a member of the organization, yet is among PeopleRemoved", who)
		}
	}
	if removed[super.UserID] {
		t.Error("the deployment's superadmin is among PeopleRemoved")
	}
	if _, err := a.PeopleRemoved(ctx, model.SystemTenantID, asked); err == nil {
		t.Error("PeopleRemoved of the system tenant answered, want a refusal")
	}
}
