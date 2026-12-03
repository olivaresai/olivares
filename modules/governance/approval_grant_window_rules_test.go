// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// With two approvers the earliest end wins, whoever chose it: a later, longer choice never
// lengthens the grant, and a later, shorter one shortens it.
func TestApprovalGrantWindowEarliestEndWinsAcrossApprovers(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second time.Duration
		want          time.Duration // from the first decision
	}{
		{"the first approver's end", 2 * time.Hour, 4 * time.Hour, 2 * time.Hour},
		{"the second approver's end", 8 * time.Hour, 2 * time.Hour, 3 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, tenant, admin, editor := grantWindowFixture(t, license.EditionBusiness)
			_, second := h.roleUser(admin, tenant, "second@x.io", "admin")
			id := h.openDeploy(t, editor, tenant, map[string]any{"required_approvals": 2})

			r := h.approveFor(admin, tenant, id, map[string]any{"decision": "approve", "expires_in_seconds": int64(tc.first / time.Second)})
			if r.code != http.StatusOK || r.body["status"] != "pending" {
				t.Fatalf("first approval = %d %s, want pending", r.code, r.raw)
			}
			h.clk.advance(time.Hour)
			r = h.approveFor(second, tenant, id, map[string]any{"decision": "approve", "expires_in_seconds": int64(tc.second / time.Second)})
			if r.code != http.StatusOK || r.body["status"] != "approved" {
				t.Fatalf("second approval = %d %s, want approved", r.code, r.raw)
			}
			if want := model.NewTimestamp(baseTime.Add(tc.want)).String(); r.body["grant_expires_at"] != want {
				t.Fatalf("grant_expires_at = %v, want %s", r.body["grant_expires_at"], want)
			}
		})
	}
}

// The end an approval was given is in the ledger, on the decision event that set it.
func TestApprovalGrantWindowIsAudited(t *testing.T) {
	h, tenant, admin, editor := grantWindowFixture(t, license.EditionBusiness)
	id := h.openDeploy(t, editor, tenant, nil)
	if r := h.approveFor(admin, tenant, id, map[string]any{"decision": "approve", "expires_in_seconds": 4 * 3600}); r.code != http.StatusOK {
		t.Fatalf("approve = %d %s", r.code, r.raw)
	}
	want := model.NewTimestamp(baseTime.Add(4 * time.Hour)).String()
	found := false
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit store has no canonical walker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, canonical string, _ []byte) error {
			if e.Action != "governance.approval.decision" || e.TargetID.String() != id {
				return nil
			}
			if err := json.Unmarshal([]byte(canonical), &e.Meta); err != nil {
				return err
			}
			found = true
			if e.Meta["grant_expires_at"] != want {
				t.Errorf("decision audit grant_expires_at = %v, want %s (meta %v)", e.Meta["grant_expires_at"], want, e.Meta)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("no governance.approval.decision event for the approval")
	}
}

// A session allowance approved for an hour stops answering for the session at that hour.
func TestSessionAllowanceEndsWithTheChosenWindow(t *testing.T) {
	h, tenant, admin, _ := grantWindowFixture(t, license.EditionBusiness)
	p := cancellationSession(t, h, tenant, admin, "allowance-window")
	service := h.gov.EngineApprovals()
	request := governance.ApprovalRequest{Action: "claude.tool.use", SubjectKind: "claude.tool", SubjectRef: "call-one", SessionRef: p.SessionIdentity, SessionScopeAllowed: true, SessionAllowanceKey: "pwd", Review: &governance.ApprovalReview{Tool: "Bash", Text: "pwd"}}
	type allowances interface {
		ReuseSessionAllowance(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest, string) (string, error)
	}
	reuse, ok := any(service).(allowances)
	if !ok {
		t.Fatal("engine cannot reuse a session-scoped decision")
	}
	approval, err := service.Request(t.Context(), tenant, p, request)
	if err != nil {
		t.Fatal(err)
	}
	if r := h.approveFor(admin, tenant, approval.ID, map[string]any{"decision": "approve", "scope": "session", "expires_in_seconds": 3600}); r.code != http.StatusOK {
		t.Fatalf("session decision for an hour = %d %s", r.code, r.raw)
	}
	h.clk.advance(time.Hour - time.Second)
	if ref, err := reuse.ReuseSessionAllowance(t.Context(), tenant, p, request, "call-two"); err != nil || ref != approval.ID {
		t.Fatalf("a second before the end = %q %v, want the allowance", ref, err)
	}
	h.clk.advance(time.Second)
	if ref, err := reuse.ReuseSessionAllowance(t.Context(), tenant, p, request, "call-three"); err != nil || ref != "" {
		t.Fatalf("at the end = %q %v, want no allowance", ref, err)
	}
}
