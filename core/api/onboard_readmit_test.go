// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// TestRemovedPersonAddedAgainWithAnInitialPassword: release gate J2. A person
// this organization created and then removed keeps the account and the
// password they chose. Adding them again with an initial password answered 201
// and kept the old password: the administrator's password was refused at
// sign-in and nothing said why. The organization holds that account's
// credentials, so the initial password replaces the old one, is changed at the
// first sign-in, and ends every session the account still had.
func TestRemovedPersonAddedAgainWithAnInitialPassword(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "add-again")
		hdr := tenantHdr(tenant)
		const (
			email   = "sophia@add-again.example"
			own     = "sophias-own-password"
			initial = "initialpassword9"
		)
		id := h.onboardPassword(admin, tenant, email, auth.RoleEditor, own)
		before := h.login(email, own)
		if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, hdr); r.code != http.StatusNoContent {
			t.Fatalf("remove %s = %d %s, want 204", email, r.code, r.raw)
		}
		h.retireRemoval(email, tenant)

		if r := h.do("POST", "/v1/onboard", admin, map[string]any{
			"email": email, "role": auth.RoleEditor, "mode": "password", "password": initial,
		}, hdr); r.code != http.StatusCreated {
			t.Fatalf("add %s again with an initial password = %d %s, want 201", email, r.code, r.raw)
		}
		h.login(email, initial)
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": own}, nil); r.code != http.StatusUnauthorized {
			t.Errorf("the password from before still signs in: %d %s, want 401", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/sessions", before, nil, nil); r.code != http.StatusUnauthorized {
			t.Errorf("a session from before still works: %d %s, want 401", r.code, r.raw)
		}
		if !h.userByID(id).PasswordChangeRequired {
			t.Error("the initial password is not marked to be changed at the first sign-in")
		}
	})
}

// TestAddingAPersonWhoSignsInWithSSOWithAPasswordIsRefused: release gate J2.
// A person who signs in through the organization's single sign-on has no local
// password, and giving them one would open a second way in around that sign-on.
// Adding them with an initial password, whether they were removed or are still
// a member, answers 409 sso_account and writes nothing; it never answers 201
// with the password dropped in silence. An owner may bring back somebody they
// removed with one: the password then takes the place of the link to the sign-on.
func TestAddingAPersonWhoSignsInWithSSOWithAPasswordIsRefused(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "sso-person")
		hdr := tenantHdr(tenant)
		_, notOwner := h.guardMember(admin, tenant, "admin@sso-person.example", auth.RoleAdmin)
		h.requireStepUp(auth.StepUpNone)
		ssoPerson := func(email string) model.ID {
			t.Helper()
			id := h.onboardPassword(admin, tenant, email, auth.RoleEditor, "placeholder-password")
			// As the organization's identity provider leaves its people: a subject, no password.
			h.mutateUser(id, func(u *model.User) { u.SsoSubject, u.PasswordHash = "sub-"+email, "" })
			return id
		}
		addWithPassword := func(tok, email string) resp {
			return h.do("POST", "/v1/onboard", tok, map[string]any{
				"email": email, "role": auth.RoleEditor, "mode": "password", "password": "initialpassword9",
			}, hdr)
		}
		refused := func(t *testing.T, id model.ID, email string, r resp, member bool) {
			t.Helper()
			if r.code != http.StatusConflict || errCode(r.body) != "sso_account" {
				t.Fatalf("add %s with a password = %d %s, want 409 sso_account", email, r.code, r.raw)
			}
			if u := h.userByID(id); u.PasswordHash != "" || u.SsoSubject == "" {
				t.Errorf("the refusal changed the account's sign-in: password set %v, subject %q", u.PasswordHash != "", u.SsoSubject)
			}
			if got := h.memberOf(id, tenant); got != member {
				t.Errorf("after the refusal %s is a member: %v, want %v", email, got, member)
			}
		}

		t.Run("removed", func(t *testing.T) {
			const email = "removed@sso-person.example"
			id := ssoPerson(email)
			if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, hdr); r.code != http.StatusNoContent {
				t.Fatalf("remove %s = %d %s, want 204", email, r.code, r.raw)
			}
			h.retireRemoval(email, tenant)
			refused(t, id, email, addWithPassword(notOwner, email), false)
			if r := addWithPassword(admin, email); r.code != http.StatusCreated {
				t.Fatalf("an owner adds %s again with a password = %d %s, want 201", email, r.code, r.raw)
			}
			if u := h.userByID(id); u.PasswordHash == "" || u.SsoSubject != "" || !h.memberOf(id, tenant) {
				t.Errorf("after an owner added them again: password set %v, linked %v, member %v", u.PasswordHash != "", u.SsoSubject != "", h.memberOf(id, tenant))
			}
		})
		t.Run("member", func(t *testing.T) {
			const email = "member@sso-person.example"
			id := ssoPerson(email)
			refused(t, id, email, addWithPassword(admin, email), true)
		})
	})
}
