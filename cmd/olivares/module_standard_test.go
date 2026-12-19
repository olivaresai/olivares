// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"slices"
	"testing"
)

// What a new installation runs is Community modules only, so a module above
// Community is not auto-selected where it would only cost work or refuse
// requests. The one exception is a module that serves a row every edition
// holds: observability is Engineer's (V12), but the proof of origin of the
// running binary (V9) is read through it (core/api openRoutes), so a new
// installation runs it in every edition.
func TestANewInstallationRunsTheCommunityReadOnlyModules(t *testing.T) {
	floor := map[string]string{"observability": "V9, the proof of origin of the running binary"}
	standard := standardModuleSelection()
	for _, excluded := range []string{"capabilities", "claude-policy", "eventing", "health", "skills"} {
		if slices.Contains(standard, excluded) {
			t.Errorf("a new installation runs %s, which is an Engineer module", excluded)
		}
	}
	for ns, row := range floor {
		if !slices.Contains(standard, ns) {
			t.Errorf("a new installation does not run %s, which serves %s", ns, row)
		}
	}
	for _, ns := range standard {
		if floor[ns] != "" {
			continue
		}
		if ed := moduleCatalog[ns].Edition; ed != "community" {
			t.Errorf("a new installation runs %s, placed in %s, not Community", ns, ed)
		}
	}
	for _, ns := range []string{"consoleviews", "documents", "gitpublish", "identity", "liveingest"} {
		if !slices.Contains(standard, ns) {
			t.Errorf("Community standard module %s left the fresh selection", ns)
		}
	}
}

// The proof of origin of the running binary is in every edition:
// a new installation answers it without a module being turned on first.
func TestANewInstallationServesTheProofOfOrigin(t *testing.T) {
	_, h, admin, tenant := bootWithModuleProfile(t, standardModuleSelection())
	if code, _, raw := doDemoViewJSON(t, h, http.MethodGet, "/v1/m/observability/attestation", admin, tenant, nil); code != http.StatusOK {
		t.Fatalf("GET /v1/m/observability/attestation on a new installation = %d %s, want 200", code, raw)
	}
}
