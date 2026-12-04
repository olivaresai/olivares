// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// orchestrationRefusal is the body the orchestration module answered every route with in a
// Community build, in its own flat shape; the registry placeholder keeps it.
const orchestrationRefusal = `{"error":"orchestration_unavailable","message":"Orchestration is an Olivares AI Business capability."}`

// TestCommunityOrchestrationRoutesKeepTheirRefusal runs the real composition: the Community
// build does not carry the orchestration module (EDITIONS R31), and its registry
// placeholder answers every published route as the module did, 501 with the same body for a
// signed-in caller and 401 for a caller who is not signed in.
func TestCommunityOrchestrationRoutesKeepTheirRefusal(t *testing.T) {
	h := newHarness(t)
	id := model.NewID().String()
	for _, route := range []struct{ method, path string }{
		{"GET", "/v1/m/orchestration/graph"},
		{"GET", "/v1/m/orchestration/stream"},
		{"GET", "/v1/m/orchestration/schedules"},
		{"POST", "/v1/m/orchestration/schedules"},
		{"POST", "/v1/m/orchestration/schedules/" + id + "/fire"},
		{"GET", "/v1/m/orchestration/decisions"},
		{"POST", "/v1/m/orchestration/workflows"},
		{"PUT", "/v1/m/orchestration/workflows/" + id + "/steps"},
		{"POST", "/v1/m/orchestration/workflows/" + id + "/runs/" + id + "/reauthorize"},
	} {
		code, raw := h.req(route.method, route.path, h.adminToken, h.tenantA, map[string]any{})
		if code != http.StatusNotImplemented || strings.TrimSpace(string(raw)) != orchestrationRefusal {
			t.Errorf("%s %s = %d %s; want 501 %s", route.method, route.path, code, raw, orchestrationRefusal)
		}
		if code, raw := h.req(route.method, route.path, "", h.tenantA, map[string]any{}); code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token = %d %s; want 401", route.method, route.path, code, raw)
		}
	}
}
