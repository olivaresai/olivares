// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// useApprovers counts who may approve as the engine does.
func (h *harness) useApprovers() {
	approvers := auth.Approvers{
		Authenticator: h.authr,
		Authorizer:    auth.NewAuthorizer(h.gov.RequestEvaluator(), auth.WithScopedGrants(h.gov.ScopedGrants())),
		Permission:    governance.PermissionApprove,
	}
	h.gov.UseApprovalCapacity(approvers.Count)
	h.gov.UseOtherApprovers(approvers.Besides)
}

// A critical action takes two people. In an organization of two administrators they are the one
// who asks and the one who approves: a second approval could only come from a third person, and
// the request would wait for good.
func TestTwoAdministratorsCarryOutACriticalActionTogether(t *testing.T) {
	for _, action := range []string{"security.enforcement.enable", "nhi.rotate", "nhi.offboard.finalize"} {
		t.Run(action, func(t *testing.T) {
			h := newHarness(t)
			h.useApprovers()
			asking := h.adminLogin()
			tenant := h.createOrg(asking, "acme")
			_, other := h.roleUser(asking, tenant, "other@x.io", "admin")

			r := h.createApproval(asking, tenant, map[string]any{"action": action, "subject_kind": "subject", "subject_ref": "s-1"})
			if r.code != http.StatusCreated || r.body["risk_tier"] != "critical" || r.body["required_approvals"] != float64(1) {
				t.Fatalf("create = %d %s, want a critical request that waits for the one other administrator", r.code, r.raw)
			}
			id := r.body["id"].(string)
			if d := h.decide(asking, tenant, id, "approve"); d.code != http.StatusForbidden {
				t.Fatalf("the person who asks approved their own request: %d %s", d.code, d.raw)
			}
			if d := h.decide(other, tenant, id, "approve"); d.code != http.StatusOK || d.body["status"] != "approved" || d.body["required_approvals"] != float64(1) {
				t.Fatalf("the other administrator's approval = %d %s, want approved", d.code, d.raw)
			}
			// What was approved stays approved when it is read and when it is spent.
			if got := h.do("GET", govPath+"/approvals/"+id, asking, nil, tenantHdr(tenant)); got.code != http.StatusOK || got.body["status"] != "approved" {
				t.Fatalf("read back = %d %s, want approved", got.code, got.raw)
			}
			if spent, err := h.gov.EngineApprovals().Consume(t.Context(), tenant, id, "act-1", ""); err != nil || !spent.Granted {
				t.Fatalf("spend = %+v %v, want the grant", spent, err)
			}
		})
	}
}

// An organization with more administrators keeps two approvals besides the person who asks.
// When one of them leaves while the request waits, the one who stays can still decide it.
func TestARequestIsDecidedByTheAdministratorsWhoStay(t *testing.T) {
	h := newHarness(t)
	others := int64(2)
	h.gov.UseOtherApprovers(func(context.Context, model.TenantID, model.ID) (int64, error) { return others, nil })
	asking := h.adminLogin()
	tenant := h.createOrg(asking, "acme")
	_, second := h.roleUser(asking, tenant, "second@x.io", "admin")
	_, third := h.roleUser(asking, tenant, "third@x.io", "admin")
	open := func(ref string) string {
		t.Helper()
		r := h.createApproval(asking, tenant, map[string]any{"action": "nhi.rotate", "subject_kind": "nhi", "subject_ref": ref})
		if r.code != http.StatusCreated || r.body["required_approvals"] != float64(2) {
			t.Fatalf("create = %d %s, want two approvals", r.code, r.raw)
		}
		return r.body["id"].(string)
	}

	both := open("both")
	if d := h.decide(second, tenant, both, "approve"); d.code != http.StatusOK || d.body["status"] != "pending" {
		t.Fatalf("one of two administrators = %d %s, want it still pending", d.code, d.raw)
	}
	if d := h.decide(third, tenant, both, "approve"); d.code != http.StatusOK || d.body["status"] != "approved" {
		t.Fatalf("both administrators = %d %s, want approved", d.code, d.raw)
	}

	left := open("left")
	others = 1
	if d := h.decide(second, tenant, left, "approve"); d.code != http.StatusOK || d.body["status"] != "approved" {
		t.Fatalf("the administrator who stays = %d %s, want approved", d.code, d.raw)
	}
}

