// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// checkPolicy is what the check of a Cedar source answers the holder of token.
func (h *harness) checkPolicy(token string, tenant model.TenantID, source string) resp {
	h.t.Helper()
	r := h.do("POST", govPath+"/pdp/validate", token, map[string]any{"engine": "cedar", "source": source}, tenantHdr(tenant))
	if r.code != http.StatusOK {
		h.t.Fatalf("check %s = %d %s", source, r.code, r.raw)
	}
	return r
}

// policyInForce is what the read of the policy in force answers the holder of token.
func (h *harness) policyInForce(token string, tenant model.TenantID) resp {
	h.t.Helper()
	r := h.do("GET", govPath+"/pdp/active?engine=cedar", token, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		h.t.Fatalf("the policy in force = %d %s", r.code, r.raw)
	}
	return r
}

// TestPdpCheckKnowsTheNamesOfARequest: a check refuses a rule written with a field no request
// carries and names the field. When the policy in force already holds that rule, the check only
// warns, so the rest of an old policy can still be edited, and so does the read of the policy
// in force.
func TestPdpCheckKnowsTheNamesOfARequest(t *testing.T) {
	h, tenant, boss, _ := groupNamesFixture(t)
	const (
		good = `forbid(principal in Role::"viewer", action == Action::"agent:read", resource);`
		old  = `forbid(principal, action == Action::"agent:read", resource) when { resource.client == "800" };`
		says = "no request carries resource.client"
	)

	if r := h.checkPolicy(boss, tenant, good); r.body["ok"] != true || strings.Contains(r.raw, "severity") {
		t.Errorf("check of a good rule = %s, want ok and nothing to say", r.raw)
	}
	if r := h.checkPolicy(boss, tenant, good+"\n"+old); r.body["ok"] != false || !strings.Contains(r.raw, says) || !strings.Contains(r.raw, `"line":2`) {
		t.Errorf("check of a new rule = %s, want it refused on line 2 saying %q", r.raw, says)
	}
	if r := h.policyInForce(boss, tenant); r.body["diagnostics"] != nil {
		t.Errorf("with no policy in force there is nothing to warn about: %s", r.raw)
	}

	h.storeGrant(tenant, old)
	if r := h.checkPolicy(boss, tenant, good+"\n"+old); r.body["ok"] != true || !strings.Contains(r.raw, says) || !strings.Contains(r.raw, `"severity":"warning"`) {
		t.Errorf("check of a rule in force = %s, want ok with a warning saying %q", r.raw, says)
	}
	if r := h.checkPolicy(boss, tenant, old+"\n"+strings.ReplaceAll(old, "800", "100")); r.body["ok"] != false {
		t.Errorf("check of a new rule beside one in force = %s, want the new one refused", r.raw)
	}
	if r := h.policyInForce(boss, tenant); !strings.Contains(r.raw, says) || !strings.Contains(r.raw, `"severity":"warning"`) {
		t.Errorf("the policy in force = %s, want a warning saying %q", r.raw, says)
	}
}

// TestPdpCheckKnowsTheDepartmentsOfTheOrganization: a policy may be written before the
// department or the agent group it is about, so a slug none has is warned about, on the check
// and on the policy in force, until one has it.
func TestPdpCheckKnowsTheDepartmentsOfTheOrganization(t *testing.T) {
	h, tenant, boss, _ := groupNamesFixture(t)
	const source = `forbid(principal, action == Action::"agent:read", resource in Workspace::"payments");
forbid(principal, action == Action::"agent:read", resource in AgentGroup::"payments-bots");`
	h.storeGrant(tenant, source)
	answers := func() map[string]resp {
		return map[string]resp{"check": h.checkPolicy(boss, tenant, source), "policy in force": h.policyInForce(boss, tenant)}
	}

	for name, r := range answers() {
		if r.body["ok"] == false || strings.Contains(r.raw, `"severity":"error"`) ||
			!strings.Contains(r.raw, `no workspace has the slug \"payments\"`) || !strings.Contains(r.raw, `no agent group has the slug \"payments-bots\"`) {
			t.Errorf("%s = %s, want one warning for each slug nobody has", name, r.raw)
		}
	}
	payments := h.createWorkspace(tenant, "payments")
	h.addAgentToGroup(tenant, h.createAgentIn(tenant, "pay-bot", payments).ID, "payments-bots", payments)
	for name, r := range answers() {
		if strings.Contains(r.raw, "severity") {
			t.Errorf("%s = %s, want nothing to say once both exist", name, r.raw)
		}
	}
}

