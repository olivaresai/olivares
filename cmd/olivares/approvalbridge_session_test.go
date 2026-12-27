// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/gitpublish"
)

// With a service token configured, the ship gate still finds, reads and spends the request a
// session's publication opened, once the person who launched the session approves it. The token
// itself is one more caller who may not read what a session asks.
func TestConfiguredBridgeSpendsWhatASessionAsked(t *testing.T) {
	h := newHarness(t)
	token := h.mintBoundToken(t, "editor")
	b := buildBridge(t, h, token)
	b.UseLocalProposer(h.set.gov.EngineApprovals())
	ivanID, ivan := h.person("ivan@bridge.example", auth.RoleEditor)
	gate := shipGate{policy: fakeShipPolicy{}, bridge: b}
	req := gitpublish.GateRequest{
		Action: "gitpublish.push", SubjectKind: gitpublish.FolderGateSubject, SubjectRef: "target-one", PlanHash: "plan-one",
		Reason: "Publish the session's folder.", RequestedBy: "user:" + ivanID, LaunchedBy: "user:" + ivanID, SessionRef: "osn_" + model.NewID().String(),
		ConsumerID: "op-1", RequireApproval: true,
	}
	tenant := model.TenantID(h.tenantA)
	waiting, err := gate.Authorize(t.Context(), tenant, req)
	if err != nil || waiting.State != gitpublish.GatePending || waiting.Ref == "" {
		t.Fatalf("the first ask = %+v, %v, want a request that waits", waiting, err)
	}
	if again, err := gate.Authorize(t.Context(), tenant, req); err != nil || again != waiting {
		t.Fatalf("the same ask again = %+v, %v, want the same request %+v", again, err, waiting)
	}
	if code, raw := h.req("GET", "/v1/m/governance/approvals/"+waiting.Ref, token, h.tenantA, nil); code != http.StatusNotFound {
		t.Fatalf("the service token reads what a session asked = %d %s, want 404", code, raw)
	}
	if code, raw := h.decide(t, ivan, waiting.Ref, "approve"); code != http.StatusOK {
		t.Fatalf("Ivan approves his session's publication = %d %s", code, raw)
	}
	granted, err := gate.Authorize(t.Context(), tenant, req)
	if err != nil || granted.State != gitpublish.GateGranted || granted.Ref != waiting.Ref {
		t.Fatalf("the ask after the approval = %+v, %v, want %s granted", granted, err, waiting.Ref)
	}
	// The grant is spent once: the next publication asks again.
	req.ConsumerID = "op-2"
	if next, err := gate.Authorize(t.Context(), tenant, req); err != nil || next.State != gitpublish.GatePending || next.Ref == waiting.Ref {
		t.Fatalf("the next publication = %+v, %v, want a new request that waits", next, err)
	}
}