// A custom role gives the right to approve to people who administer nothing. They count as much as
// the administrators: with one administrator and three of them, a critical action keeps its two
// approvals, and so does a session launch whose policy asks two.
func TestThePeopleWhoMayApproveCountWithoutBeingAdministrators(t *testing.T) {
	h := newHarness(t)
	h.useApprovers()
	asking := h.adminLogin()
	tenant := h.createOrg(asking, "acme")
	var grants []model.Record
	var approvers []string
	for _, email := range []string{"first@x.io", "second@x.io", "third@x.io"} {
		id, token := h.roleUser(asking, tenant, email, "viewer")
		approvers = append(approvers, token)
		grants = append(grants, model.Record{
			"subject_kind": "user", "subject_ref": id, "grant_role": "approver", "role_custom": true,
			"scope_tree": "tenant", "scope_ref": "", "scope_class": "", "created_by": "test", "note": "",
		})
	}
	if err := governance.SeedStoredAuthorizationForTest(t.Context(), h.st, tenant, map[model.Kind][]model.Record{
		"governance.custom_role":  {{"name": "approver", "permissions": `["governance:approval:read","governance:approval:admin"]`, "created_by": "test"}},
		"governance.scoped_grant": grants,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.gov.ReloadActivePDP(t.Context(), tenant); err != nil {
		t.Fatal(err)
	}
	h.createApprovalPolicy(asking, tenant, "launches", map[string]any{"required_approvals": 2, "match": map[string]any{"action": "sessions.run.launch"}})

	for _, action := range []string{"security.enforcement.enable", "nhi.rotate", "nhi.offboard.finalize", "sessions.run.launch"} {
		r := h.createApproval(asking, tenant, map[string]any{"action": action, "subject_kind": "subject", "subject_ref": "s-1"})
		if r.code != http.StatusCreated || r.body["required_approvals"] != float64(2) {
			t.Errorf("%s = %d %s, want two approvals", action, r.code, r.raw)
			continue
		}
		for i, want := range []string{"pending", "approved"} {
			if d := h.decide(approvers[i], tenant, r.body["id"].(string), "approve"); d.code != http.StatusOK || d.body["status"] != want {
				t.Errorf("%s: approval %d of 2 = %d %s, want %s", action, i+1, d.code, d.raw, want)
			}
		}
	}
}

// A rule that refuses the third administrator leaves one person to approve. A rule that fails for
// them is no such answer, so the request keeps its two approvals: with one it would have gone
// through although nobody decided that the third administrator may not approve.
// The rule that fails reads a field that only some requests carry: one with a name that no request
// has is not published in Olivares AI Business.
func TestARuleThatFailsForAnApproverKeepsTheApprovals(t *testing.T) {
	for name, tc := range map[string]struct {
		when   string
		want   float64
		status string
	}{
		"a rule refuses them":   {"", 1, "approved"},
		"a rule fails for them": {` when { resource.run_ref == "x" }`, 2, "pending"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.useApprovers()
			asking := h.adminLogin()
			tenant := h.createOrg(asking, "acme")
			_, second := h.roleUser(asking, tenant, "second@x.io", "admin")
			third, _ := h.roleUser(asking, tenant, "third@x.io", "admin")
			h.publishGrant(asking, tenant, `forbid(principal in User::"`+third+`", action == Action::"governance:approval:admin", resource)`+tc.when+`;`)

			r := h.createApproval(asking, tenant, map[string]any{"action": "nhi.rotate", "subject_kind": "nhi", "subject_ref": "s-1"})
			if r.code != http.StatusCreated || r.body["required_approvals"] != tc.want {
				t.Fatalf("create = %d %s, want %v approvals", r.code, r.raw, tc.want)
			}
			if d := h.decide(second, tenant, r.body["id"].(string), "approve"); d.code != http.StatusOK || d.body["status"] != tc.status {
				t.Fatalf("the second administrator's approval = %d %s, want %s", d.code, d.raw, tc.status)
			}
		})
	}
}

// Nothing else waits for fewer than two approvals, however few administrators there are: another
// critical action, one an approval policy covers, and one of an engine that counts nobody.
func TestTheFloorOfTwoApprovalsHoldsEverywhereElse(t *testing.T) {
	h := newHarness(t)
	h.gov.UseOtherApprovers(func(context.Context, model.TenantID, model.ID) (int64, error) { return 1, nil })
	asking := h.adminLogin()
	tenant := h.createOrg(asking, "acme")
	h.createApprovalPolicy(asking, tenant, "rotations", map[string]any{"required_approvals": 1, "match": map[string]any{"action": "nhi.rotate"}})
	for _, action := range []string{
		"nhi.rotate", // covered by the policy above
		"security.killswitch.reenable", "audit.ledger.recover", "compliance.hold.release", "compliance.content.erase",
		"secrets.provider.rotate", "keys.custody.transfer", "deploy.apply", "data.store.delete",
	} {
		r := h.createApproval(asking, tenant, map[string]any{"action": action, "subject_kind": "subject", "subject_ref": "s-1"})
		if r.code != http.StatusCreated || r.body["required_approvals"] != float64(2) {
			t.Errorf("%s = %d %s, want two approvals", action, r.code, r.raw)
		}
	}

	uncounted := newHarness(t)
	admin := uncounted.adminLogin()
	org := uncounted.createOrg(admin, "acme")
	if r := uncounted.createApproval(admin, org, map[string]any{"action": "nhi.rotate", "subject_kind": "nhi", "subject_ref": "s-1"}); r.body["required_approvals"] != float64(2) {
		t.Errorf("administrators not counted: create = %d %s, want two approvals", r.code, r.raw)
	}
}

// A decision whose administrators cannot be counted is refused before it is recorded, so the
// same person can decide once they can.
func TestADecisionIsNotRecordedWhileTheAdministratorsCannotBeCounted(t *testing.T) {
	h := newHarness(t)
	var countErr error
	h.gov.UseOtherApprovers(func(context.Context, model.TenantID, model.ID) (int64, error) { return 1, countErr })
	asking := h.adminLogin()
	tenant := h.createOrg(asking, "acme")
	_, other := h.roleUser(asking, tenant, "other@x.io", "admin")
	r := h.createApproval(asking, tenant, map[string]any{"action": "nhi.offboard.finalize", "subject_kind": "nhi", "subject_ref": "s-1"})
	if r.code != http.StatusCreated {
		t.Fatalf("create = %d %s", r.code, r.raw)
	}
	id := r.body["id"].(string)
	countErr = errors.New("accounts unreadable")
	if d := h.decide(other, tenant, id, "approve"); d.code < http.StatusInternalServerError {
		t.Fatalf("a decision that cannot be counted = %d %s, want a server error", d.code, d.raw)
	}
	countErr = nil
	if d := h.decide(other, tenant, id, "approve"); d.code != http.StatusOK || d.body["status"] != "approved" {
		t.Fatalf("the same decision afterwards = %d %s, want approved", d.code, d.raw)
	}
}
