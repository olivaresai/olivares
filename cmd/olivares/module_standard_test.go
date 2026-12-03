// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"slices"
	"testing"
)

// What a new installation runs beyond the selection 0.9 published is Community
// modules only, so a module above Community is not run where it would only cost
// work. Health belongs to Engineer (EDITIONS V11) and is not added: its
// routes refuse new work below Engineer and its view leaves the navigation. The one
// exception is a module that serves a row every edition holds: observability is
// Engineer's (V12), but the proof of origin of the running binary (V9) is read
// through it (core/api openRoutes), so a new installation runs it in every edition.
// Git publication remains a Community addition. The selection 0.9 published stays.
func TestANewInstallationRunsTheCommunityReadOnlyModules(t *testing.T) {
	published := []string{"capabilities", "claude-policy", "consoleviews", "documents", "eventing", "identity", "liveingest", "skills"}
	floor := map[string]string{"observability": "V9, the proof of origin of the running binary"}
	standard := standardModuleSelection()
	if slices.Contains(standard, "health") {
		t.Error("a new installation runs health, which is Engineer's (V11)")
	}
	for ns, row := range floor {
		if !slices.Contains(standard, ns) {
			t.Errorf("a new installation does not run %s, which serves %s", ns, row)
		}
	}
	for _, ns := range standard {
		if slices.Contains(published, ns) || floor[ns] != "" {
			continue
		}
		if ed := moduleCatalog[ns].Edition; ed != "community" {
			t.Errorf("a new installation runs %s, placed in %s, not Community", ns, ed)
		}
	}
	for _, ns := range published {
		if !slices.Contains(standard, ns) {
			t.Errorf("%s left the selection 0.9 published", ns)
		}
	}
}

// The proof of origin of the running binary is in every edition (EDITIONS V9):
// a new installation answers it without a module being turned on first.
func TestANewInstallationServesTheProofOfOrigin(t *testing.T) {
	_, h, admin, tenant := bootWithModuleProfile(t, standardModuleSelection())
	if code, _, raw := doDemoViewJSON(t, h, http.MethodGet, "/v1/m/observability/attestation", admin, tenant, nil); code != http.StatusOK {
		t.Fatalf("GET /v1/m/observability/attestation on a new installation = %d %s, want 200", code, raw)
	}
}
