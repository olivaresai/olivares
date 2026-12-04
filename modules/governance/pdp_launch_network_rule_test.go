// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// The area's example rule, «people in Finance may not run sessions with network access»,
// written in the one policy editor and tested against a named person before it is saved:
// a session launch is asked as resource kind session.launch with the attribute network.
func TestPdpExampleRuleKeepsFinanceOffTheNetwork(t *testing.T) {
	h := newHarness(t)
	h.useApprovalAuthority()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, boss := h.roleUser(admin, tenant, "boss@acme.io", "admin")
	anaID, _ := h.roleUser(admin, tenant, "ana@acme.io", "editor")
	h.roleUser(admin, tenant, "eve@acme.io", "editor")
	finance := h.createGroup(auth.Principal{}, tenant, "Finance", "", anaID)
	src := `forbid (principal in Group::"` + finance.String() + `", action == Action::"sessions:run:write", resource)
when { resource.kind == "session.launch" && resource.network == "true" };`

	for _, tc := range []struct {
		person, network string
		allow           bool
	}{
		{"ana@acme.io", "true", false},
		{"ana@acme.io", "false", true},
		{"eve@acme.io", "true", true},
	} {
		r := h.do("POST", govPath+"/pdp/dry-run", boss, map[string]any{
			"engine": "cedar", "source": src,
			"request": map[string]any{
				"principal":  map[string]any{"person": tc.person},
				"permission": "sessions:run:write",
				"resource":   map[string]any{"kind": "session.launch", "extra": map[string]any{"network": tc.network}},
			},
		}, tenantHdr(tenant))
		if r.code != http.StatusOK || r.body["evaluated"] != true || r.body["allow"] != tc.allow {
			t.Errorf("%s launching with network=%s = %d %s, want allow=%v", tc.person, tc.network, r.code, r.raw, tc.allow)
		}
	}
}
