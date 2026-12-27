// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Identities are the organization's, so the governance routes let nobody who is confined to a
// department bind an agent or unbind it. The agent routes give the same answer, for the agents
// of the person's own department too: such an administrator would otherwise free an agent from
// a blocked identity, or give one of theirs what any identity of the organization may read.
func TestAnAdministratorOfADepartmentBindsNoAgent(t *testing.T) {
	h := newHarness(t)
	super := h.adminLogin()
	tenant := h.createOrg(super, "larkspur")
	hdr := tenantHdr(tenant)
	dept := h.createWorkspace(tenant, "payments")
	_, confined := h.confinedUser(super, tenant, "payments-admin@larkspur.example", auth.RoleAdmin, dept)
	h.seedIdentity(tenant, "nhi:deploy", "vault_entity", "vault", "nhi", false)
	h.seedIdentity(tenant, "nhi:healthy", "vault_entity", "vault", "nhi", false)
	h.blockIdentity(tenant, "nhi:deploy", "none", "external credential revocation (CAEP)")
	stopped, healthy := h.identityID(tenant, "nhi:deploy"), h.identityID(tenant, "nhi:healthy")
	bound, free := h.createAgentIn(tenant, "deploy", dept), h.createAgentIn(tenant, "free", dept)
	h.resetAgent(tenant, bound.ID, "agent-deploy", stopped)
	h.resetAgent(tenant, free.ID, "agent-free", "")

	body := func(more map[string]any) map[string]any {
		out := map[string]any{"name": "bot", "kind": "claude-code", "workspace_id": dept.String()}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	boundPath, freePath := "/v1/agents/"+bound.ID.String(), "/v1/agents/"+free.ID.String()
	for _, tc := range []struct {
		name, method, path string
		body               any
	}{
		{"the governance route unbinds", "DELETE", govPath + "/agents/" + bound.ID.String() + "/identity", nil},
		{"an update unbinds", "PATCH", boundPath, body(map[string]any{"identity_id": ""})},
		{"an update names another identity", "PATCH", boundPath, body(map[string]any{"identity_id": healthy.String()})},
		{"an update names another external id", "PATCH", boundPath, body(map[string]any{"external_id": "agent-other"})},
		{"an update binds", "PATCH", freePath, body(map[string]any{"identity_id": healthy.String()})},
		{"a new agent is bound", "POST", "/v1/agents", body(map[string]any{"identity_id": healthy.String()})},
		{"a bound agent is deleted", "DELETE", boundPath, nil},
	} {
		r := h.do(tc.method, tc.path, confined, tc.body, hdr)
		if r.code != http.StatusForbidden {
			t.Errorf("%s = %d %s, want 403", tc.name, r.code, r.raw)
		}
		if tc.path != boundPath && tc.path != freePath && tc.path != "/v1/agents" {
			continue
		}
		if !strings.Contains(r.raw, "governance:identity:admin") || !strings.Contains(r.raw, "whole organization") {
			t.Errorf("%s: the refusal does not say who may: %s", tc.name, r.raw)
		}
		if blocked, _, err := h.gov.NHIEnforcementForAgentRef(context.Background(), tenant, "agent-deploy"); err != nil || !blocked {
			t.Errorf("%s: the agent of the blocked identity is free (%v)", tc.name, err)
		}
		if got := h.getAgent(tenant, free.ID).IdentityID; got != "" {
			t.Errorf("%s: the unbound agent has the identity %s", tc.name, got)
		}
		if t.Failed() && tc.method != "DELETE" {
			// Each request starts from the same agents, so that one that is let through hides no other.
			h.resetAgent(tenant, bound.ID, "agent-deploy", stopped)
			h.resetAgent(tenant, free.ID, "agent-free", "")
		}
	}

	// What is not a binding stays theirs, in their department.
	for _, tc := range []struct {
		name, method, path string
		body               any
		want               int
	}{
		{"an edit that keeps the identity", "PATCH", boundPath, body(map[string]any{"identity_id": stopped.String(), "external_id": "agent-deploy"}), http.StatusOK},
		{"an edit that leaves it out", "PATCH", boundPath, body(nil), http.StatusOK},
		{"a new agent with no identity", "POST", "/v1/agents", body(nil), http.StatusCreated},
		{"the deletion of an agent with no identity", "DELETE", freePath, nil, http.StatusNoContent},
	} {
		if r := h.do(tc.method, tc.path, confined, tc.body, hdr); r.code != tc.want {
			t.Errorf("%s = %d %s, want %d", tc.name, r.code, r.raw, tc.want)
		}
	}
	if got := h.getAgent(tenant, bound.ID); got.IdentityID != model.ID(stopped) || got.ExternalID != "agent-deploy" {
		t.Errorf("the edits changed the binding: %+v", got)
	}
}

// Runs that no person started follow the department of their agent, so the administrator of a
// department does not put one of its agents in another, nor in none.
func TestAnAdministratorOfADepartmentMovesNoAgentOutOfIt(t *testing.T) {
	h := newHarness(t)
	super := h.adminLogin()
	tenant := h.createOrg(super, "larkspur")
	hdr := tenantHdr(tenant)
	own, other := h.createWorkspace(tenant, "payments"), h.createWorkspace(tenant, "legal")
	_, confined := h.confinedUser(super, tenant, "payments-admin@larkspur.example", auth.RoleAdmin, own)
	_, admin := h.roleUser(super, tenant, "admin@larkspur.example", auth.RoleAdmin)
	agent := h.createAgentIn(tenant, "bot", own)
	path := "/v1/agents/" + agent.ID.String()
	body := func(ws any) map[string]any {
		return map[string]any{"name": "renamed", "kind": "claude-code", "workspace_id": ws}
	}

	for name, ws := range map[string]any{"another department": other.String(), "no department": "", "a department left out": nil} {
		r := h.do("PATCH", path, confined, body(ws), hdr)
		if r.code != http.StatusForbidden || !strings.Contains(r.raw, "membership:write") || !strings.Contains(r.raw, "whole organization") {
			t.Errorf("a move to %s = %d %s, want 403 that says who may", name, r.code, r.raw)
		}
		if got := h.getAgent(tenant, agent.ID); got.WorkspaceID != own || got.Name != "bot" {
			t.Errorf("a move to %s was written: department %s, name %q", name, got.WorkspaceID, got.Name)
			h.placeAgent(tenant, agent.ID, own)
		}
		if ws == nil {
			continue
		}
		if r := h.do("POST", "/v1/agents", confined, body(ws), hdr); r.code != http.StatusForbidden {
			t.Errorf("a new agent in %s = %d %s, want 403", name, r.code, r.raw)
		}
	}

	if r := h.do("PATCH", path, confined, body(own.String()), hdr); r.code != http.StatusOK || h.getAgent(tenant, agent.ID).WorkspaceID != own {
		t.Errorf("an edit in the department = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do("PATCH", path, admin, body(other.String()), hdr); r.code != http.StatusOK || h.getAgent(tenant, agent.ID).WorkspaceID != other {
		t.Errorf("a move by an administrator of the organization = %d %s, want 200", r.code, r.raw)
	}
}

func (h *harness) placeAgent(tenant model.TenantID, id, ws model.ID) {
	h.t.Helper()
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		a, err := sc.Agents().Get(ctx, id)
		if err != nil {
			return err
		}
		a.Name, a.WorkspaceID = "bot", ws
		_, err = sc.Agents().Update(ctx, a)
		return err
	}); err != nil {
		h.t.Fatalf("place agent: %v", err)
	}
}