// TestPdpCheckKnowsThePeopleOfTheOrganization: a rule about a user id no active member has
// names nobody, so it is warned about, on the check and on the policy in force. Only who may ask
// about people is told: someone a rule lets read the policy, and nothing more, is not.
func TestPdpCheckKnowsThePeopleOfTheOrganization(t *testing.T) {
	h := newHarness(t)
	h.useApprovalAuthority()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, boss := h.roleUser(admin, tenant, "boss@acme.io", "admin")
	member, reader := h.roleUser(admin, tenant, "luis@acme.io", "viewer")
	about := func(user string) string {
		return `forbid(principal in User::"` + user + `", action == Action::"agent:read", resource);`
	}
	gone := model.NewID().String()
	says := "no active member of the organization has the user id " + gone

	if r := h.checkPolicy(boss, tenant, about(member)); r.body["ok"] != true || strings.Contains(r.raw, "severity") {
		t.Errorf("check of a rule about a member = %s, want ok and nothing to say", r.raw)
	}
	if r := h.checkPolicy(boss, tenant, about(gone)); r.body["ok"] != true || !strings.Contains(r.raw, says) || !strings.Contains(r.raw, `"severity":"warning"`) {
		t.Errorf("check of a rule about nobody = %s, want ok with a warning saying %q", r.raw, says)
	}
	h.storeGrant(tenant, about(gone)+"\n"+`permit(principal in User::"`+member+`", action == Action::"governance:policy:read", resource);`)
	if r := h.policyInForce(boss, tenant); !strings.Contains(r.raw, says) {
		t.Errorf("the policy in force = %s, want a warning saying %q", r.raw, says)
	}
	for name, r := range map[string]resp{"check": h.checkPolicy(reader, tenant, about(gone)), "policy in force": h.policyInForce(reader, tenant)} {
		if strings.Contains(r.raw, "severity") {
			t.Errorf("%s, for someone who may only read the policy = %s, want nothing about who is a member", name, r.raw)
		}
	}
}

// TestPdpCheckForAPersonOfOneDepartment: a person confined to a department cannot read the
// organization's policy nor the other departments. The check still answers them, with what is
// wrong with the rule itself, and tells them nothing of what they cannot see.
func TestPdpCheckForAPersonOfOneDepartment(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, confined := h.confinedUser(admin, tenant, "ana@acme.io", "admin", h.createWorkspace(tenant, "payments"))
	h.createWorkspace(tenant, "treasury")
	const old = `forbid(principal, action == Action::"agent:read", resource) when { resource.client == "800" };`
	h.storeGrant(tenant, old)

	if r := h.checkPolicy(confined, tenant, old); r.body["ok"] != false || !strings.Contains(r.raw, "no request carries resource.client") {
		t.Errorf("check = %s, want the rule refused", r.raw)
	}
	for _, slug := range []string{"payments", "treasury", "nowhere"} {
		if r := h.checkPolicy(confined, tenant, `forbid(principal, action == Action::"agent:read", resource in Workspace::"`+slug+`");`); r.body["ok"] != true || strings.Contains(r.raw, "severity") {
			t.Errorf("check of a rule about %s = %s, want ok and nothing about which departments exist", slug, r.raw)
		}
	}
}
