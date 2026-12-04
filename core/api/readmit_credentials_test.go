// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// readmitRetired is what the last membership.readmit event records it retired.
func (h *harness) readmitRetired() string {
	h.t.Helper()
	ctx := context.Background()
	var meta map[string]any
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		return as.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(event model.AuditEvent, raw string, _ []byte) error {
			if event.Action != "membership.readmit" {
				return nil
			}
			meta = nil
			return json.Unmarshal([]byte(raw), &meta)
		})
	}); err != nil {
		h.t.Fatalf("walk the audit: %v", err)
	}
	return fmt.Sprintf("password=%v passkeys=%v apps=%v codes=%v", meta["retired_password"], meta["retired_passkeys"], meta["retired_authenticator_apps"], meta["retired_recovery_codes"])
}

// TestARemovedPersonComesBackWithNoneOfHerWaysIn: release gate J2. A person this
// organization created and removed keeps her account, and with it her password,
// her passkey and her authenticator app. Inviting her again with a link answered
// 201 and re-admitted her at once with that old password: no link to send,
// nothing pending, and a person who had left was back the moment an
// administrator began to invite her. Whatever brings her back, none of those
// ways in comes with her, every session she had stays ended and the audit
// records what was retired: the link is a pending invitation through which she
// chooses a new password, an initial password is the one password she has, a
// membership grant gives her none, and a person on the organization's single
// sign-on comes back to that sign-on alone.
func TestARemovedPersonComesBackWithNoneOfHerWaysIn(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "comes-back")
		hdr := tenantHdr(tenant)
		const (
			own     = "her-own-old-password"
			initial = "initialpassword9"
			chosen  = "her-new-chosen-password"
		)
		// removed: a person with her own password, a passkey and an authenticator
		// app, signed in, then removed, her removal complete.
		removed := func(t *testing.T, email string, adjust func(*model.User)) (model.ID, string) {
			t.Helper()
			id := h.onboardPassword(admin, tenant, email, auth.RoleEditor, own)
			h.mutateUser(id, func(u *model.User) { u.PasswordChangeRequired = false }) // she chose her own
			session := h.login(email, own)
			if adjust != nil {
				h.mutateUser(id, adjust)
			}
			h.giveOwnWaysIn(id)
			if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, hdr); r.code != http.StatusNoContent {
				t.Fatalf("remove %s = %d %s, want 204", email, r.code, r.raw)
			}
			h.retireRemoval(email, tenant)
			return id, session
		}
		// noneCameBack: her old password, passkey, authenticator app, recovery
		// codes and sessions are gone, and the re-admission's audit says so.
		noneCameBack := func(t *testing.T, id model.ID, email, session string, hadPassword bool) {
			t.Helper()
			if got, want := h.readmitRetired(), fmt.Sprintf("password=%v passkeys=1 apps=1 codes=1", hadPassword); got != want {
				t.Errorf("the re-admission audited %s retired, want %s", got, want)
			}
			if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": own}, nil); r.code != http.StatusUnauthorized {
				t.Errorf("her old password signs in again: %d %s, want 401", r.code, r.raw)
			}
			if r := h.do("GET", "/v1/auth/sessions", session, nil, nil); r.code != http.StatusUnauthorized {
				t.Errorf("a session from before her removal works again: %d %s, want 401", r.code, r.raw)
			}
			if passkeys, apps, codes := h.waysIn(id); passkeys+apps+codes != 0 {
				t.Errorf("she came back with %d passkeys, %d authenticator apps and %d recovery codes, want none", passkeys, apps, codes)
			}
		}
		inviteByLink := func(email string) resp {
			return h.do("POST", "/v1/onboard", admin, map[string]any{
				"email": email, "role": auth.RoleEditor, "mode": "invite", "delivery": "link",
			}, hdr)
		}

		t.Run("invitation link", func(t *testing.T) {
			const email = "sophia@comes-back.example"
			id, session := removed(t, email, nil)
			r := inviteByLink(email)
			if r.code != http.StatusCreated {
				t.Fatalf("invite %s again = %d %s, want 201", email, r.code, r.raw)
			}
			inv, _ := r.body["invite"].(map[string]any)
			token, _ := inv["token"].(string)
			if token == "" {
				t.Fatalf("inviting %s again issued no link: %s", email, r.raw)
			}
			if r := h.do("GET", "/v1/invites", admin, nil, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, email) {
				t.Errorf("GET /v1/invites = %d %s, want %s pending", r.code, r.raw, email)
			}
			noneCameBack(t, id, email, session, true)
			if r := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": chosen}, nil); r.code != http.StatusOK {
				t.Fatalf("accept the link with a new password = %d %s, want 200", r.code, r.raw)
			}
			if code := h.actsIn(h.login(email, chosen), tenant); code != http.StatusOK {
				t.Errorf("signed in with the password she chose, she acts in the organization = %d, want 200", code)
			}
			if r := h.do("GET", "/v1/invites", admin, nil, hdr); r.code != http.StatusOK || strings.Contains(r.raw, email) {
				t.Errorf("GET /v1/invites after the acceptance = %d %s, want no %s", r.code, r.raw, email)
			}
		})
		t.Run("invitation link, a passkey her only way in", func(t *testing.T) {
			const email = "passkey@comes-back.example"
			id, session := removed(t, email, nil)
			h.mutateUser(id, func(u *model.User) { u.PasswordHash = "" })
			r := inviteByLink(email)
			if inv, _ := r.body["invite"].(map[string]any); r.code != http.StatusCreated || inv["token"] == nil {
				t.Fatalf("invite %s again = %d %s, want 201 with a link", email, r.code, r.raw)
			}
			noneCameBack(t, id, email, session, false)
		})
		t.Run("initial password", func(t *testing.T) {
			const email = "olivia@comes-back.example"
			id, session := removed(t, email, nil)
			if r := h.do("POST", "/v1/onboard", admin, map[string]any{
				"email": email, "role": auth.RoleEditor, "mode": "password", "password": initial,
			}, hdr); r.code != http.StatusCreated {
				t.Fatalf("add %s again with an initial password = %d %s, want 201", email, r.code, r.raw)
			}
			noneCameBack(t, id, email, session, true)
			h.login(email, initial)
			if !h.userByID(id).PasswordChangeRequired {
				t.Error("the initial password is not marked to be changed at the first sign-in")
			}
		})
		t.Run("membership grant", func(t *testing.T) {
			// A grant gives no credential: she comes back with no way in at all
			// until one is given to her.
			const email = "grant@comes-back.example"
			id, session := removed(t, email, nil)
			if r := h.do("POST", "/v1/memberships", admin, map[string]any{
				"user_id": id.String(), "tenant": tenant.String(), "role": auth.RoleEditor,
			}, nil); r.code != http.StatusCreated {
				t.Fatalf("grant %s a membership again = %d %s, want 201", email, r.code, r.raw)
			}
			noneCameBack(t, id, email, session, true)
			if h.userByID(id).PasswordHash != "" {
				t.Error("she came back with a password")
			}
		})
		t.Run("single sign-on", func(t *testing.T) {
			const email = "sso@comes-back.example"
			id, session := removed(t, email, func(u *model.User) { u.SsoSubject = "sub-" + email })
			r := inviteByLink(email)
			if r.code != http.StatusCreated {
				t.Fatalf("invite %s again = %d %s, want 201", email, r.code, r.raw)
			}
			if _, has := r.body["invite"]; has {
				t.Errorf("a person on single sign-on was given a link that sets a password: %s", r.raw)
			}
			if !h.memberOf(id, tenant) {
				t.Fatal("the person on single sign-on was not re-admitted")
			}
			noneCameBack(t, id, email, session, true)
			if u := h.userByID(id); u.PasswordHash != "" || u.SsoSubject != "sub-"+email {
				t.Errorf("she came back with a password set %v and subject %q, want only the subject", u.PasswordHash != "", u.SsoSubject)
			}
		})
	})
}
