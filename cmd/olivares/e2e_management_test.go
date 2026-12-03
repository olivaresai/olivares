// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// Management layer (modules VI, VII, VIII, XIV): the actionable governance,
// deploy, knowledge and catalog flows driven through their real write APIs. Where
// a seam is deny-closed by design in the composition root (deploy executor /
// approval gate), the test asserts the honest fail-closed shape, never a faked
// success — and the gap is reported to its owning session, not patched here.

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/seed"
)

// agentID resolves a seeded agent's core id by its external id.
func (h *harness) agentID(externalID string) string {
	h.t.Helper()
	list := h.getJSON(h.adminToken, h.tenantA, "/v1/agents?limit=100")
	for _, a := range items(list) {
		if a["external_id"] == externalID {
			id, _ := a["id"].(string)
			return id
		}
	}
	h.t.Fatalf("agent %q not found", externalID)
	return ""
}

func TestE2E_Governance_HITLApprovalAndBinding(t *testing.T) {
	h := newHarness(t)
	// Separation of duty needs a second human with the approval-admin tier — and
	// deploy.apply is in the default CRITICAL set, so releasing it takes TWO
	// distinct humans (the engine-floored dual authorization, NIST AC-3(2)).
	decider := h.newUser("approver@e2e.test", "approver-pass-1", h.tenantA, "admin")
	decider2 := h.newUser("approver2@e2e.test", "approver-pass-2", h.tenantA, "admin")

	// The superadmin (requester) opens an approval request asking for a single
	// approval — the engine floors a CRITICAL action at 2 (a requester can never
	// lower their own bar).
	var ap struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		Required int    `json:"required_approvals"`
		RiskTier string `json:"risk_tier"`
	}
	if code := h.reqInto("POST", "/v1/m/governance/approvals", h.adminToken, h.tenantA, map[string]any{
		"subject_kind": "deployment", "subject_ref": "svc-1",
		"action": "deploy.apply", "reason": "ship v2", "required_approvals": 1,
	}, &ap); code != http.StatusCreated || ap.ID == "" {
		t.Fatalf("create approval = %d", code)
	}
	assertEq(t, "approval.status", ap.Status, "pending")
	assertEq(t, "approval.risk_tier", ap.RiskTier, "critical")
	if ap.Required != 2 {
		t.Fatalf("approval.required_approvals = %d, want the critical floor 2", ap.Required)
	}

	// Separation of duty: the requester cannot decide their own request.
	if code, _ := h.req("POST", "/v1/m/governance/approvals/"+ap.ID+"/decisions", h.adminToken, h.tenantA, map[string]any{
		"decision": "approve",
	}); code != http.StatusForbidden {
		t.Errorf("self-approval = %d, want 403 (separation of duty)", code)
	}

	// A distinct admin approves → one of two: still pending.
	if code, raw := h.req("POST", "/v1/m/governance/approvals/"+ap.ID+"/decisions", decider, h.tenantA, map[string]any{
		"decision": "approve", "note": "lgtm",
	}); code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("approve = %d: %s", code, raw)
	}
	got := h.getJSON(h.adminToken, h.tenantA, "/v1/m/governance/approvals/"+ap.ID)
	assertEq(t, "approval.after-one", got["status"], "pending")

	// The second distinct admin crosses the dual-control threshold.
	if code, raw := h.req("POST", "/v1/m/governance/approvals/"+ap.ID+"/decisions", decider2, h.tenantA, map[string]any{
		"decision": "approve", "note": "lgtm too",
	}); code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("second approve = %d: %s", code, raw)
	}
	got = h.getJSON(h.adminToken, h.tenantA, "/v1/m/governance/approvals/"+ap.ID)
	assertEq(t, "approval.final", got["status"], "approved")

	// Bind an agent to a freshly-minted NHI (resolves attribution for the graph).
	var bind struct {
		Minted bool `json:"minted"`
	}
	if code := h.reqInto("POST", "/v1/m/governance/agents/"+h.agentID(seed.AgentCoder)+"/identity", h.adminToken, h.tenantA, map[string]any{
		"mint": true,
	}, &bind); code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("bind identity = %d", code)
	}
	if !bind.Minted {
		t.Error("identity bind did not mint an NHI")
	}
}
