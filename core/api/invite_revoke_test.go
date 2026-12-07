// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRevokedInvitationLeavesNoMember: release gate J2.2r.
// An invitation grants its membership when it is
// issued, so the invited address is on the roster while the link is pending.
// Revoking the invitation takes back what it gave: the address is no member,
// the link redeems nothing and no password signs in. An invitation already
// accepted is history: deleting its row removes nobody.
func TestRevokedInvitationLeavesNoMember(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "revoke-invite")
		hdr := tenantHdr(tenant)
		invite := func(email string) (id, token string) {
			t.Helper()
			r := h.do("POST", "/v1/onboard", admin, map[string]any{
				"email": email, "role": auth.RoleViewer, "mode": "invite", "delivery": "link",
			}, hdr)
			if r.code != http.StatusCreated {
				t.Fatalf("onboard %s = %d %s", email, r.code, r.raw)
			}
			inv, _ := r.body["invite"].(map[string]any)
			id, _ = inv["id"].(string)
			token, _ = inv["token"].(string)
			if id == "" || token == "" {
				t.Fatalf("onboard %s answered no invitation: %s", email, r.raw)
			}
			return id, token
		}
		onRoster := func(email string) bool {
			t.Helper()
			r := h.do("GET", "/v1/members", admin, nil, hdr)
			if r.code != http.StatusOK {
				t.Fatalf("GET /v1/members = %d %s", r.code, r.raw)
			}
			return strings.Contains(r.raw, email)
		}
		accept := func(token string) resp {
			return h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": consentPassword}, nil)
		}

		const pending = "pendiente@revoke-invite.example"
		id, token := invite(pending)
		if !onRoster(pending) {
			t.Fatalf("the pending invitee is not on the roster: the invitation no longer grants up front, revise this test")
		}
		if r := h.do("DELETE", "/v1/invites/"+id, admin, nil, hdr); r.code != http.StatusNoContent {
			t.Fatalf("revoke = %d %s, want 204", r.code, r.raw)
		}
		if onRoster(pending) {
			t.Errorf("after the revocation %s is still a member", pending)
		}
		if r := h.do("GET", "/v1/invites", admin, nil, hdr); r.code != http.StatusOK || strings.Contains(r.raw, pending) {
			t.Errorf("GET /v1/invites after the revocation = %d %s, want no %s", r.code, r.raw, pending)
		}
		if r := accept(token); r.code != http.StatusBadRequest {
			t.Errorf("accept the revoked link = %d %s, want 400", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": pending, "password": consentPassword}, nil); r.code != http.StatusUnauthorized {
			t.Errorf("sign in as the revoked invitee = %d %s, want 401", r.code, r.raw)
		}

		// An accepted invitation is the person's own account now.
		const joined = "joined@revoke-invite.example"
		id, token = invite(joined)
		if r := accept(token); r.code != http.StatusOK {
			t.Fatalf("accept = %d %s, want 200", r.code, r.raw)
		}
		if r := h.do("DELETE", "/v1/invites/"+id, admin, nil, hdr); r.code >= http.StatusInternalServerError {
			t.Fatalf("delete an accepted invitation = %d %s", r.code, r.raw)
		}
		if !onRoster(joined) {
			t.Errorf("deleting an accepted invitation removed the member %s", joined)
		}
		h.login(joined, consentPassword)
	})
}

