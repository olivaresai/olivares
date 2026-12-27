// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// financeRule is the area's example rule with the group written as the administrator
// knows it.
const financeRule = `forbid (principal in Group::"Finance", action == Action::"sessions:run:write", resource)
when { resource.kind == "session.launch" && resource.network == "true" };`

// groupNamesFixture is an organization with its administrator, Ana in Finance and Eve
// outside it.
func groupNamesFixture(t *testing.T) (h *harness, tenant model.TenantID, boss string, finance model.ID) {
	t.Helper()
	h = newHarness(t)
	h.asks("sessions:run:write")
	h.useApprovalAuthority()
	admin := h.adminLogin()
	tenant = h.createOrg(admin, "acme")
	_, boss = h.roleUser(admin, tenant, "boss@acme.io", "admin")
	anaID, _ := h.roleUser(admin, tenant, "ana@acme.io", "editor")
	h.roleUser(admin, tenant, "eve@acme.io", "editor")
	finance = h.createGroup(auth.Principal{}, tenant, "Finance", "", anaID)
	return h, tenant, boss, finance
}

func (h *harness) dryRunLaunch(boss string, tenant model.TenantID, source, person string) resp {
	h.t.Helper()
	return h.do("POST", govPath+"/pdp/dry-run", boss, map[string]any{
		"engine": "cedar", "source": source,
		"request": map[string]any{
			"principal":  map[string]any{"person": person},
			"permission": "sessions:run:write",
			"resource":   map[string]any{"kind": "session.launch", "extra": map[string]any{"network": "true"}},
		},
	}, tenantHdr(tenant))
}

// A rule names a group as written, Group::"Finance": tested before it is saved, it reaches
// the group's members and nobody else.
func TestPdpGroupWrittenByNameReachesItsMembers(t *testing.T) {
	h, tenant, boss, _ := groupNamesFixture(t)
	for person, allow := range map[string]bool{"ana@acme.io": false, "eve@acme.io": true} {
		r := h.dryRunLaunch(boss, tenant, financeRule, person)
		if r.code != http.StatusOK || r.body["allow"] != allow {
			t.Errorf("%s = %d %s, want allow=%v", person, r.code, r.raw, allow)
		}
	}
}

// A name no group of the organization carries is refused by its name, never compiled into a
// rule that silently reaches nobody.
func TestPdpUnknownGroupNameIsRefusedByName(t *testing.T) {
	h, tenant, boss, _ := groupNamesFixture(t)
	source := strings.ReplaceAll(financeRule, `"Finance"`, `"Finanzas"`)
	r := h.dryRunLaunch(boss, tenant, source, "ana@acme.io")
	if r.code != http.StatusBadRequest || !strings.Contains(r.raw, `no group named \"Finanzas\"`) {
		t.Fatalf("dry-run naming an unknown group = %d %s, want 400 naming it", r.code, r.raw)
	}
	v := h.do("POST", govPath+"/pdp/validate", boss, map[string]any{"engine": "cedar", "source": source}, tenantHdr(tenant))
	if v.code != http.StatusOK || v.body["ok"] != false || !strings.Contains(v.raw, `no group named \"Finanzas\"`) {
		t.Fatalf("validate naming an unknown group = %d %s, want ok:false naming it", v.code, v.raw)
	}
}

// A group already written by its id stays as it is.
func TestPdpGroupWrittenByIDIsUnchanged(t *testing.T) {
	h, tenant, boss, finance := groupNamesFixture(t)
	source := strings.ReplaceAll(financeRule, `"Finance"`, `"`+finance.String()+`"`)
	if r := h.dryRunLaunch(boss, tenant, source, "ana@acme.io"); r.code != http.StatusOK || r.body["allow"] != false {
		t.Fatalf("a rule naming the group by id = %d %s, want deny", r.code, r.raw)
	}
}

// REQUEST_CHANGES ca05ab13: a group reference is a Cedar entity token, not a substring.
// Cedar allows whitespace around «::», so a spaced reference written by name resolves too,
// and a group named in a comment or inside another string is no reference: it is neither
// resolved nor refused.
func TestPdpGroupNamesFollowCedarTokens(t *testing.T) {
	h, tenant, boss, _ := groupNamesFixture(t)
	spaced := strings.ReplaceAll(financeRule, `Group::"Finance"`, `Group :: "Finance"`)
	for person, allow := range map[string]bool{"ana@acme.io": false, "eve@acme.io": true} {
		if r := h.dryRunLaunch(boss, tenant, spaced, person); r.code != http.StatusOK || r.body["allow"] != allow {
			t.Errorf("spaced reference, %s = %d %s, want allow=%v", person, r.code, r.raw, allow)
		}
	}
	commented := "// old example: Group::\"Former Finance\"\n" + financeRule
	if r := h.dryRunLaunch(boss, tenant, commented, "ana@acme.io"); r.code != http.StatusOK || r.body["allow"] != false {
		t.Errorf("a group named in a comment = %d %s, want the rule to compile and deny Ana", r.code, r.raw)
	}
	inString := `forbid (principal in Group::"Finance", action == Action::"sessions:run:write", resource)
when { resource.kind == "session.launch" && context.permission != "see Group::\"Gone\"" };`
	if r := h.dryRunLaunch(boss, tenant, inString, "eve@acme.io"); r.code != http.StatusOK || r.body["allow"] != true {
		t.Errorf("a group named inside a string = %d %s, want it ignored (Eve allowed)", r.code, r.raw)
	}
}
