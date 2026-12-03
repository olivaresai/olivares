// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// Discovery layer (modules I, II, V, XXII): the fleet inventory, the live
// operation view, the dependency/health map and the capabilities catalog — all
// materialized from the SAME seed observation stream the access graph is built
// from, proving one connector stream fans out to many modules through the bus.

import (
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/seed"
)

func TestE2E_Sessions_LiveOperation(t *testing.T) {
	h := newHarness(t)
	live := h.getJSON(h.adminToken, h.tenantA, "/v1/m/sessions/live/"+seed.SessionLive)

	assertEq(t, "current_action", live["current_action"], seed.ToolCreateIss)
	assertEq(t, "current_resource", live["current_resource"], seed.MCPGitHub+"/"+seed.ToolCreateIss)
	assertEq(t, "current_mode", live["current_mode"], "write")
	assertEq(t, "cc_state", live["cc_state"], "active")
	assertEq(t, "model_ref", live["model_ref"], "claude-opus-4-8")
	assertEq(t, "input_tokens", live["input_tokens"], float64(1200))
	assertEq(t, "output_tokens", live["output_tokens"], float64(800))
	assertEq(t, "cost_micro_usd", live["cost_micro_usd"], float64(42000))
	if tc, _ := live["tool_call_count"].(float64); tc < 1 {
		t.Errorf("tool_call_count = %v, want >=1", live["tool_call_count"])
	}

	// The timeline reconstructs tool + cost events for the session.
	tl := h.getJSON(h.adminToken, h.tenantA, "/v1/m/sessions/live/"+seed.SessionLive+"/timeline?limit=50")
	kinds := map[string]bool{}
	for _, ev := range items(tl) {
		if k, ok := ev["kind"].(string); ok {
			kinds[k] = true
		}
	}
	if !kinds["cost"] {
		t.Errorf("timeline missing a cost event (have %v)", kinds)
	}
	if !kinds["tool"] && !kinds["mcp"] {
		t.Errorf("timeline missing a tool/mcp event (have %v)", kinds)
	}

	// The anti-evasion correlation flips the evade session to silent_evasion.
	evade := h.getJSON(h.adminToken, h.tenantA, "/v1/m/sessions/live/"+seed.SessionEvade)
	assertEq(t, "evade.cc_state", evade["cc_state"], "silent_evasion")
}
