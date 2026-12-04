// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

// TestApprovalsDecidedSinceNewestFirstWithDecider: GET /approvals?decided_since=<time>
// lists the requests of this organization decided at or after that time, newest first,
// and names who decided each. A request still waiting and another organization's
// decision are not in it.
func TestApprovalsDecidedSinceNewestFirstWithDecider(t *testing.T) {
	h := newHarness(t)
	h.useApprovalAuthority()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	other := h.createOrg(admin, "globex")
	bossID, boss := h.roleUser(admin, tenant, "boss@acme.io", "admin")
	danaID, dana := h.roleUser(admin, tenant, "dana@acme.io", "admin")
	_, editor := h.roleUser(admin, tenant, "ed@acme.io", "editor")
	_, outsider := h.roleUser(admin, other, "olga@globex.io", "editor")

	since := h.clk.Now().String()
	first := h.createApproval(editor, tenant, map[string]any{"action": "deploy", "subject_ref": "first"}).body["id"].(string)
	second := h.createApproval(editor, tenant, map[string]any{"action": "deploy", "subject_ref": "second"}).body["id"].(string)
	waiting := h.createApproval(editor, tenant, map[string]any{"action": "deploy", "subject_ref": "waiting"}).body["id"].(string)
	foreign := h.createApproval(outsider, other, map[string]any{"action": "deploy"}).body["id"].(string)

	if r := h.decide(boss, tenant, first, "approve"); r.code != http.StatusOK {
		t.Fatalf("approve first = %d %s", r.code, r.raw)
	}
	h.clk.advance(time.Minute)
	between := h.clk.Now().String()
	h.clk.advance(time.Minute)
	if r := h.decide(dana, tenant, second, "reject"); r.code != http.StatusOK {
		t.Fatalf("reject second = %d %s", r.code, r.raw)
	}
	if r := h.decide(admin, other, foreign, "approve"); r.code != http.StatusOK {
		t.Fatalf("approve foreign = %d %s", r.code, r.raw)
	}

	list := func(token, from string) []map[string]any {
		t.Helper()
		r := h.do("GET", govPath+"/approvals?decided_since="+url.QueryEscape(from), token, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("decided_since=%s = %d %s", from, r.code, r.raw)
		}
		raw, _ := r.body["items"].([]any)
		out := make([]map[string]any, 0, len(raw))
		for _, it := range raw {
			out = append(out, it.(map[string]any))
		}
		return out
	}

	got := list(boss, since)
	if len(got) != 2 || got[0]["id"] != second || got[1]["id"] != first {
		t.Fatalf("decided since the start = %v, want [second first] newest first (no %s, no %s)", approvalIDs(got), waiting, foreign)
	}
	for _, tc := range []struct {
		item           map[string]any
		user, decision string
	}{{got[0], danaID, "reject"}, {got[1], bossID, "approve"}} {
		by, _ := tc.item["decided_by"].([]any)
		if len(by) != 1 {
			t.Fatalf("%v decided_by = %v, want one person", tc.item["id"], tc.item["decided_by"])
		}
		person := by[0].(map[string]any)
		if person["user_id"] != tc.user || person["decision"] != tc.decision {
			t.Fatalf("%v decided_by = %v, want %s %s", tc.item["id"], person, tc.user, tc.decision)
		}
	}

	if got := list(boss, between); len(got) != 1 || got[0]["id"] != second {
		t.Fatalf("decided since the minute between = %v, want [second]", approvalIDs(got))
	}

	for _, query := range []string{"decided_since=yesterday", "decided_since=" + url.QueryEscape(since) + "&status=approved"} {
		if r := h.do("GET", govPath+"/approvals?"+query, boss, nil, tenantHdr(tenant)); r.code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", query, r.code, r.raw)
		}
	}
}

func approvalIDs(items []map[string]any) []any {
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, it["id"])
	}
	return out
}
