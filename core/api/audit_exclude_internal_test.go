// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// internalForTest restates the engine's supporting records independently of the handler:
// what an open console writes without anyone acting (authorization and policy evidence,
// reads, a session being watched).
func internalForTest(action string) bool {
	return strings.HasSuffix(action, ".record") || strings.HasSuffix(action, ".read") ||
		strings.HasSuffix(action, ".stream.open") || action == "sessions.run.attach"
}

// TestAuditExcludeInternalPagesByPeoplesEntries: a ledger where an open console wrote
// thousands of supporting records around each thing a person did. ?exclude_internal=true
// is applied by the server in its own scan, newest first and in sequence order, so the
// first page holds the people's entries and next_from pages by them: no page of only
// supporting records, no client paging through them.
func TestAuditExcludeInternalPagesByPeoplesEntries(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "audit-internal")

	internal := []string{
		"authorization_decision.record", "policy_artifact.record", "audit.read",
		"sessions.run.attach", "sessions.stream.open", "approvals.read",
	}
	noise := func(n int) []model.AuditDraft {
		out := make([]model.AuditDraft, n)
		for i := range out {
			out[i] = model.AuditDraft{Actor: "user:console", Action: internal[i%len(internal)]}
		}
		return out
	}
	const perEntry = 2500
	appendAuditDrafts(t, h, tenant, noise(perEntry)...)
	first := appendAuditDrafts(t, h, tenant, model.AuditDraft{Actor: "user:emma", Action: "sessions.run.create"})[0]
	appendAuditDrafts(t, h, tenant, noise(perEntry)...)
	// Actions that only look like a supporting record stay: a person's own record.
	lookalike := appendAuditDrafts(t, h, tenant, model.AuditDraft{Actor: "user:emma", Action: "records.create"})[0]
	appendAuditDrafts(t, h, tenant, noise(perEntry)...)
	second := appendAuditDrafts(t, h, tenant, model.AuditDraft{Actor: "user:luka", Action: "sessions.run.stop"})[0]
	appendAuditDrafts(t, h, tenant, noise(perEntry)...)

	// The reference: every entry of the tenant that is not a supporting record, newest
	// first (the org's own creation entries included).
	var want []int64
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			if !internalForTest(ev.Action) {
				want = append([]int64{ev.Seq}, want...)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(want, first.Seq) || !slices.Contains(want, lookalike.Seq) || !slices.Contains(want, second.Seq) {
		t.Fatalf("reference %v misses a person's entry", want)
	}

	// The defect as a reader met it: the newest page of the ledger, unfiltered, holds no
	// entry a person made.
	plain := h.do("GET", "/v1/audit?"+url.Values{"order": {"desc"}, "limit": {"100"}, "action": {""}}.Encode(), admin, nil, tenantHdr(tenant))
	if plain.code != http.StatusOK {
		t.Fatalf("unfiltered newest page = %d %s", plain.code, plain.raw)
	}
	for _, seq := range auditResponseSeqs(t, plain) {
		if seq == first.Seq || seq == lookalike.Seq || seq == second.Seq {
			t.Fatalf("the seed is not the defect's: a person's entry %d is on the unfiltered newest page", seq)
		}
	}

	q := url.Values{"order": {"desc"}, "limit": {"100"}, "exclude_internal": {"true"}}
	page := h.do("GET", "/v1/audit?"+q.Encode(), admin, nil, tenantHdr(tenant))
	if page.code != http.StatusOK {
		t.Fatalf("exclude_internal page = %d %s", page.code, page.raw)
	}
	if got := auditResponseSeqs(t, page); !slices.Equal(got, want) {
		t.Fatalf("exclude_internal newest page = %v, want every person's entry newest first %v", got, want)
	}
	if page.body["has_more"] != false || page.body["scan_complete"] != true {
		t.Fatalf("a page that holds every match says so: %#v", page.body)
	}

	// Paged one at a time, next_from walks the people's entries and nothing else.
	q.Set("limit", "1")
	var paged []int64
	for i := 0; i <= len(want); i++ {
		r := h.do("GET", "/v1/audit?"+q.Encode(), admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("page %d = %d %s", i, r.code, r.raw)
		}
		paged = append(paged, auditResponseSeqs(t, r)...)
		if r.body["has_more"] != true {
			break
		}
		q.Set("from", strconv.FormatInt(auditResponseInt64(t, r, "next_from"), 10))
	}
	if !slices.Equal(paged, want) {
		t.Fatalf("paged by one = %v, want %v", paged, want)
	}

	// Oldest first pages the same set from the other end.
	asc := h.do("GET", "/v1/audit?"+url.Values{"exclude_internal": {"true"}, "limit": {"100"}}.Encode(), admin, nil, tenantHdr(tenant))
	gotAsc := auditResponseSeqs(t, asc)
	slices.Reverse(gotAsc)
	if asc.code != http.StatusOK || !slices.Equal(gotAsc, want) {
		t.Fatalf("exclude_internal oldest first = %d %v, want %v reversed", asc.code, gotAsc, want)
	}

	// The filter is a view: the records stay, and false or a cleared field is no filter.
	for _, v := range []string{"false", "0", ""} {
		r := h.do("GET", "/v1/audit?"+url.Values{"order": {"desc"}, "limit": {"5"}, "exclude_internal": {v}}.Encode(), admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK || len(auditResponseSeqs(t, r)) != 5 {
			t.Fatalf("exclude_internal=%q = %d %s, want the unfiltered ledger", v, r.code, r.raw)
		}
	}
	if bad := h.do("GET", "/v1/audit?exclude_internal=maybe", admin, nil, tenantHdr(tenant)); bad.code != http.StatusBadRequest {
		t.Fatalf("exclude_internal=maybe = %d, want 400", bad.code)
	}

	// The bell's read: the last 2000 positions hold only supporting records, so the
	// bounded scan finds nothing a person did; exclude_internal finds the newest ones.
	recent := h.do("GET", "/v1/audit/recent?limit=3", admin, nil, tenantHdr(tenant))
	if recent.code != http.StatusOK {
		t.Fatalf("recent = %d %s", recent.code, recent.raw)
	}
	for _, seq := range auditResponseSeqs(t, recent) {
		if slices.Contains(want, seq) {
			t.Fatalf("the seed is not the defect's: recent without the filter reached a person's entry %d", seq)
		}
	}
	recent = h.do("GET", "/v1/audit/recent?limit=3&exclude_internal=true", admin, nil, tenantHdr(tenant))
	if got := auditResponseSeqs(t, recent); recent.code != http.StatusOK || !slices.Equal(got, want[:3]) {
		t.Fatalf("recent with exclude_internal = %d %v, want the newest people's entries %v", recent.code, got, want[:3])
	}
	if bad := h.do("GET", "/v1/audit/recent?exclude_internal=maybe", admin, nil, tenantHdr(tenant)); bad.code != http.StatusBadRequest {
		t.Fatalf("recent with exclude_internal=maybe = %d, want 400", bad.code)
	}

	if sys := h.do("GET", "/v1/audit/system?order=desc&exclude_internal=true", admin, nil, nil); sys.code != http.StatusOK {
		t.Fatalf("system ledger with exclude_internal = %d %s", sys.code, sys.raw)
	} else {
		for _, it := range sys.body["items"].([]any) {
			if action := it.(map[string]any)["action"].(string); internalForTest(action) {
				t.Fatalf("system ledger with exclude_internal returned %q", action)
			}
		}
	}
}
