// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
)

// A target that names people matches the person who started a session only while
// that person is a member of the organization, and a group only while the person is
// in it. Someone who is no longer a member is matched by nothing, whatever target
// still names them, and a member of another organization is not matched here.
func TestMCPTargetMatchesOnlyACurrentMemberAndTheirGroups(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme, other := provisionTenant(t, st, "acme"), provisionTenant(t, st, "other")
	ana, _ := mustMember(t, ctx, a, super, acme, "ana@acme.test", auth.RoleEditor)
	luis, _ := mustMember(t, ctx, a, super, acme, "luis@acme.test", auth.RoleEditor)
	outsider, _ := mustMember(t, ctx, a, super, other, "eva@other.test", auth.RoleEditor)
	accounting := authtest.Group(t, st, acme, "Accounting", "accounting", ana, outsider).Group.ID
	svc := auth.NewMCPGatewayStore(st)
	person := auth.MCPGatewayTarget{Kind: auth.MCPTargetUser, ID: ana.String()}
	group := auth.MCPGatewayTarget{Kind: auth.MCPTargetGroup, ID: accounting.String()}
	matches := func(tenant model.TenantID, user model.ID, target auth.MCPGatewayTarget) bool {
		t.Helper()
		launcher, err := svc.Launcher(ctx, tenant, user)
		if err != nil {
			t.Fatal(err)
		}
		return launcher.Matches(user, target)
	}
	for name, tc := range map[string]struct {
		user   model.ID
		target auth.MCPGatewayTarget
		want   bool
	}{
		"the person named":                             {ana, person, true},
		"a colleague":                                  {luis, person, false},
		"a member of the group":                        {ana, group, true},
		"a colleague outside the group":                {luis, group, false},
		"a group row of another organization's member": {outsider, group, false},
		"nobody (a session no person started)":         {model.ID(""), person, false},
		"a target that names no person":                {ana, auth.MCPGatewayTarget{Kind: "workspace", ID: ana.String()}, false},
	} {
		if got := matches(acme, tc.user, tc.target); got != tc.want {
			t.Errorf("%s: matches = %v, want %v", name, got, tc.want)
		}
	}
	if matches(other, ana, person) {
		t.Error("a person is matched in an organization they are not a member of")
	}
	// The person leaves the organization: the targets stay, and match nothing.
	if err := a.RemoveMember(ctx, super, acme, ana); err != nil {
		t.Fatal(err)
	}
	if matches(acme, ana, person) || matches(acme, ana, group) {
		t.Error("a person who left the organization is still matched by a target")
	}
}
