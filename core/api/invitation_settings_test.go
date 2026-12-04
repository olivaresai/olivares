// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// The invitations policy is deployment-wide: GET and PUT /v1/system/invitations need system
// administration, a write meets the configured step-up, and the days are 1 to 30.
func TestInvitationSettingsRequireSystemAdminAndValidate(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "invitation-settings")
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": "owner@invitation-settings.test", "password": "tenantowner1", "tenant": tenant.String(), "role": auth.RoleOwner}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("owner = %d %s", r.code, r.raw)
	}
	r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": "owner@invitation-settings.test", "password": "tenantowner1"}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("login = %d %s", r.code, r.raw)
	}
	owner := r.body["token"].(string)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, tc := range []struct {
			token  string
			status int
		}{{"", 401}, {owner, 403}} {
			r = h.do(method, "/v1/system/invitations", tc.token, map[string]any{"ttl_days": 14}, nil)
			if r.code != tc.status {
				t.Fatalf("%s expected %d, got %d %s", method, tc.status, r.code, r.raw)
			}
		}
	}

	r = h.do(http.MethodGet, "/v1/system/invitations", admin, nil, nil)
	if r.code != http.StatusOK || r.body["ttl_days"] != float64(7) {
		t.Fatalf("default read = %d %s, want 7 days", r.code, r.raw)
	}
	// The field is required and bounded: an empty body must not silently reset the policy.
	for _, body := range []map[string]any{{}, {"ttl_days": 0}, {"ttl_days": 31}, {"ttl_days": "seven"}} {
		r = h.do(http.MethodPut, "/v1/system/invitations", admin, body, nil)
		if r.code != http.StatusBadRequest {
			t.Fatalf("PUT %v = %d %s, want 400", body, r.code, r.raw)
		}
	}
	r = h.do(http.MethodGet, "/v1/system/invitations", admin, nil, nil)
	if r.code != http.StatusOK || r.body["ttl_days"] != float64(7) {
		t.Fatalf("read after refusals = %d %s, want 7 days", r.code, r.raw)
	}

	h.requirePasskeyStepUp()
	r = h.do(http.MethodPut, "/v1/system/invitations", admin, map[string]any{"ttl_days": 14}, nil)
	if r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
		t.Fatalf("write without step-up = %d %s", r.code, r.raw)
	}
	h.elevate(admin)
	r = h.do(http.MethodPut, "/v1/system/invitations", admin, map[string]any{"ttl_days": 14}, nil)
	if r.code != http.StatusOK || r.body["ttl_days"] != float64(14) {
		t.Fatalf("write = %d %s", r.code, r.raw)
	}
	r = h.do(http.MethodGet, "/v1/system/invitations", admin, nil, nil)
	if r.code != http.StatusOK || r.body["ttl_days"] != float64(14) {
		t.Fatalf("read back = %d %s, want 14 days", r.code, r.raw)
	}
}