// TestRevokedInvitationAppliesTheMemberRemovalGuards: revoking a pending
// invitation takes back a membership, so it answers every caller exactly as
// DELETE /v1/members/{id} answers it for the same account
// (the admin identity contract, checkMemberRemovable, and the
// step-up a human session meets), and a refusal writes nothing: the invitee
// stays a member and the invitation stays pending. Each case was measured at
// 204 with the membership removed before the guards (review of).
func TestRevokedInvitationAppliesTheMemberRemovalGuards(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		ctx := context.Background()
		root := h.elevatedAdmin()
		issue := func(t *testing.T, tenant model.TenantID, email, role string) (inviteID string, invitee model.ID) {
			t.Helper()
			r := h.do("POST", "/v1/onboard", root, map[string]any{
				"email": email, "role": role, "mode": "invite", "delivery": "link",
			}, tenantHdr(tenant))
			if r.code != http.StatusCreated {
				t.Fatalf("onboard %s = %d %s", email, r.code, r.raw)
			}
			inv, _ := r.body["invite"].(map[string]any)
			inviteID, _ = inv["id"].(string)
			u, ok := h.userByEmail(email)
			if inviteID == "" || !ok {
				t.Fatalf("onboard %s answered no invitation or account: %s", email, r.raw)
			}
			return inviteID, u.ID
		}
		pending := func(t *testing.T, tenant model.TenantID, email string) bool {
			t.Helper()
			r := h.do("GET", "/v1/invites", root, nil, tenantHdr(tenant))
			if r.code != http.StatusOK {
				t.Fatalf("GET /v1/invites = %d %s", r.code, r.raw)
			}
			return strings.Contains(r.raw, email)
		}
		// sameRefusal asks both routes as caller about the same account and wants
		// the member route's refusal, unchanged, from the revocation. Each helper
		// reports on the subtest that calls it.
		sameRefusal := func(t *testing.T, name string, tenant model.TenantID, caller, inviteID string, invitee model.ID, email, wantCode string) {
			t.Helper()
			member := h.do("DELETE", removeMemberPath(invitee), caller, nil, tenantHdr(tenant))
			if member.code != http.StatusForbidden || errorCode(member) != wantCode {
				t.Fatalf("%s: DELETE /v1/members = %d %s, want 403 %s (the reference answer)", name, member.code, member.raw, wantCode)
			}
			revoke := h.do("DELETE", "/v1/invites/"+inviteID, caller, nil, tenantHdr(tenant))
			if revoke.code != member.code || errorCode(revoke) != errorCode(member) {
				t.Errorf("%s: DELETE /v1/invites = %d %s, want %d %v as DELETE /v1/members answers", name, revoke.code, revoke.raw, member.code, errorCode(member))
			}
			if !h.memberOf(invitee, tenant) {
				t.Errorf("%s: the refused revocation removed the membership", name)
			}
			if !pending(t, tenant, email) {
				t.Errorf("%s: the refused revocation deleted the invitation", name)
			}
		}

		t.Run("workspace-confined admin, editor invitation", func(t *testing.T) {
			tenant := h.createOrg(root, "revoke-confined")
			var defaultWorkspace string
			for _, it := range h.do("GET", "/v1/workspaces", root, nil, tenantHdr(tenant)).body["items"].([]any) {
				if ws := it.(map[string]any); ws["slug"] == model.DefaultWorkspaceSlug {
					defaultWorkspace = ws["id"].(string)
				}
			}
			if r := h.do("POST", "/v1/users", root, map[string]any{
				"email": "confined@revoke-confined.test", "password": guardPassword, "tenant": tenant.String(),
				"role": auth.RoleAdmin, "workspace_id": defaultWorkspace,
			}, nil); r.code != http.StatusCreated {
				t.Fatalf("create the confined admin = %d %s", r.code, r.raw)
			}
			confinedTok := h.login("confined@revoke-confined.test", guardPassword)
			const email = "editor@revoke-confined.test"
			id, invitee := issue(t, tenant, email, auth.RoleEditor)
			sameRefusal(t, "confined admin", tenant, confinedTok, id, invitee, email, "forbidden")
		})

		t.Run("admin, owner-role invitation", func(t *testing.T) {
			tenant := h.createOrg(root, "revoke-ceiling")
			_, adminTok := h.guardMember(root, tenant, "admin@revoke-ceiling.test", auth.RoleAdmin)
			const email = "owner@revoke-ceiling.test"
			id, invitee := issue(t, tenant, email, auth.RoleOwner)
			sameRefusal(t, "admin above its ceiling", tenant, adminTok, id, invitee, email, "role_ceiling")
		})

		t.Run("owner at sign-in strength, policy passkey", func(t *testing.T) {
			tenant := h.createOrg(root, "revoke-step-up")
			_, ownerTok := h.guardMember(root, tenant, "owner@revoke-step-up.test", auth.RoleOwner)
			const email = "viewer@revoke-step-up.test"
			id, invitee := issue(t, tenant, email, auth.RoleViewer)
			if err := h.authr.SetAdminStepUp(ctx, h.principalOf(root), auth.StepUpPasskey); err != nil {
				t.Fatalf("require passkeys: %v", err)
			}
			sameRefusal(t, "owner without step-up", tenant, ownerTok, id, invitee, email, "step_up_required")

			// The step-up met, the same owner revokes, as it removes a member.
			h.elevate(ownerTok)
			if r := h.do("DELETE", "/v1/invites/"+id, ownerTok, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
				t.Errorf("revoke after the step-up = %d %s, want 204", r.code, r.raw)
			}
			if h.memberOf(invitee, tenant) {
				t.Error("after the step-up the revocation left the membership")
			}
		})
	})
}

