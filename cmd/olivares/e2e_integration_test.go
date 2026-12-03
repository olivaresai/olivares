// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// Integration through contracts: a single connector observation, published once
// on the bus, fans out to many modules that never import one another — the
// decoupled-by-events architecture (ARCHITECTURE.md). Plus the cost stream lighting up
// FinOps + the model catalog, and a delegation edge lighting up orchestration.

import (
	"net/http"
	"testing"
)

func TestE2E_FinOps_CostStreamAndModelCatalog(t *testing.T) {
	h := newHarness(t)

	// Cost samples → FinOps spend read-model (money is always integer micro-USD).
	// The read model is a Business feature, and the model catalog below is the models
	// module's (EDITIONS P7, Engineer).
	if h.servesFinOpsReads("/v1/m/finops/spend/summary", "/v1/m/finops/spend?dimension=provider") {
		sum := h.getJSON(h.adminToken, h.tenantA, "/v1/m/finops/spend/summary")
		if tot, _ := sum["total_micro_usd"].(float64); tot <= 0 {
			t.Errorf("finops total_micro_usd = %v, want >0", sum["total_micro_usd"])
		}

		spend := h.getJSON(h.adminToken, h.tenantA, "/v1/m/finops/spend?dimension=provider")
		anthropic := false
		for _, b := range items2(spend, "buckets") {
			if b["key"] == "anthropic" {
				if c, _ := b["cost_micro_usd"].(float64); c > 0 {
					anthropic = true
				}
			}
		}
		if !anthropic {
			t.Error("finops: no anthropic provider spend bucket")
		}
	}

	// The model catalog is populated as a side-effect of cost ingestion (foModel). A Community
	// binary does not carry the models module: its namespace serves no catalog.
	if !carriesWithheldModules() {
		if code, raw := h.req("GET", "/v1/m/models/models", h.adminToken, h.tenantA, nil); code < http.StatusBadRequest {
			t.Errorf("GET /v1/m/models/models in Community = %d %s; want the models namespace to serve no catalog", code, raw)
		}
		return
	}
	models := h.getJSON(h.adminToken, h.tenantA, "/v1/m/models/models")
	got := map[string]bool{}
	for _, m := range items(models) {
		if n, ok := m["name"].(string); ok {
			got[n] = true
		}
	}
	for _, want := range []string{"claude-opus-4-8", "gpt-4o"} {
		if !got[want] {
			t.Errorf("models catalog missing %q (have %v)", want, got)
		}
	}
}

func TestE2E_Orchestration_DelegationRelation(t *testing.T) {
	editionOrchestrationTestLicense(t)
	h := newHarness(t)
	if !editionOrchestrationAvailable {
		code, body := h.req("GET", "/v1/m/orchestration/graph", h.adminToken, h.tenantA, nil)
		if code != 501 {
			t.Fatalf("Community graph=%d: %s", code, body)
		}
		return
	}
	// The session→agent.task(Task) edge derives a supervisor→worker delegation.
	g := h.getJSON(h.adminToken, h.tenantA, "/v1/m/orchestration/graph")
	edges := items2(g, "edges")
	if len(edges) == 0 {
		// Some builds key the relations under a different array; accept either.
		edges = items2(g, "relations")
	}
	if len(edges) == 0 {
		t.Fatalf("orchestration graph empty: %v", g)
	}
	found := false
	for _, e := range edges {
		// The worker reference appears as a node ref on the delegation relation.
		for _, v := range e {
			if s, ok := v.(string); ok && s == "worker-indexer" {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("no delegation relation referencing worker-indexer (edges=%v)", edges)
	}
}
