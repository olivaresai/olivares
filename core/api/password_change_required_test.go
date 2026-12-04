// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// TestAdminTypedPasswordForcesChange: a person whose password an administrator
// typed signs in to one thing only, choosing their own. Until then every other
// request answers 403 password_change_required; keeping the typed password is
// refused; after the change the session works.
func TestAdminTypedPasswordForcesChange(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "typed-password")
		hdr := tenantHdr(tenant)
		const email, typed, own = "typed@typed-password.example", "typed-by-admin-1", "chosen-by-person-1"
		if r := h.do("POST", "/v1/onboard", admin, map[string]any{
			"email": email, "role": auth.RoleViewer, "mode": "password", "password": typed,
		}, hdr); r.code != http.StatusCreated {
			t.Fatalf("onboard = %d %s", r.code, r.raw)
		}

		person := h.login(email, typed)
		if r := h.do("GET", "/v1/members", person, nil, hdr); r.code != http.StatusForbidden || errCode(r.body) != "password_change_required" {
			t.Errorf("GET /v1/members before the change = %d %s, want 403 password_change_required", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/whoami", person, nil, nil); r.code != http.StatusOK || r.body["password_change_required"] != true {
			t.Errorf("whoami before the change = %d %s, want 200 with password_change_required", r.code, r.raw)
		}
		change := func(current, next string) resp {
			return h.do("POST", "/v1/account/password", person, map[string]any{"current_password": current, "new_password": next}, nil)
		}
		if r := change(typed, typed); r.code != http.StatusBadRequest {
			t.Errorf("keep the typed password = %d %s, want 400", r.code, r.raw)
		}
		if r := change(typed, own); r.code != http.StatusNoContent {
			t.Fatalf("change = %d %s, want 204", r.code, r.raw)
		}

		// A viewer may not list members at all; its own passkeys it may read.
		if r := h.do("GET", "/v1/auth/webauthn/credentials", person, nil, nil); r.code != http.StatusOK {
			t.Errorf("GET /v1/auth/webauthn/credentials after the change = %d %s, want 200", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/whoami", person, nil, nil); r.code != http.StatusOK || r.body["password_change_required"] != nil {
			t.Errorf("whoami after the change = %d %s, want no password_change_required", r.code, r.raw)
		}
		h.login(email, own)
	})
}

// TestUsersRouteTypedPasswordForcesChange: the public account-creation route
// is the second place an administrator types a person's password. The person
// created there with a password is held to the same rule as an onboarded one,
// while the account that setup created with its own chosen password is not.
func TestUsersRouteTypedPasswordForcesChange(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		h.keepTypedMark = true
		admin := h.elevatedAdmin()
		// First-boot credentials are the person's own choice: no mark.
		if r := h.do("GET", "/v1/auth/whoami", admin, nil, nil); r.code != http.StatusOK || r.body["password_change_required"] != nil {
			t.Fatalf("setup administrator whoami = %d %s, want no password_change_required", r.code, r.raw)
		}
		tenant := h.createOrg(admin, "typed-users-route")
		hdr := tenantHdr(tenant)
		const email, typed, own = "typed@typed-users-route.example", "typed-by-admin-2", "chosen-by-person-2"
		if r := h.do("POST", "/v1/users", admin, map[string]any{
			"email": email, "password": typed, "tenant": tenant.String(), "role": auth.RoleViewer,
		}, nil); r.code != http.StatusCreated {
			t.Fatalf("POST /v1/users = %d %s", r.code, r.raw)
		}
		person := h.login(email, typed)
		if r := h.do("GET", "/v1/members", person, nil, hdr); r.code != http.StatusForbidden || errCode(r.body) != "password_change_required" {
			t.Errorf("GET /v1/members before the change = %d %s, want 403 password_change_required", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/whoami", person, nil, nil); r.code != http.StatusOK || r.body["password_change_required"] != true {
			t.Errorf("whoami before the change = %d %s, want password_change_required", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/account/password", person, map[string]any{"current_password": typed, "new_password": typed}, nil); r.code != http.StatusBadRequest {
			t.Errorf("keep the typed password = %d %s, want 400", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/account/password", person, map[string]any{"current_password": typed, "new_password": own}, nil); r.code != http.StatusNoContent {
			t.Fatalf("change = %d %s, want 204", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/whoami", person, nil, nil); r.code != http.StatusOK || r.body["password_change_required"] != nil {
			t.Errorf("whoami after the change = %d %s, want no password_change_required", r.code, r.raw)
		}
	})
}

// TestInvitePreviewShowsTheInvitationOnly: the accept page reads what an
// invitation grants without spending it, and a wrong token learns nothing.
func TestInvitePreviewShowsTheInvitationOnly(t *testing.T) {
	onEachEngineWithMailer(t, func(t *testing.T, h *harness, mail *capturingInviteSender) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "preview")
		if r := h.do("POST", "/v1/onboard", admin, map[string]any{
			"email": "eva@preview.example", "role": auth.RoleEditor, "mode": "invite",
		}, tenantHdr(tenant)); r.code != http.StatusCreated || len(mail.all()) != 1 {
			t.Fatalf("invite = %d %s", r.code, r.raw)
		}
		token := mail.all()[0].token()
		r := h.do("POST", "/v1/invites/preview", "", map[string]any{"token": token}, nil)
		if r.code != http.StatusOK || r.body["email"] != "eva@preview.example" || r.body["role"] != auth.RoleEditor ||
			r.hdr.Get("Cache-Control") != "no-store" {
			t.Fatalf("preview = %d %s", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/invites/preview", "", map[string]any{"token": token + "x"}, nil); r.code != http.StatusBadRequest || errCode(r.body) != "invite_invalid" {
			t.Errorf("preview with a wrong token = %d %s, want 400 invite_invalid", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": consentPassword}, nil); r.code != http.StatusOK {
			t.Errorf("accept after the preview = %d %s, want 200: the preview spent the token", r.code, r.raw)
		}
	})
}
