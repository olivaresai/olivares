// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// sharedRefWorld is an organization with an editor, a healthy identity and one that is stopped.
type sharedRefWorld struct {
	*harness
	tenant           model.TenantID
	editor, admin    string
	stopped, healthy model.ID
	reason           string
}

func newSharedRefWorld(t *testing.T, offboard, reason string) *sharedRefWorld {
	t.Helper()
	h := newHarness(t)
	super := h.adminLogin()
	w := &sharedRefWorld{harness: h, tenant: h.createOrg(super, "larkspur"), reason: reason}
	_, w.editor = h.roleUser(super, w.tenant, "editor@larkspur.example", auth.RoleEditor)
	_, w.admin = h.roleUser(super, w.tenant, "admin@larkspur.example", auth.RoleAdmin)
	h.seedIdentity(w.tenant, "nhi:deploy", "vault_entity", "vault", "nhi", false)
	h.seedIdentity(w.tenant, "nhi:healthy", "vault_entity", "vault", "nhi", false)
	w.stopped, w.healthy = h.identityID(w.tenant, "nhi:deploy"), h.identityID(w.tenant, "nhi:healthy")
	h.blockIdentity(w.tenant, "nhi:deploy", offboard, reason)
	return w
}

func (w *sharedRefWorld) write(fn func(context.Context, store.Scope) error) {
	w.t.Helper()
	ctx := context.Background()
	if err := w.st.Mutate(ctx, w.tenant, func(sc store.Scope) error { return fn(ctx, sc) }); err != nil {
		w.t.Fatal(err)
	}
}

func (w *sharedRefWorld) agent(ref string, identity model.ID) model.ID {
	w.t.Helper()
	var id model.ID
	w.write(func(ctx context.Context, sc store.Scope) error {
		a, err := sc.Agents().Create(ctx, model.Agent{Name: ref, Kind: "claude-code", ExternalID: ref, Status: model.StatusActive, IdentityID: identity})
		id = a.ID
		return err
	})
	return id
}

func (w *sharedRefWorld) want(when string, blocked bool) {
	w.t.Helper()
	got, why, err := w.gov.NHIEnforcementForAgentRef(context.Background(), w.tenant, "agent-deploy")
	if err != nil {
		w.t.Fatal(err)
	}
	if got != blocked || (blocked && why != w.reason) {
		w.t.Errorf("%s: blocked = %v (%q), want %v", when, got, why, blocked)
	}
}

// An agent's external id is not unique. The block on the identity of an agent holds for the
// name it runs under, whatever other agents have the same name and whichever came first. The
// API gives an external id to one agent only; the store may hold older duplicates.
func TestABlockHoldsForAnExternalIDThatSeveralAgentsHave(t *testing.T) {
	for _, state := range blockedIdentities {
		t.Run(state.name, func(t *testing.T) {
			w := newSharedRefWorld(t, state.offboard, state.reason)
			older := w.agent("agent-older", "")
			w.agent("agent-deploy", w.healthy)
			w.want("only an agent of a healthy identity has the name", false)
			w.agent("agent-deploy", w.stopped)
			w.want("a newer agent of the stopped identity has the name too", true)

			r := w.do("PATCH", "/v1/agents/"+older.String(), w.editor,
				map[string]any{"name": "older", "kind": "claude-code", "external_id": "agent-deploy"}, tenantHdr(w.tenant))
			if r.code != http.StatusConflict {
				t.Errorf("an editor gives an agent the external id of another = %d %s, want 409", r.code, r.raw)
			}
			w.want("an editor tried to give the name to an older agent with no identity", true)
			w.resetAgent(w.tenant, older, "agent-deploy", "")
			w.want("an older agent with no identity has the name", true)
		})
	}
}

// The agents that have the name are read to the last page.
func TestABlockHoldsBehindAPageOfAgentsWithTheSameExternalID(t *testing.T) {
	w := newSharedRefWorld(t, "none", "external credential revocation (CAEP)")
	w.write(func(ctx context.Context, sc store.Scope) error {
		for i := range 1001 {
			if _, err := sc.Agents().Create(ctx, model.Agent{Name: fmt.Sprintf("copy %d", i), Kind: "claude-code",
				ExternalID: "agent-deploy", Status: model.StatusActive, IdentityID: w.healthy}); err != nil {
				return err
			}
		}
		return nil
	})
	w.want("no agent of the stopped identity has the name", false)
	w.agent("agent-deploy", w.stopped)
	w.want("the last of 1002 agents is of the stopped identity", true)
}

// Deleting an agent also ends the block of its identity for its name, so an editor may not.
func TestDeletingAnAgentDoesNotFreeItsNameFromABlockedIdentity(t *testing.T) {
	for _, state := range blockedIdentities {
		t.Run(state.name, func(t *testing.T) {
			w := newSharedRefWorld(t, state.offboard, state.reason)
			agent := w.agent("agent-deploy", w.stopped)
			if r := w.do("DELETE", "/v1/agents/"+agent.String(), w.editor, nil, tenantHdr(w.tenant)); r.code != http.StatusForbidden {
				t.Errorf("an editor's delete = %d %s, want 403", r.code, r.raw)
			}
			w.want("after an editor's delete", true)
			if r := w.do("DELETE", "/v1/agents/"+agent.String(), w.admin, nil, tenantHdr(w.tenant)); r.code != http.StatusNoContent {
				t.Errorf("an administrator's delete = %d %s, want 204", r.code, r.raw)
			}
			w.want("after an administrator's delete", false)
		})
	}
}