// TestRevokedInvitationAddressIsInvitedOrAddedAgain: release gate J2.7r.
// Revoking a pending invitation takes its membership back and leaves the
// account it created with no password and no invitation. That account is this
// organization's to give credentials to and has none of its own, so inviting
// the address again hands out a link that works, and adding it with an initial
// password signs in with that password. Measured on a Community server: the
// second invitation answered 201 with no link and no pending invitation, and
// the initial password answered 401 at sign-in. Each address is added again
// once the removal the revocation started has retired, as it had there.
func TestRevokedInvitationAddressIsInvitedOrAddedAgain(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "invite-again")
		hdr := tenantHdr(tenant)
		invite := func(email string) (id, token string) {
			t.Helper()
			r := h.do("POST", "/v1/onboard", admin, map[string]any{
				"email": email, "role": auth.RoleViewer, "mode": "invite", "delivery": "link",
			}, hdr)
			if r.code != http.StatusCreated {
				t.Fatalf("onboard %s = %d %s", email, r.code, r.raw)
			}
			inv, _ := r.body["invite"].(map[string]any)
			id, _ = inv["id"].(string)
			token, _ = inv["token"].(string)
			if id == "" || token == "" {
				t.Fatalf("onboard %s answered no invitation: %s", email, r.raw)
			}
			return id, token
		}
		revoke := func(id string) {
			t.Helper()
			if r := h.do("DELETE", "/v1/invites/"+id, admin, nil, hdr); r.code != http.StatusNoContent {
				t.Fatalf("revoke = %d %s, want 204", r.code, r.raw)
			}
		}

		// Invited again by link: the new link is pending, accepted, and signs in.
		const again = "again@invite-again.example"
		id, _ := invite(again)
		revoke(id)
		h.retireRemoval(again, tenant)
		_, token := invite(again)
		if r := h.do("GET", "/v1/invites", admin, nil, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, again) {
			t.Errorf("GET /v1/invites after inviting %s again = %d %s, want it pending", again, r.code, r.raw)
		}
		if r := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": consentPassword}, nil); r.code != http.StatusOK {
			t.Fatalf("accept the second invitation = %d %s, want 200", r.code, r.raw)
		}
		h.login(again, consentPassword)

		// Added again with an initial password: that password signs in.
		const added = "added@invite-again.example"
		id, _ = invite(added)
		revoke(id)
		h.retireRemoval(added, tenant)
		const initial = "initialpassword9"
		if r := h.do("POST", "/v1/onboard", admin, map[string]any{
			"email": added, "role": auth.RoleViewer, "mode": "password", "password": initial,
		}, hdr); r.code != http.StatusCreated {
			t.Fatalf("onboard %s with an initial password = %d %s, want 201", added, r.code, r.raw)
		}
		h.login(added, initial)
	})
}

// retireRemoval settles the removal of email from tenant as the retirement pump
// settles it once no module holds anything of the person there: the offboard
// record becomes retired, and the organization may add the address again. This
// harness runs no pump, so a removal here would otherwise stay pending.
func (h *harness) retireRemoval(email string, tenant model.TenantID) {
	h.t.Helper()
	ctx := context.Background()
	eq := func(column, value string) model.Query {
		return model.Query{Filters: []model.Filter{{Column: column, Op: model.OpEq, Value: value}}, Limit: 100}
	}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		users, _, err := as.Users().List(ctx, eq("email", email))
		if err != nil {
			return err
		}
		if len(users) != 1 {
			return fmt.Errorf("%d accounts for %s", len(users), email)
		}
		rows, _, err := as.TenantExclusions().List(ctx, eq("user_id", users[0].ID.String()))
		if err != nil {
			return err
		}
		settled := 0
		for _, x := range rows {
			if x.Kind != model.ExclusionOffboard || x.TargetTenantID != tenant || x.RetirementState == model.RetirementLifted {
				continue
			}
			x.RetirementState, x.NextAttemptAt = model.RetirementRetired, nil
			if _, err := as.TenantExclusions().Update(ctx, x); err != nil {
				return err
			}
			settled++
		}
		if settled == 0 {
			return fmt.Errorf("no removal of %s from the organization to retire", email)
		}
		return nil
	}); err != nil {
		h.t.Fatalf("retire the removal of %s: %v", email, err)
	}
}
