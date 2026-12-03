// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ⛔ WHAT DEFECT THIS BATTERY PINS. `groupRoster` asked for `Limit: 1000` all at once and tied the
// `Page` to `_`, and the FOUR group operations shared that trimmed list. Above a thousand
// members that produced four different failures, and the worst was not a read one:
//
//	· add    — idempotency searched inside the cut ⇒ DUPLICATE if the member fell outside
//	· remove — same ⇒ 404 on a member that DOES exist
//	· list   — `has_more:false` on a cut list: the console could not refute it
//	· delete — deleted what it saw and left the rest ORPHANED: silent corruption
//
// That is why the cases seed ABOVE the cut: below it, the defective code passes.
const rosterCut = 1000

// sembrarMiembros inserts n membership rows directly into the store.
//
// Directly and not via HTTP: a thousand adds through the API would take minutes and would test the add, not the
// cut. What is needed here is a LARGE group, and the honest way to build one is the store.
func sembrarMiembros(t *testing.T, h *harness, tenant model.TenantID, groupID model.ID, n int) []model.ID {
	t.Helper()
	agentes := make([]model.ID, 0, n)
	err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		for i := 0; i < n; i++ {
			// ⛔ THE AGENT IS REALLY CREATED. The first version seeded memberships with synthetic
			//    ids, and the add answered 404 because the handler validates that the agent exists
			//    -- correctly. A fixture that does not build the world the subject demands measures
			//    something else: there it would have failed for the wrong reason.
			ag, err := sc.Agents().Create(context.Background(), model.Agent{
				ExternalID: "seed-" + model.NewID().String(),
				Name:       "seed",
			})
			if err != nil {
				return err
			}
			if _, err := sc.AgentGroupMembers().Create(context.Background(), model.AgentGroupMember{
				GroupID: groupID, AgentID: ag.ID,
			}); err != nil {
				return err
			}
			agentes = append(agentes, ag.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("sembrando %d miembros: %v", n, err)
	}
	return agentes
}

func grupoConMiembros(t *testing.T, h *harness, n int) (string, model.TenantID, string, []model.ID) {
	t.Helper()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	// Creating an agent group is Business: the group is stored as one would be.
	groupID := seedAgentGroup(t, h, tenant, "big", "big", "")
	agentes := sembrarMiembros(t, h, tenant, model.ID(groupID), n)
	return admin, tenant, groupID, agentes
}

// TestGroupRosterListDeclaresItsPage pins that the listing paginates and SAYS so.
func TestGroupRosterListDeclaresItsPage(t *testing.T) {
	h := newHarness(t)
	admin, tenant, groupID, _ := grupoConMiembros(t, h, 3)

	// NON-triggering direction first: without a cut, `has_more` is false. Without this half, a
	// handler that returned a fixed `true` would satisfy the other case on its own.
	r := h.do("GET", "/v1/agent-groups/"+groupID+"/members", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("list = %d %s", r.code, r.raw)
	}
	if got := r.body["has_more"]; got != false {
		t.Errorf("a complete list says has_more = %v, want false", got)
	}

	// And with a requested page smaller than the group, it DECLARES it.
	r = h.do("GET", "/v1/agent-groups/"+groupID+"/members?limit=2", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("list?limit=2 = %d %s", r.code, r.raw)
	}
	if got := r.body["has_more"]; got != true {
		t.Errorf("a trimmed list says has_more = %v, want true", got)
	}
	filasDevueltas, _ := r.body["items"].([]any)
	if n := len(filasDevueltas); n != 2 {
		t.Errorf("returned %d rows with limit=2", n)
	}
}

// TestGroupMemberOpsBeyondTheCut is the one the old helper could not pass. Adding a
// member is Business: its idempotence past the cut is TestGroupMemberAddBeyondTheCut,
// in the licensed build.
func TestGroupMemberOpsBeyondTheCut(t *testing.T) {
	h := newHarness(t)
	admin, tenant, groupID, agentes := grupoConMiembros(t, h, rosterCut+5)
	// The last seeded one is BEYOND the cut of a thousand that the old helper used.
	lejano := agentes[len(agentes)-1].String()

	// REMOVE of the far member: it exists, so it cannot be 404.
	r := h.do("DELETE", "/v1/agent-groups/"+groupID+"/members/"+lejano, admin, nil, tenantHdr(tenant))
	if r.code != http.StatusNoContent {
		t.Fatalf("baja de un miembro real = %d (want 204) %s", r.code, r.raw)
	}
}

// TestDeleteGroupLeavesNoOrphanRows is the worst of the four: silent corruption.
func TestDeleteGroupLeavesNoOrphanRows(t *testing.T) {
	h := newHarness(t)
	admin, tenant, groupID, _ := grupoConMiembros(t, h, rosterCut+5)

	if r := h.do("DELETE", "/v1/agent-groups/"+groupID, admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		t.Fatalf("delete group = %d %s", r.code, r.raw)
	}

	// The verdict is taken in the STORE, not in the status code: a partial delete also
	// answers 204. What tells one from the other is the rows that remain.
	quedan := 0
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		rows, _, err := sc.AgentGroupMembers().List(context.Background(), model.Query{
			Filters: []model.Filter{{Column: "group_id", Op: model.OpEq, Value: groupID}},
			Limit:   rosterCut + 100,
		})
		quedan = len(rows)
		return err
	}); err != nil {
		t.Fatalf("counting orphans: %v", err)
	}
	if quedan != 0 {
		t.Errorf("%d rows were left pointing at a deleted group (orphans)", quedan)
	}
}
