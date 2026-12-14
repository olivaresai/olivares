// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// A deployment account (one the organization did not create) removed from an organization is
// not re-admitted by that organization: re-onboarding it, inviting it and granting it a
// membership each answer 202 consent_required and join nothing, whatever the account's
// other organizations. Through those attempts the credentials it held before the removal stay
// refused in the organization: removed from its only one, every one of them answers 401 and a
// fresh sign-in is refused; still a member of another, its session keeps working there only.
func TestARemovedDeploymentAccountIsNotReadmittedAndItsOldCredentialsStayDead(t *testing.T) {
	onEachEngineWithMailer(t, func(t *testing.T, h *harness, mail *capturingInviteSender) {
		admin := h.elevatedAdmin()
		tA := h.createOrg(admin, "readmit-a")
		tB := h.createOrg(admin, "readmit-b")
		for _, tc := range []struct {
			name    string
			another bool
		}{{"sole", false}, {"also-in-another", true}} {
			t.Run(tc.name, func(t *testing.T) {
				email := tc.name + "@readmit.example"
				id := h.createDeploymentUser(admin, email, consentPassword)
				h.seedMembership(id, tA, auth.RoleAdmin)
				if tc.another {
					h.seedMembership(id, tB, auth.RoleViewer)
				}
				session := h.login(email, consentPassword)
				token := h.do("POST", "/v1/tokens", session, map[string]any{"name": "readmit", "tenant": tA.String(), "role": auth.RoleViewer}, tenantHdr(tA))
				bound, _ := token.body["token"].(string)
				if token.code != http.StatusCreated || bound == "" {
					t.Fatalf("issue a token bound to A = %d %s", token.code, token.raw)
				}
				if code := h.actsIn(session, tA); code != http.StatusOK {
					t.Fatalf("before the removal, the session in A = %d, want 200", code)
				}
				if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, tenantHdr(tA)); r.code != http.StatusNoContent {
					t.Fatalf("remove = %d %s", r.code, r.raw)
				}

				mailed := len(mail.all())
				for name, body := range map[string]map[string]any{
					"onboard password": {"email": email, "role": auth.RoleEditor, "mode": "password", "password": "another-pass-123"},
					"onboard invite":   {"email": email, "role": auth.RoleEditor, "mode": "invite"},
				} {
					if r := h.do("POST", "/v1/onboard", admin, body, tenantHdr(tA)); r.code != http.StatusAccepted || r.body["status"] != "consent_required" {
						t.Errorf("%s of the removed account = %d %s, want 202 consent_required", name, r.code, r.raw)
					}
				}
				if r := h.do("POST", "/v1/memberships", admin, map[string]any{
					"user_id": id.String(), "tenant": tA.String(), "role": auth.RoleEditor,
				}, nil); r.code != http.StatusAccepted || r.body["status"] != "consent_required" {
					t.Errorf("membership grant of the removed account = %d %s, want 202 consent_required", r.code, r.raw)
				}
				if h.memberOf(id, tA) {
					t.Fatal("a re-admission attempt joined the removed account to A")
				}
				if len(mail.all()) != mailed {
					t.Errorf("an invitation was mailed to the removed account")
				}

				// The token was bound to A and dies with the membership. The session dies too
				// when A was the account's only organization; while B keeps the account, it still
				// signs in, and in A it is answered as a stranger's.
				if code := h.actsIn(bound, tA); code != http.StatusUnauthorized {
					t.Errorf("after the re-admission attempts, the old bound API token in A = %d, want 401", code)
				}
				wantSession := http.StatusUnauthorized
				if tc.another {
					wantSession = http.StatusForbidden
				}
				if code := h.actsIn(session, tA); code != wantSession {
					t.Errorf("after the re-admission attempts, the old session in A = %d, want %d", code, wantSession)
				}
				fresh := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": consentPassword}, nil)
				if !tc.another {
					if code := h.do("GET", "/v1/auth/whoami", session, nil, nil).code; code != http.StatusUnauthorized {
						t.Errorf("the old session of an account with no organization left = %d, want 401", code)
					}
					if fresh.code != http.StatusUnauthorized {
						t.Errorf("a fresh sign-in of an account with no organization left = %d %s, want 401", fresh.code, fresh.raw)
					}
					return
				}
				if code := h.actsIn(session, tB); code != http.StatusOK {
					t.Errorf("the session in the organization that kept the account = %d, want 200", code)
				}
				if fresh.code != http.StatusOK {
					t.Fatalf("a fresh sign-in of an account another organization keeps = %d %s, want 200", fresh.code, fresh.raw)
				}
				if code := h.actsIn(fresh.body["token"].(string), tA); code == http.StatusOK {
					t.Errorf("a fresh sign-in acts in the organization that removed the account")
				}
			})
		}
	})
}
