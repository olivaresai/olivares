// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"testing"
)

// The reviewer's test of, adopted. A step-up refusal the gate reaches from memory is
// a decision that was made. It is kept and it is the request's answer, whatever an earlier
// decision of the same request was left as: the entity door asks the disclosure question
// first (core/api/server.go), then admit asks the assurance floor.
func TestStepUpRefusalReachedAfterAnUndecidedDecisionIsKept(t *testing.T) {
	admin := newPrincipal(KindUser, "user-1", "cred-1", true, "Root", nil, nil)
	for _, tc := range []struct {
		name string
		left bool
		// disclosures is how many records the earlier question leaves: its fail-closed
		// denial when the caller stayed, nothing when the caller went away during it.
		disclosures int
	}{{"the caller stayed", false, 1}, {"the caller went away during the earlier decision", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			own, leave := context.WithCancel(context.Background())
			defer leave()
			if tc.left {
				leave()
			}
			var kept []AuthorizationRecord
			ctx := WithAuthorizationRecording(WithRequest(own), func(r AuthorizationRecord) { kept = append(kept, r) })
			az := NewAuthorizer(erroring{})

			if dec := az.AuthorizeDisclosure(ctx, Request{Principal: admin, Permission: "agent:read", Tenant: "tenant-1"}); dec.Allow {
				t.Fatal("a disclosure evaluation that failed allowed the request")
			}
			if got := DecisionAbandoned(ctx); got != tc.left {
				t.Fatalf("after the earlier decision DecisionAbandoned = %v, want %v", got, tc.left)
			}
			if len(kept) != tc.disclosures {
				t.Fatalf("the earlier decision left %d records, want %d", len(kept), tc.disclosures)
			}

			// The route's floor is a human session; this principal's assurance is below it.
			// Nothing is read: the refusal is reached from memory.
			req := Request{Principal: admin, Permission: "agent:write", Tenant: "tenant-1", Route: RouteMetadata{MinimumAAL: AAL1}}
			if !req.Route.RequiresStepUp(ctx, admin) {
				t.Fatal("the floor did not refuse a principal below it")
			}
			az.RecordStepUpRefusal(ctx, req)

			if got := len(kept) - tc.disclosures; got != 1 {
				t.Errorf("the step-up refusal left %d records, want 1", got)
			}
			if DecisionAbandoned(ctx) {
				t.Error("the request still stands abandoned after a step-up refusal the gate reached: its 403 would be answered 408")
			}
		})
	}
}
