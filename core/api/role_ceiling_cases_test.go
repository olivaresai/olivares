// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// roleOf is the account's stored role in tenant, or "" without a membership.
func (h *harness) roleOf(user model.ID, tenant model.TenantID) string {
	h.t.Helper()
	ctx := context.Background()
	var role string
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: user.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
		}, Limit: 1})
		if len(ms) > 0 {
			role = ms[0].Role
		}
		return err
	}); err != nil {
		h.t.Fatalf("read membership: %v", err)
	}
	return role
}

// refusalOf reads the error envelope of r: its code, message, remedy and remedy key.
func refusalOf(r resp) (code, message, remedy, key string) {
	e, _ := r.body["error"].(map[string]any)
	code, _ = e["code"].(string)
	message, _ = e["message"].(string)
	remedy, _ = e["remedy"].(string)
	key, _ = e["remedy_key"].(string)
	return code, message, remedy, key
}

// A role refusal says what was refused. The code and status stay
// 403 role_ceiling in every case; the message and the remedy name the case: a role given
// above the caller's own, or an act on a person whose role is above the caller's (a lower
// role for them, their removal, their password, their sign-ins). The last owner's role
// change answers 409 last_owner as before, said as a role change.
func TestARoleRefusalSaysWhatWasRefused(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		root := h.elevatedAdmin()
		tenant := h.createOrg(root, "role-cases")
		owner, _ := h.guardMember(root, tenant, "owner@role-cases.test", auth.RoleOwner)
		admin, adminTok := h.guardMember(root, tenant, "admin@role-cases.test", auth.RoleAdmin)
		member, _ := h.guardMember(root, tenant, "member@role-cases.test", auth.RoleViewer)
		h.requireStepUp(auth.StepUpNone)

		const (
			grantText  = "auth: cannot grant a role above your own"
			grantFix   = "Ask someone whose role is at least the one you are granting to make this change."
			personFix  = "Ask someone whose role is at least that person's to make this change."
			personKey  = "role_ceiling_person_above"
			grantKey   = "role_ceiling"
			ownerToSee = auth.RoleViewer
		)
		cases := []struct {
			name                 string
			r                    resp
			message, remedy, key string
		}{
			{"lower the owner's role", h.do("POST", "/v1/memberships", adminTok, map[string]any{
				"user_id": owner.String(), "tenant": tenant.String(), "role": ownerToSee,
			}, nil), "auth: cannot change the role of a person whose role is above your own", personFix, personKey},
			{"make a viewer owner", h.do("POST", "/v1/memberships", adminTok, map[string]any{
				"user_id": member.String(), "tenant": tenant.String(), "role": auth.RoleOwner,
			}, nil), grantText, grantFix, grantKey},
			{"make oneself owner", h.do("POST", "/v1/memberships", adminTok, map[string]any{
				"user_id": admin.String(), "tenant": tenant.String(), "role": auth.RoleOwner,
			}, nil), grantText, grantFix, grantKey},
			{"remove the owner", h.do("DELETE", removeMemberPath(owner), adminTok, nil, tenantHdr(tenant)),
				"auth: cannot remove a person whose role is above your own", personFix, personKey},
		}
		for _, c := range cases {
			code, message, remedy, key := refusalOf(c.r)
			if c.r.code != http.StatusForbidden || code != "role_ceiling" {
				t.Errorf("%s = %d %s, want 403 role_ceiling", c.name, c.r.code, c.r.raw)
				continue
			}
			if message != c.message || remedy != c.remedy || key != c.key {
				t.Errorf("%s: message %q, remedy %q, key %q; want %q, %q, %q", c.name, message, remedy, key, c.message, c.remedy, c.key)
			}
		}
		if role := h.roleOf(owner, tenant); role != auth.RoleOwner {
			t.Errorf("the refused requests changed the owner's role to %q", role)
		}

		// The last owner: only someone above an owner reaches the check (an owner cannot
		// change their own role), so the deployment's administrator asks.
		r := h.do("POST", "/v1/memberships", root, map[string]any{
			"user_id": owner.String(), "tenant": tenant.String(), "role": auth.RoleAdmin,
		}, nil)
		code, message, remedy, _ := refusalOf(r)
		if r.code != http.StatusConflict || code != "last_owner" {
			t.Fatalf("lowering the last owner = %d %s, want 409 last_owner", r.code, r.raw)
		}
		if message != "auth: the organization's last active owner cannot be given another role" || remedy != "Make another member an owner first." {
			t.Errorf("lowering the last owner: message %q, remedy %q", message, remedy)
		}
		if r := h.do("DELETE", removeMemberPath(owner), root, nil, tenantHdr(tenant)); r.code != http.StatusConflict {
			t.Errorf("removing the last owner = %d %s, want 409", r.code, r.raw)
		} else if _, message, _, _ := refusalOf(r); message != "auth: the organization's last active owner cannot be removed" {
			t.Errorf("removing the last owner: message %q, want the removal's", message)
		}
	})
}
