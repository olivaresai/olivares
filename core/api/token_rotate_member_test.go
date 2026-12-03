// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// A stored member token rotates in every edition: rotating keeps the role the
// token already carries, it does not give the member role anew, so the server's member
// role gate is not asked. The replacement works and the old token stops, both where the
// server gives the role and where it does not (Community, or a server whose gate now
// refuses): before, the second answered 501 role_unavailable and left the old token live.
func TestAStoredMemberTokenRotatesInEveryEdition(t *testing.T) {
	for _, tc := range []struct {
		name  string
		gives bool
	}{
		{"the server gives the member role", true},
		{"the server does not give the member role", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gives atomic.Bool
			gives.Store(true)
			h := newHarnessOpts(t, func(o *api.Options) {
				o.Authenticator.SetMemberRoleGate(func() error {
					if gives.Load() {
						return nil
					}
					return auth.ErrRoleUnavailable
				})
			})
			super := h.adminLogin()
			tenant := h.createOrg(super, "acme")
			issued := h.do("POST", "/v1/tokens", super, map[string]any{"name": "ci-member", "tenant": tenant.String(), "role": auth.RoleMember}, nil)
			old, _ := issued.body["token"].(string)
			oldID, _ := issued.body["id"].(string)
			if issued.code != http.StatusCreated || old == "" || oldID == "" {
				t.Fatalf("issue a member token = %d %s", issued.code, issued.raw)
			}
			gives.Store(tc.gives)

			rotated := h.do("POST", "/v1/tokens/"+oldID+"/rotate", super, nil, nil)
			fresh, _ := rotated.body["token"].(string)
			if rotated.code != http.StatusCreated || fresh == "" || fresh == old || rotated.body["revoked_id"] != oldID {
				t.Fatalf("rotate the stored member token = %d %s; want 201 with a new token and revoked_id %s", rotated.code, rotated.raw, oldID)
			}
			if w := h.do("GET", "/v1/auth/whoami", old, nil, tenantHdr(tenant)); w.code != http.StatusUnauthorized {
				t.Errorf("the old member token after rotation = %d %s; want 401", w.code, w.raw)
			}
			if w := h.do("GET", "/v1/auth/whoami", fresh, nil, tenantHdr(tenant)); w.code != http.StatusOK {
				t.Errorf("the replacement member token = %d %s; want 200", w.code, w.raw)
			}
			// The replacement carries the member role, not a broader one.
			principal, err := h.authr.Authenticate(t.Context(), fresh)
			if err != nil {
				t.Fatal(err)
			}
			if role, ok := principal.RoleIn(tenant); !ok || role != auth.RoleMember {
				t.Errorf("the replacement's role = %q, %v; want member", role, ok)
			}
		})
	}
}
