// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"slices"
	"testing"
)

// The helpdesk's reach rests on two catalog facts. The
// organization's member directory (user:read) may be delegated at tenant scope, as the other
// exact reads are, so a person who supports the others finds them without administering them;
// no IAM write becomes grantable with it. The read of other people's sessions for what they
// are (sessions:oversight:read) is an administrator's read: no role below admin holds it by
// its tier, so a viewer or an editor gets it only from a grant.
func TestTheHelpdeskReachIsGrantedNeverHeldByTier(t *testing.T) {
	if !IsGrantablePermission("user:read") || !slices.Contains(TenantGrantablePermissions(), "user:read") {
		t.Fatal("user:read is not grantable at tenant scope")
	}
	for _, write := range []Permission{"user:write", "user:admin"} {
		if IsGrantablePermission(write) {
			t.Fatalf("%s became grantable with the member directory", write)
		}
	}
	const oversight Permission = "sessions:oversight:read"
	for role, want := range map[string]bool{RoleViewer: false, RoleMember: false, RoleEditor: false, RoleAdmin: true, RoleOwner: true} {
		if got := RoleGrants(role, oversight); got != want {
			t.Fatalf("RoleGrants(%s, %s) = %v, want %v", role, oversight, got, want)
		}
	}
	if _, ok := adminReadPerms[oversight]; !ok {
		t.Fatalf("%s is not among the administrator's reads", oversight)
	}
}

// AdminReadPerms lists exactly the administrator reads, sorted, and hands out a copy.
func TestAdminReadPermsListsTheAdministratorReads(t *testing.T) {
	got := AdminReadPerms()
	if len(got) != len(adminReadPerms) || !slices.IsSorted(got) {
		t.Fatalf("AdminReadPerms = %v, want the %d administrator reads sorted", got, len(adminReadPerms))
	}
	for _, p := range got {
		if _, ok := adminReadPerms[p]; !ok {
			t.Errorf("%s is listed and is no administrator read", p)
		}
	}
	got[0] = "MUTATED"
	if slices.Contains(AdminReadPerms(), "MUTATED") {
		t.Error("AdminReadPerms must return a copy")
	}
}
