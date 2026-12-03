// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// TestAddingAMemberWithTheirOwnCredentialsWithAPasswordIsRefused: release gate
// J2. An administrator never sets, nor is told they set, the password of an
// account this organization did not create or does not hold the credentials
// of: that would hand one organization a person's own account. Adding such a
// member with an initial password answered 201 and dropped the password; it
// answers 409 account_has_own_credentials and writes nothing.
func TestAddingAMemberWithTheirOwnCredentialsWithAPasswordIsRefused(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "own-sign-in")
		const email = "shared@own-sign-in.example"
		v, _ := h.sharedAccount(admin, email, tenant)
		r := h.do("POST", "/v1/onboard", admin, map[string]any{
			"email": email, "role": auth.RoleEditor, "mode": "password", "password": "initialpassword9",
		}, tenantHdr(tenant))
		if r.code != http.StatusConflict || errCode(r.body) != "account_has_own_credentials" {
			t.Fatalf("add a member with their own credentials with a password = %d %s, want 409 account_has_own_credentials", r.code, r.raw)
		}
		h.login(email, consentPassword)
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "initialpassword9"}, nil); r.code != http.StatusUnauthorized {
			t.Errorf("the refused initial password signs in: %d %s, want 401", r.code, r.raw)
		}
		if !h.memberOf(v, tenant) {
			t.Error("the refusal removed the membership")
		}
		if u := h.userByID(v); u.PasswordChangeRequired {
			t.Error("the refusal marked the person's own password to be changed")
		}
	})
}

// TestAddingAMemberAgainWithAPasswordIsRefused: release gate J2. A person who is
// already a member, of an account this organization holds, is not given a new
// password by adding them again: onboarding is no second, implicit way to reset
// a password. It answered 201 and dropped the password; it answers 409
// already_member and writes nothing.
func TestAddingAMemberAgainWithAPasswordIsRefused(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "already-member")
		const (
			email = "member@already-member.example"
			own   = "members-own-password"
		)
		id := h.onboardPassword(admin, tenant, email, auth.RoleViewer, own)
		r := h.do("POST", "/v1/onboard", admin, map[string]any{
			"email": email, "role": auth.RoleViewer, "mode": "password", "password": "initialpassword9",
		}, tenantHdr(tenant))
		if r.code != http.StatusConflict || errCode(r.body) != "already_member" {
			t.Fatalf("add a member again with a password = %d %s, want 409 already_member", r.code, r.raw)
		}
		h.login(email, own)
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "initialpassword9"}, nil); r.code != http.StatusUnauthorized {
			t.Errorf("the refused initial password signs in: %d %s, want 401", r.code, r.raw)
		}
		if u := h.userByID(id); u.PasswordChangeRequired {
			t.Error("the refusal marked the member's own password to be changed")
		}
		if !h.memberOf(id, tenant) {
			t.Error("the refusal removed the membership")
		}
	})
}
