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

// A deployment account (one no organization created) removed from an organization is
// not re-admitted while another organization keeps it, nor by an administrator of the
// organization alone: re-onboarding it, inviting it and granting it a membership each
// answer 202 consent_required and join nothing. Through those attempts the credentials it
// held before the removal stay refused in the organization: removed from its only one,
// every one of them answers 401 and a fresh sign-in is refused; still a member of another,
// its session keeps working there only.
func TestARemovedDeploymentAccountIsNotReadmittedAndItsOldCredentialsStayDead(t *testing.T) {
	onEachEngineWithMailer(t, func(t *testing.T, h *harness, mail *capturingInviteSender) {
		admin := h.elevatedAdmin()
		tA := h.createOrg(admin, "readmit-a")
		tB := h.createOrg(admin, "readmit-b")
		h.onboardPassword(admin, tA, "owner@readmit.example", auth.RoleAdmin, consentPassword)
		orgAdmin := h.login("owner@readmit.example", consentPassword)
		h.elevate(orgAdmin)
		for _, tc := range []struct {
			name    string
			actor   string
			another bool
		}{{"sole", orgAdmin, false}, {"also-in-another", admin, true}} {
			t.Run(tc.name, func(t *testing.T) {
				email := tc.name + "@readmit.example"
				id, session, bound := h.removedDeploymentAccount(admin, email, tA, func(id model.ID) {
					if tc.another {
						h.seedMembership(id, tB, auth.RoleViewer)
					}
				})

				mailed := len(mail.all())
				for name, body := range map[string]map[string]any{
					"onboard password": {"email": email, "role": auth.RoleEditor, "mode": "password", "password": "another-pass-123"},
					"onboard invite":   {"email": email, "role": auth.RoleEditor, "mode": "invite"},
				} {
					if r := h.do("POST", "/v1/onboard", tc.actor, body, tenantHdr(tA)); r.code != http.StatusAccepted || r.body["status"] != "consent_required" {
						t.Errorf("%s of the removed account = %d %s, want 202 consent_required", name, r.code, r.raw)
					}
				}
				if r := h.do("POST", "/v1/memberships", tc.actor, map[string]any{
					"user_id": id.String(), "tenant": tA.String(), "role": auth.RoleEditor,
				}, tenantHdr(tA)); r.code != http.StatusAccepted || r.body["status"] != "consent_required" {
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

// A deployment account whose only organization removed it cannot sign in, so its holder
// has no way to consent: the deployment's own administrator adds it back, by an initial
// password, an invitation or a membership grant. It returns with none of the ways in it
// had, and it can be removed and added back again.
func TestASuperadminAddsBackADeploymentAccountNoOrganizationHas(t *testing.T) {
	const chosen = "chosen-again-123"
	onEachEngineWithMailer(t, func(t *testing.T, h *harness, mail *capturingInviteSender) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "add-back")
		hdr := tenantHdr(tenant)
		for _, tc := range []struct {
			name string
			add  func(email string, id model.ID) resp
			// signIn returns a session of the person who was added back; nil when the
			// administrator has still to give the account a credential.
			signIn func(t *testing.T, id model.ID, email string) string
		}{
			{
				name: "password",
				add: func(email string, _ model.ID) resp {
					return h.do("POST", "/v1/onboard", admin, map[string]any{"email": email, "role": auth.RoleEditor, "mode": "password", "password": chosen}, hdr)
				},
				signIn: func(_ *testing.T, id model.ID, email string) string {
					h.mutateUser(id, func(u *model.User) { u.PasswordChangeRequired = false })
					return h.login(email, chosen)
				},
			},
			{
				name: "invite",
				add: func(email string, _ model.ID) resp {
					return h.do("POST", "/v1/onboard", admin, map[string]any{"email": email, "role": auth.RoleEditor, "mode": "invite"}, hdr)
				},
				signIn: func(t *testing.T, _ model.ID, email string) string {
					sent := mail.all()
					if len(sent) == 0 || sent[len(sent)-1].email != email {
						t.Fatalf("no invitation was mailed to %s", email)
					}
					r := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": sent[len(sent)-1].token(), "password": chosen}, nil)
					if r.code != http.StatusOK {
						t.Fatalf("accept the invitation = %d %s, want 200", r.code, r.raw)
					}
					return h.login(email, chosen)
				},
			},
			{
				name: "membership",
				add: func(_ string, id model.ID) resp {
					return h.do("POST", "/v1/memberships", admin, map[string]any{"user_id": id.String(), "tenant": tenant.String(), "role": auth.RoleEditor}, nil)
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				email := tc.name + "@add-back.example"
				id, session, bound := h.removedDeploymentAccount(admin, email, tenant, nil)
				if r := tc.add(email, id); r.code != http.StatusConflict || errCode(r.body) != "retirement_pending" {
					t.Fatalf("add back before the removal completed = %d %s, want 409 retirement_pending", r.code, r.raw)
				}
				for round := range 2 {
					h.retireRemoval(email, tenant)
					if r := tc.add(email, id); r.code != http.StatusCreated {
						t.Fatalf("round %d: add back = %d %s, want 201", round, r.code, r.raw)
					}
					if !h.memberOf(id, tenant) {
						t.Fatalf("round %d: the account added back is no member", round)
					}
					for name, credential := range map[string]string{"session": session, "bound API token": bound} {
						if code := h.actsIn(credential, tenant); code != http.StatusUnauthorized {
							t.Errorf("round %d: the old %s = %d, want 401", round, name, code)
						}
					}
					if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": consentPassword}, nil); r.code != http.StatusUnauthorized && r.code != http.StatusTooManyRequests {
						t.Errorf("round %d: a sign-in with the old password = %d, want it refused", round, r.code)
					}
					if tc.signIn != nil {
						session = tc.signIn(t, id, email)
						if code := h.actsIn(session, tenant); code != http.StatusOK {
							t.Errorf("round %d: the person added back reads the organization = %d, want 200", round, code)
						}
					}
					if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, hdr); r.code != http.StatusNoContent {
						t.Fatalf("round %d: remove again = %d %s", round, r.code, r.raw)
					}
				}
			})
		}

		// An account that never was in the organization is a stranger to it: a
		// superadmin's grant asks its holder.
		stranger := h.createDeploymentUser(admin, "stranger@add-back.example", consentPassword)
		if r := h.do("POST", "/v1/memberships", admin, map[string]any{
			"user_id": stranger.String(), "tenant": tenant.String(), "role": auth.RoleEditor,
		}, nil); r.code != http.StatusAccepted || h.memberOf(stranger, tenant) {
			t.Errorf("grant of an account the organization never had = %d %s, want 202 and no membership", r.code, r.raw)
		}
	})
}

// removedDeploymentAccount creates an account of the deployment, makes it an
// administrator of tenant, signs it in, issues it a token bound to tenant and removes it
// from tenant. before, when not nil, runs ahead of the sign-in.
func (h *harness) removedDeploymentAccount(admin, email string, tenant model.TenantID, before func(model.ID)) (id model.ID, session, bound string) {
	h.t.Helper()
	id = h.createDeploymentUser(admin, email, consentPassword)
	h.seedMembership(id, tenant, auth.RoleAdmin)
	if before != nil {
		before(id)
	}
	session = h.login(email, consentPassword)
	token := h.do("POST", "/v1/tokens", session, map[string]any{"name": "readmit", "tenant": tenant.String(), "role": auth.RoleViewer}, tenantHdr(tenant))
	bound, _ = token.body["token"].(string)
	if token.code != http.StatusCreated || bound == "" {
		h.t.Fatalf("issue a token bound to the organization = %d %s", token.code, token.raw)
	}
	if code := h.actsIn(session, tenant); code != http.StatusOK {
		h.t.Fatalf("before the removal, the session in the organization = %d, want 200", code)
	}
	if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		h.t.Fatalf("remove = %d %s", r.code, r.raw)
	}
	return id, session, bound
}
