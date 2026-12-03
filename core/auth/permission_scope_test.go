// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

func TestScopeableKinds(t *testing.T) {
	kinds := auth.ScopeableKinds()
	if !auth.IsScopeableKind("agent") || !auth.IsScopeableKind("model") || !auth.IsScopeableKind("resource") {
		t.Error("agent/model/resource must be scopeable")
	}
	// IAM / system / unknown kinds are NOT scopeable (their resources are not in the
	// Tree — see the contract's honest limits).
	for _, k := range []string{"membership", "token", "tenant", "system", "nope"} {
		if auth.IsScopeableKind(k) {
			t.Errorf("%q must not be scopeable", k)
		}
	}
	// The member directory is the one IAM read a custom role may grant (the helpdesk finds
	// whom it supports): the user kind carries that read and nothing else, and is still no
	// scope-tree node.
	if !auth.IsScopeableKind("user") || auth.IsTreeScopeableKind("user") {
		t.Error(`"user" must carry its tenant-wide read and stay outside the scope tree`)
	}
	for _, p := range []auth.Permission{"user:write", "user:admin"} {
		if auth.IsGrantablePermission(p) {
			t.Errorf("%q must not be grantable", p)
		}
	}
	// The returned slice is a copy — mutating it must not corrupt the catalog.
	kinds[0] = "MUTATED"
	if auth.IsScopeableKind("MUTATED") {
		t.Error("ScopeableKinds must return a defensive copy")
	}
}

func TestRoleResourcePerms(t *testing.T) {
	has := func(ps []auth.Permission, want string) bool {
		for _, p := range ps {
			if string(p) == want {
				return true
			}
		}
		return false
	}

	viewer := auth.RoleResourcePerms(auth.RoleViewer)
	if !has(viewer, "agent:read") || has(viewer, "agent:write") {
		t.Errorf("viewer resource perms wrong: %v", viewer)
	}
	// The ledger read is tenant-grantable from admin up; tenant settings remain outside the catalog.
	if has(viewer, "audit:read") || has(viewer, "tenant:read") {
		t.Errorf("viewer must expose neither audit nor tenant settings in RoleResourcePerms: %v", viewer)
	}
	if !has(auth.RoleResourcePerms(auth.RoleAdmin), "audit:read") {
		t.Error("admin must keep audit:read in RoleResourcePerms (it delegates it)")
	}

	admin := auth.RoleResourcePerms(auth.RoleAdmin)
	if !has(admin, "agent:write") {
		t.Error("admin must confer agent:write")
	}
	if has(admin, "agent:admin") {
		t.Error("built-in admin must NOT confer the resource admin verb (only owner)")
	}
	// IAM permissions are filtered out (not scopeable).
	if has(admin, "user:write") || has(admin, "membership:write") || has(admin, "tenant:admin") {
		t.Errorf("admin RoleResourcePerms must exclude IAM/tenant perms: %v", admin)
	}

	owner := auth.RoleResourcePerms(auth.RoleOwner)
	if !has(owner, "agent:admin") {
		t.Error("owner must confer the resource admin verb")
	}

	// Every returned permission is a scopeable "<kind>:<verb>".
	for _, role := range []string{auth.RoleViewer, auth.RoleEditor, auth.RoleAdmin, auth.RoleOwner} {
		for _, p := range auth.RoleResourcePerms(role) {
			if !auth.IsScopeableKind(p.Resource()) {
				t.Errorf("role %q yielded non-scopeable perm %q", role, p)
			}
		}
	}

	if got := auth.RoleResourcePerms("nonexistent"); len(got) != 0 {
		t.Errorf("unknown role must yield no perms, got %v", got)
	}
}
