// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestAuditListNamesDecisionAndRule: each ledger read names, beside an event, the
// decision and the rule its stored metadata records ("decision"; "rule_name", else
// "rule"), and nothing else of that metadata. Another tenant's metadata never reaches
// the list.
func TestAuditListNamesDecisionAndRule(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	other := h.createOrg(admin, "globex")
	ctx := context.Background()
	appendIn := func(tn model.TenantID, action string, meta map[string]any) int64 {
		t.Helper()
		var seq int64
		if err := h.st.Mutate(ctx, tn, func(sc store.Scope) error {
			ev, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "user:marc", ActorKind: "user", Action: action, Meta: meta})
			seq = ev.Seq
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	denied := appendIn(tenant, "governance.guardian.fire", map[string]any{"rule": "r-17", "rule_name": "No shell in production", "mode": "block", "reason": "secret detail"})
	decided := appendIn(tenant, "governance.approval.decide", map[string]any{"decision": "approve", "status": "approved"})
	plain := appendIn(tenant, "agent.create", map[string]any{"name": "a"})
	appendIn(other, "governance.approval.decide", map[string]any{"decision": "reject", "rule": "globex-rule"})

	want := map[int64][2]string{
		denied:  {"", "No shell in production"},
		decided: {"approve", ""},
		plain:   {"", ""},
	}
	for _, path := range []string{"/v1/audit?from=1&limit=100", "/v1/audit?order=desc&limit=100", "/v1/audit/recent?limit=50"} {
		r := h.do("GET", path, admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, r.code, r.raw)
		}
		items, _ := r.body["items"].([]any)
		found := 0
		for _, it := range items {
			ev := it.(map[string]any)
			seq := int64(ev["seq"].(float64))
			for _, leaked := range []string{"reason", "mode", "status", "meta"} {
				if _, ok := ev[leaked]; ok {
					t.Fatalf("%s: event %d carries %q, which the list must not name", path, seq, leaked)
				}
			}
			if ev["decision"] == "reject" || ev["rule"] == "globex-rule" {
				t.Fatalf("%s: another tenant's metadata reached this list: %v", path, ev)
			}
			w, ok := want[seq]
			if !ok {
				continue
			}
			found++
			gotDecision, _ := ev["decision"].(string)
			gotRule, _ := ev["rule"].(string)
			if gotDecision != w[0] || gotRule != w[1] {
				t.Fatalf("%s: event %d decision %q rule %q, want %q %q", path, seq, gotDecision, gotRule, w[0], w[1])
			}
		}
		if found != len(want) {
			t.Fatalf("%s listed %d of the %d events: %s", path, found, len(want), r.raw)
		}
	}
}
