// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// TestAgentGroupStoredReadsAndRemovals: creating and changing an agent group is Business
// (TestAgentGroupCRUD runs it in the licensed build). A group already stored stays
// readable, an agent can be taken out of it and the group removed; the create and
// change verbs answer the route gate's 403 edition_required naming Business, since this
// build links no handler for them.
func TestAgentGroupStoredReadsAndRemovals(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	groupID := seedAgentGroup(t, h, tenant, "Payments bots", "payments-bots", "")
	ar := h.do("POST", "/v1/agents", admin, map[string]any{"name": "bot", "kind": "claude-code"}, tenantHdr(tenant))
	if ar.code != http.StatusCreated {
		t.Fatalf("create agent = %d %s", ar.code, ar.raw)
	}
	agentID := ar.body["id"].(string)
	seedAgentGroupMember(t, h, tenant, groupID, agentID)

	if r := h.do("GET", "/v1/agent-groups/"+groupID, admin, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["slug"] != "payments-bots" {
		t.Fatalf("get group = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/agent-groups/"+groupID+"/members", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK || len(r.body["items"].([]any)) != 1 {
		t.Fatalf("roster = %d %s", r.code, r.raw)
	}
	for _, write := range []struct{ method, path string }{
		{"POST", "/v1/agent-groups"},
		{"PATCH", "/v1/agent-groups/" + groupID},
		{"PUT", "/v1/agent-groups/" + groupID + "/members/" + agentID},
	} {
		r := h.do(write.method, write.path, admin, map[string]any{"name": "x", "slug": "x"}, tenantHdr(tenant))
		body, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || body["code"] != "edition_required" || body["edition"] != license.EditionBusiness || body["capability"] != "agent-groups" {
			t.Fatalf("%s %s = %d %s, want 403 edition_required naming business and agent-groups", write.method, write.path, r.code, r.raw)
		}
	}

	if r := h.do("DELETE", "/v1/agent-groups/"+groupID+"/members/"+agentID, admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/agent-groups/"+groupID, admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		t.Fatalf("delete group = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/agent-groups/"+groupID, admin, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("get deleted group = %d, want 404", r.code)
	}
}
