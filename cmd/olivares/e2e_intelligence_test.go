// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// Intelligence layer (modules XII, XIII, XVIII): evals, compliance and red-team. Evals (XII)
// and the sandbox (XVII) are licensed-only: the evals run below is asserted in the licensed
// build, and the sandbox's is in sandbox_enterprise_e2e_test.go. The suite asserts the HONEST outcome of each — including the
// seams that are deny-closed/degraded by design in the composition root (the
// offline red-team sandbox), which must report degraded, never a faked pass.

import (
	"net/http"
	"testing"
)

func TestE2E_Evals_DeterministicScorerCompletes(t *testing.T) {
	h := newHarness(t)
	// A Community binary does not carry the evals module (EDITIONS R16): its
	// namespace serves no suite and runs nothing.
	if !carriesWithheldModules() {
		for _, path := range []string{"/v1/m/evals/suites", "/v1/m/evals/runs"} {
			if code, raw := h.req("POST", path, h.adminToken, h.tenantA, map[string]any{"name": "greeting"}); code < http.StatusBadRequest {
				t.Errorf("POST %s in Community = %d %s; want the evals namespace to serve nothing", path, code, raw)
			}
		}
		return
	}

	var suite struct {
		ID string `json:"id"`
	}
	if code := h.reqInto("POST", "/v1/m/evals/suites", h.adminToken, h.tenantA, map[string]any{
		"name": "greeting", "subject_kind": "agent", "scorer": "contains", "pass_threshold": 1,
	}, &suite); code != http.StatusCreated || suite.ID == "" {
		t.Fatalf("create suite = %d", code)
	}
	if code, raw := h.req("POST", "/v1/m/evals/suites/"+suite.ID+"/cases", h.adminToken, h.tenantA, map[string]any{
		"case_key": "c1", "input": "say hi", "expected": "hello",
	}); code != http.StatusCreated {
		t.Fatalf("add case = %d: %s", code, raw)
	}
	var run struct {
		Status string  `json:"status"`
		Passed float64 `json:"passed"`
	}
	if code := h.reqInto("POST", "/v1/m/evals/runs", h.adminToken, h.tenantA, map[string]any{
		"suite_ref": suite.ID, "subject_ref": "agent-x", "outputs": map[string]any{"c1": "hello world"},
	}, &run); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("run = %d", code)
	}
	assertEq(t, "eval.status", run.Status, "completed")
	if run.Passed < 1 {
		t.Errorf("eval passed = %v, want >=1 (contains scorer, deterministic)", run.Passed)
	}
}

func TestE2E_Compliance_EvidenceFromLedger(t *testing.T) {
	prepareCompliancePacksTestEntitlement(t)
	h := newHarness(t)
	if thisEdition.name == "community" {
		var body map[string]any
		if code := h.reqInto("GET", "/v1/m/compliance/frameworks", h.adminToken, h.tenantA, nil, &body); code != http.StatusNotImplemented {
			t.Fatalf("Community framework catalog = %d, want 501", code)
		}
		return
	}

	frameworks := h.getJSON(h.adminToken, h.tenantA, "/v1/m/compliance/frameworks")
	fws := items(frameworks)
	if len(fws) == 0 {
		t.Fatal("no compliance frameworks cataloged")
	}
	fwID, _ := fws[0]["id"].(string)

	// Capabilities are derived live from real tenant rows (audit head, findings, …)
	// — the seeded estate makes several present rather than all-gap.
	caps := h.getJSON(h.adminToken, h.tenantA, "/v1/m/compliance/capabilities")
	present := 0
	for _, c := range items2(caps, "capabilities") {
		if c["state"] == "present" {
			present++
		}
	}
	if present == 0 {
		t.Error("no compliance capability present despite a populated estate")
	}

	// Sealing an evidence package proves the audit chain live (integrity_ok).
	var pkg struct {
		IntegrityOK bool `json:"integrity_ok"`
	}
	if code := h.reqInto("POST", "/v1/m/compliance/frameworks/"+fwID+"/evidence", h.adminToken, h.tenantA, map[string]any{
		"scope_note": "e2e",
	}, &pkg); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("seal evidence = %d", code)
	}
	assertEq(t, "evidence.integrity_ok", pkg.IntegrityOK, true)
}
