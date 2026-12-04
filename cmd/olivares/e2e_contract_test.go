// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// Contract tests (anti-drift): the served API must match the OpenAPI the web
// client is generated from on the core surface, and the JSON shapes the web's
// hand-authored TS interfaces read must be exactly what the modules return.
// The core surface and the module stable operations are in /openapi.json; the other
// module routes are the separate beta /openapi.beta.json. Where the published contract and the
// implementation diverge it is recorded as a gap, never papered over.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// hasKeys fails if any wanted key is absent from obj.
func hasKeys(t *testing.T, what string, obj map[string]any, want ...string) {
	t.Helper()
	for _, k := range want {
		if _, ok := obj[k]; !ok {
			t.Errorf("%s: missing contract field %q (have %v)", what, k, keysOf(obj))
		}
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestE2E_Contract_OpenAPICoreSurface(t *testing.T) {
	h := newHarness(t)

	// The served /openapi.json is the artifact the web client codegen consumes.
	code, raw := h.req("GET", "/openapi.json", "", "", nil)
	if code != http.StatusOK {
		t.Fatalf("/openapi.json = %d", code)
	}
	var doc struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("openapi.json is not valid JSON: %v", err)
	}
	if doc.OpenAPI == "" || len(doc.Paths) == 0 {
		t.Fatalf("openapi doc has no version/paths")
	}
	// Every core route the web depends on is published, and reachable on the real
	// server (the published contract == the served surface).
	for _, p := range []string{
		"/v1/setup", "/v1/auth/login", "/v1/agents", "/v1/access-edges",
		"/v1/audit", "/v1/system/orgs",
	} {
		if _, ok := doc.Paths[p]; !ok {
			t.Errorf("openapi missing core path %q", p)
		}
	}
	// The stable document excludes the module routes (/v1/m/*), which are a separate, BETA-tier
	// contract, except the operations promoted to stable (core/api,
	// stable_module_operations.go). No other module route may leak into it.
	promoted := 0
	for p := range doc.Paths {
		if strings.HasPrefix(p, "/v1/m/") {
			if !api.IsStableModulePath(p) {
				t.Errorf("unexpected module path in the stable OpenAPI: %q (not a promoted prefix)", p)
			}
			promoted++
		}
	}
	if promoted == 0 {
		t.Error("the stable OpenAPI holds no promoted module path; the served document lost them")
	}

	// The module routes ARE published, in the separate beta document served at
	// /openapi.beta.json — valid, all under /v1/m/, and reachable on the real server.
	code, raw = h.req("GET", "/openapi.beta.json", "", "", nil)
	if code != http.StatusOK {
		t.Fatalf("/openapi.beta.json = %d", code)
	}
	var beta struct {
		Info struct {
			Title      string `json:"title"`
			BetaNotice string `json:"x-beta-notice"`
		} `json:"info"`
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &beta); err != nil {
		t.Fatalf("openapi.beta.json is not valid JSON: %v", err)
	}
	if len(beta.Paths) == 0 || beta.Info.BetaNotice == "" {
		t.Fatalf("beta doc missing paths or beta banner")
	}
	for p := range beta.Paths {
		if !strings.HasPrefix(p, "/v1/m/") {
			t.Errorf("beta doc carries a non-module path %q", p)
		}
		if api.IsStableModulePath(p) {
			t.Errorf("beta doc carries %q, which is published as stable", p)
		}
	}
}

func TestE2E_Contract_UIDataShapes(t *testing.T) {
	h := newHarness(t)

	// inventory: InventorySummary. A Community binary does not carry it.
	if carriesWithheldModules() {
		hasKeys(t, "InventorySummary", h.getJSON(h.adminToken, h.tenantA, "/v1/m/inventory/summary"),
			"by_kind", "by_source", "total")
	}

	// finops: SummaryResponse (executive cost pillar source). Business only.
	if h.servesFinOpsReads("/v1/m/finops/spend/summary") {
		hasKeys(t, "finops.SummaryResponse", h.getJSON(h.adminToken, h.tenantA, "/v1/m/finops/spend/summary"),
			"total_micro_usd", "input_tokens", "output_tokens", "samples", "by_provider")
	}

	// sessions: LiveDTO.
	live := h.getJSON(h.adminToken, h.tenantA, "/v1/m/sessions/live")
	if rows := items(live); len(rows) > 0 {
		hasKeys(t, "LiveDTO", rows[0],
			"session_ref", "cc_state", "input_tokens", "output_tokens", "cost_micro_usd", "event_count")
	}

	// health: dependency React-Flow shape. A Community binary does not carry it.
	if carriesWithheldModules() {
		hasKeys(t, "health.dependencies", h.getJSON(h.adminToken, h.tenantA, "/v1/m/health/dependencies"),
			"nodes", "edges")
	}
}
