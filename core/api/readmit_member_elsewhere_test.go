// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// giveOwnWaysIn registers, for the account, the ways in a person adds to her
// password: a passkey and a confirmed authenticator app with a recovery code.
func (h *harness) giveOwnWaysIn(id model.ID) {
	h.t.Helper()
	ctx := context.Background()
	now := (model.SystemClock{}).Now()
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if _, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{UserID: id, CredentialID: "passkey-" + id.String(), Credential: []byte(`{}`)}); err != nil {
			return err
		}
		if _, err := as.TOTPCredentials().Create(ctx, model.TOTPCredential{AccountID: id, SeedSealed: "sealed-fixture", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now}); err != nil {
			return err
		}
		_, err := as.TOTPRecoveryCodes().Create(ctx, model.TOTPRecoveryCode{AccountID: id, CodeHash: []byte("recovery-code-fixture")})
		return err
	}); err != nil {
		h.t.Fatalf("register the ways in of %s: %v", id, err)
	}
}

// waysIn counts the account's passkeys, authenticator apps and recovery codes.
func (h *harness) waysIn(id model.ID) (passkeys, apps, codes int) {
	h.t.Helper()
	ctx := context.Background()
	by := func(column string) model.Query {
		return model.Query{Filters: []model.Filter{{Column: column, Op: model.OpEq, Value: id.String()}}, Limit: 100}
	}
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		keys, _, err := as.WebAuthnCredentials().List(ctx, by("user_id"))
		if err != nil {
			return err
		}
		factors, _, err := as.TOTPCredentials().List(ctx, by("account_id"))
		if err != nil {
			return err
		}
		recovery, _, err := as.TOTPRecoveryCodes().List(ctx, by("account_id"))
		passkeys, apps, codes = len(keys), len(factors), len(recovery)
		return err
	}); err != nil {
		h.t.Fatalf("read the ways in of %s: %v", id, err)
	}
	return passkeys, apps, codes
}

// auditCount counts the audit events whose action is one of actions.
func (h *harness) auditCount(actions ...string) int {
	h.t.Helper()
	ctx := context.Background()
	n := 0
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		return as.Audit().Walk(ctx, 0, func(event model.AuditEvent) error {
			for _, action := range actions {
				if event.Action == action {
					n++
				}
			}
			return nil
		})
	}); err != nil {
		h.t.Fatalf("walk the audit: %v", err)
	}
	return n
}

