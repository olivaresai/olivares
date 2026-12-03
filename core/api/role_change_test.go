// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRoleChangeNeedsStepUpAndKeepsLastOwner: a signed-in administrator changes
// a role only past the deployment's administrative step-up, never their own, and
// never leaves the organization without an active owner.
func TestRoleChangeNeedsStepUpAndKeepsLastOwner(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "role-change")
		owner := h.onboardPassword(admin, tenant, "owner@role-change.example", auth.RoleOwner, consentPassword)
		other := h.onboardPassword(admin, tenant, "other@role-change.example", auth.RoleViewer, consentPassword)
		ownerSession := h.login("owner@role-change.example", consentPassword)
		change := func(token string, user model.ID, role string) resp {
			return h.do("POST", "/v1/memberships", token, map[string]any{"user_id": user.String(), "tenant": tenant.String(), "role": role}, nil)
		}

		h.requireStepUp(auth.StepUpTOTP)
		if r := change(ownerSession, other, auth.RoleEditor); r.code != http.StatusForbidden || errCode(r.body) != "step_up_required" {
			t.Errorf("role change without the step-up = %d %s, want 403 step_up_required", r.code, r.raw)
		}
		h.requireStepUp(auth.StepUpNone)

		if r := change(ownerSession, owner, auth.RoleAdmin); r.code != http.StatusConflict || errCode(r.body) != "cannot_change_own_role" {
			t.Errorf("own role change = %d %s, want 409 cannot_change_own_role", r.code, r.raw)
		}
		if r := change(admin, owner, auth.RoleAdmin); r.code != http.StatusConflict || errCode(r.body) != "last_owner" {
			t.Errorf("demote the last owner = %d %s, want 409 last_owner", r.code, r.raw)
		}
		if r := change(admin, other, auth.RoleOwner); r.code != http.StatusCreated {
			t.Fatalf("promote another owner = %d %s, want 201", r.code, r.raw)
		}
		r := change(admin, owner, auth.RoleAdmin)
		if r.code != http.StatusCreated || r.body["role"] != auth.RoleAdmin {
			t.Fatalf("demote an owner who is not the last = %d %s, want 201 admin", r.code, r.raw)
		}
		// The change is audited by its name (B4: «Audit membership.role_change»), on the membership,
		// in the system chain where every membership event is.
		membership, _ := r.body["id"].(string)
		var actions []string
		if err := h.st.AuthView(context.Background(), func(as store.AuthScope) error {
			walker, ok := as.Audit().(store.CanonicalWalker)
			if !ok {
				return errors.New("audit lacks canonical metadata")
			}
			return walker.WalkCanonical(context.Background(), 1, func(ev model.AuditEvent, _ string, _ []byte) error {
				if ev.TargetID.String() == membership && strings.HasPrefix(ev.Action, "membership.") && ev.Action != "membership.grant" {
					actions = append(actions, ev.Action)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		if len(actions) != 1 || actions[0] != "membership.role_change" {
			t.Errorf("the membership's events after one role change = %v, want [membership.role_change]", actions)
		}
	})
}
