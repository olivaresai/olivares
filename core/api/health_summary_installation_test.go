// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"
)

// TestHealthSummaryCarriesInstallationFigures: the system administrator's health
// summary names the installation's own figures: requests per minute, the share of
// requests answered without a server error over the measured window, and how much of
// the 24-hour window this process has measured.
func TestHealthSummaryCarriesInstallationFigures(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	for i := 0; i < 3; i++ {
		if r := h.do("GET", "/v1/console/health-summary", admin, nil, nil); r.code != http.StatusOK {
			t.Fatalf("health summary = %d %s", r.code, r.raw)
		}
	}
	r := h.do("GET", "/v1/console/health-summary", admin, nil, nil)
	inst, ok := r.body["installation"].(map[string]any)
	if !ok {
		t.Fatalf("health summary carries no installation figures: %s", r.raw)
	}
	if inst["availability"] != float64(1) {
		t.Fatalf("availability = %v, want 1 (no request answered with a server error)", inst["availability"])
	}
	if _, has := inst["requests_per_minute"]; !has {
		t.Fatalf("no requests_per_minute: %v", inst)
	}
	if w, _ := inst["window_minutes"].(float64); w < 1 {
		t.Fatalf("window_minutes = %v, want at least the current minute", inst["window_minutes"])
	}
}
