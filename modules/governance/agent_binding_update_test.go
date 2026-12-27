// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The states of an identity that stop the agents bound to it, as the lifecycle stores them: a
// revocation from outside quarantines it, and a person offboards it, first so that it can be
// restored and then for good.
var blockedIdentities = []struct{ name, offboard, reason string }{
	{"quarantined", "none", "external credential revocation (CAEP)"},
	{"offboarded, recoverable", "soft_deleted", "offboarded"},
	{"offboarded for good", "finalized", "offboarded"},
}

// blockIdentity stores the lifecycle row of an identity that is blocked.
func (h *harness) blockIdentity(tenant model.TenantID, ref, offboard, reason string) {
	h.t.Helper()
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("governance.nhi_lifecycle")
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			"identity_ref": ref, "source": "vault", "criticality": "medium", "max_age_seconds": int64(0),
			"staleness_status": "unknown", "enforcement": "blocked", "enforcement_reason": reason,
			"orphaned": false, "offboard_state": offboard,
		})
		return err
	}); err != nil {
		h.t.Fatalf("block identity %s: %v", ref, err)
	}
}

// A block on an identity stops the agents bound to it until who administers identities decides
// otherwise. Editing the agent (agent:write) must not lift it, whatever the update sends or
// leaves out, as the governance unbind route does not let an editor lift it either.
func TestEditingAnAgentDoesNotFreeItFromABlockedIdentity(t *testing.T) {
	for _, state := range blockedIdentities {
		t.Run(state.name, func(t *testing.T) {
			h := newHarness(t)
			super := h.adminLogin()
			tenant := h.createOrg(super, "larkspur")
			hdr := tenantHdr(tenant)
			_, editor := h.roleUser(super, tenant, "editor@larkspur.example", auth.RoleEditor)
			_, admin := h.roleUser(super, tenant, "admin@larkspur.example", auth.RoleAdmin)
			h.seedIdentity(tenant, "nhi:deploy", "vault_entity", "vault", "nhi", false)
			h.seedIdentity(tenant, "nhi:healthy", "vault_entity", "vault", "nhi", false)
			agent := h.createAgent(tenant, "deploy bot", "agent-deploy")
			h.resetAgent(tenant, agent.ID, "agent-deploy", h.identityID(tenant, "nhi:deploy"))
			h.blockIdentity(tenant, "nhi:deploy", state.offboard, state.reason)
			path := "/v1/agents/" + agent.ID.String()

			blocked := func() bool {
				t.Helper()
				b, _, err := h.gov.NHIEnforcementForAgentRef(context.Background(), tenant, "agent-deploy")
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			if !blocked() {
				t.Fatal("fixture: the agent of a blocked identity is not blocked")
			}
			if r := h.do("DELETE", govPath+"/agents/"+agent.ID.String()+"/identity", editor, nil, hdr); r.code != http.StatusForbidden {
				t.Fatalf("an editor's unbind = %d %s, want 403", r.code, r.raw)
			}

			for _, edit := range []struct {
				name string
				body map[string]any
				want int
			}{
				{"leaves out the identity", map[string]any{"name": "bot", "kind": "claude-code", "external_id": "agent-deploy"}, http.StatusOK},
				{"leaves out the identity and the external id", map[string]any{"name": "bot", "kind": "claude-code"}, http.StatusOK},
				{"removes the identity", map[string]any{"name": "bot", "kind": "claude-code", "external_id": "agent-deploy", "identity_id": ""}, http.StatusForbidden},
				{"names another identity", map[string]any{"name": "bot", "kind": "claude-code", "external_id": "agent-deploy", "identity_id": h.identityID(tenant, "nhi:healthy").String()}, http.StatusForbidden},
				{"names another external id", map[string]any{"name": "bot", "kind": "claude-code", "external_id": "agent-other"}, http.StatusForbidden},
			} {
				// Each edit starts from the blocked agent, so that one that frees it hides no other.
				h.resetAgent(tenant, agent.ID, "agent-deploy", h.identityID(tenant, "nhi:deploy"))
				r := h.do("PATCH", path, editor, edit.body, hdr)
				if r.code != edit.want {
					t.Errorf("an editor's update that %s = %d %s, want %d", edit.name, r.code, r.raw, edit.want)
				}
				if got := h.getAgent(tenant, agent.ID); got.IdentityID != h.identityID(tenant, "nhi:deploy") {
					t.Errorf("an editor's update that %s left the agent bound to %q", edit.name, got.IdentityID)
				}
				if !blocked() {
					t.Errorf("an editor's update that %s freed the agent", edit.name)
				}
			}

			// An administrator's rename keeps the block; an administrator removes the binding on purpose.
			h.resetAgent(tenant, agent.ID, "agent-deploy", h.identityID(tenant, "nhi:deploy"))
			if r := h.do("PATCH", path, admin, map[string]any{"name": "bot", "kind": "claude-code"}, hdr); r.code != http.StatusOK || !blocked() {
				t.Errorf("an administrator's rename = %d %s, blocked = %v, want 200 and still blocked", r.code, r.raw, blocked())
			}
			if r := h.do("PATCH", path, admin, map[string]any{"name": "bot", "kind": "claude-code", "identity_id": ""}, hdr); r.code != http.StatusOK || blocked() {
				t.Errorf("an administrator's unbind = %d %s, blocked = %v, want 200 and free", r.code, r.raw, blocked())
			}
		})
	}
}

func (h *harness) resetAgent(tenant model.TenantID, id model.ID, externalID string, identity model.ID) {
	h.t.Helper()
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		a, err := sc.Agents().Get(ctx, id)
		if err != nil {
			return err
		}
		a.ExternalID, a.IdentityID = externalID, identity
		_, err = sc.Agents().Update(ctx, a)
		return err
	}); err != nil {
		h.t.Fatalf("reset agent: %v", err)
	}
}