// TestARemovedPersonWhoIsAMemberElsewhereJoinsAgainOnlyByConsent: release gate
// J2. A person this organization created may since have joined another
// organization, which signs her in with her own password, passkey and
// authenticator app. While another organization uses them those ways in are
// hers, so this organization neither writes them nor re-admits her on them.
// Adding her again, by an invitation link, with an initial password or by a
// membership grant, re-admitted her at once; the initial password even
// replaced the one the other organization signs her in with. Each answers 202
// consent_required, as for any account this organization does not alone
// govern, and writes nothing: no password, no way in removed, no membership,
// no audit of a write.
func TestARemovedPersonWhoIsAMemberElsewhereJoinsAgainOnlyByConsent(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "elsewhere-too")
		other := h.createOrg(admin, "elsewhere-other")
		hdr := tenantHdr(tenant)
		const (
			own     = "her-own-password"
			initial = "initialpassword9"
		)
		for _, route := range []struct {
			name string
			add  func(email string, id model.ID) resp
		}{
			{"invitation link", func(email string, _ model.ID) resp {
				return h.do("POST", "/v1/onboard", admin, map[string]any{
					"email": email, "role": auth.RoleEditor, "mode": "invite", "delivery": "link",
				}, hdr)
			}},
			{"initial password", func(email string, _ model.ID) resp {
				return h.do("POST", "/v1/onboard", admin, map[string]any{
					"email": email, "role": auth.RoleEditor, "mode": "password", "password": initial,
				}, hdr)
			}},
			{"membership grant", func(_ string, id model.ID) resp {
				return h.do("POST", "/v1/memberships", admin, map[string]any{
					"user_id": id.String(), "tenant": tenant.String(), "role": auth.RoleEditor,
				}, nil)
			}},
		} {
			t.Run(route.name, func(t *testing.T) {
				email := strings.ReplaceAll(route.name, " ", "-") + "@elsewhere-too.example"
				id := h.onboardPassword(admin, tenant, email, auth.RoleEditor, own)
				h.mutateUser(id, func(u *model.User) { u.PasswordChangeRequired = false })
				h.seedMembership(id, other, auth.RoleViewer)
				h.giveOwnWaysIn(id)
				if r := h.do("DELETE", "/v1/members/"+id.String(), admin, nil, hdr); r.code != http.StatusNoContent {
					t.Fatalf("remove %s = %d %s, want 204", email, r.code, r.raw)
				}
				h.retireRemoval(email, tenant)
				before := h.userByID(id)
				writes := h.auditCount("membership.readmit", "user.set_password", "user.invite")

				if r := route.add(email, id); r.code != http.StatusAccepted || r.body["status"] != "consent_required" {
					t.Fatalf("add %s again by %s = %d %s, want 202 consent_required", email, route.name, r.code, r.raw)
				}
				if after := h.userByID(id); after.Version != before.Version || after.PasswordHash != before.PasswordHash || after.PasswordChangeRequired {
					t.Errorf("the refusal wrote the account: version %d, was %d; password replaced %v", after.Version, before.Version, after.PasswordHash != before.PasswordHash)
				}
				if passkeys, apps, codes := h.waysIn(id); passkeys != 1 || apps != 1 || codes != 1 {
					t.Errorf("her ways in are %d passkeys, %d apps, %d codes, want each kept", passkeys, apps, codes)
				}
				if h.memberOf(id, tenant) {
					t.Error("she was re-admitted without her consent")
				}
				if !h.memberOf(id, other) {
					t.Error("the other organization's membership is gone")
				}
				if got := h.auditCount("membership.readmit", "user.set_password", "user.invite"); got != writes {
					t.Errorf("the refusal audited %d writes", got-writes)
				}
				if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": initial}, nil); r.code != http.StatusUnauthorized {
					t.Errorf("the initial password signs in as her: %d %s, want 401", r.code, r.raw)
				}
			})
		}
	})
}

// TestAnInvitationIsNotRedeemedOnAnAccountWithItsOwnWayIn: an invitation owns
// only the account it created, one with no way in of its own. Once the account
// holds a passkey or an authenticator app, someone signs in as it, and a link
// that set a password would be a second way into that person's account: the
// link is refused (400) and the account is not written.
func TestAnInvitationIsNotRedeemedOnAnAccountWithItsOwnWayIn(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "own-way-in")
		hdr := tenantHdr(tenant)
		ctx := context.Background()
		now := (model.SystemClock{}).Now()
		for _, way := range []struct {
			name string
			add  func(as store.AuthScope, id model.ID) error
		}{
			{"passkey", func(as store.AuthScope, id model.ID) error {
				_, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{UserID: id, CredentialID: "passkey-" + id.String(), Credential: []byte(`{}`)})
				return err
			}},
			{"authenticator app", func(as store.AuthScope, id model.ID) error {
				_, err := as.TOTPCredentials().Create(ctx, model.TOTPCredential{AccountID: id, SeedSealed: "sealed-fixture", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now})
				return err
			}},
		} {
			t.Run(way.name, func(t *testing.T) {
				email := strings.ReplaceAll(way.name, " ", "-") + "@own-way-in.example"
				r := h.do("POST", "/v1/onboard", admin, map[string]any{
					"email": email, "role": auth.RoleViewer, "mode": "invite", "delivery": "link",
				}, hdr)
				inv, _ := r.body["invite"].(map[string]any)
				token, _ := inv["token"].(string)
				u, _ := r.body["user"].(map[string]any)
				id, _ := u["id"].(string)
				if r.code != http.StatusCreated || token == "" || id == "" {
					t.Fatalf("invite %s = %d %s, want 201 with a link", email, r.code, r.raw)
				}
				if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error { return way.add(as, model.ID(id)) }); err != nil {
					t.Fatalf("register the %s: %v", way.name, err)
				}
				if r := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": "a-password-by-link"}, nil); r.code != http.StatusBadRequest {
					t.Errorf("accept the link of an account with a %s = %d %s, want 400", way.name, r.code, r.raw)
				}
				if h.userByID(model.ID(id)).PasswordHash != "" {
					t.Errorf("the link set a password on an account with a %s", way.name)
				}
			})
		}
	})
}
