// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"path/filepath"
	"testing"
)

// The module operations the journeys use are published in the stable document. They are
// still registered by a module and described from its handler, so the gate must compose them with
// the module roster and keep their stable tier: not call the stable document's /v1/m/ paths
// "registered by no module", and not count them as beta.
func TestPromotedModuleOperationsAreComposedAsStable(t *testing.T) {
	root := filepath.Join("..", "..")
	m, err := compose(root)
	if err != nil {
		t.Fatalf("compose the real tree: %v", err)
	}
	for _, key := range []string{
		// The usage read is Engineer (EDITIONS U2): the Community documents leave it out.
		"GET /v1/m/sessions/runs",
		"POST /v1/m/sessions/runs/{ref}/git/commit",
		"POST /v1/m/sessions/workspaces",
	} {
		e, ok := m.entries[key]
		if !ok {
			t.Errorf("%s is not in the composed roster", key)
			continue
		}
		if e.tier != tierStable {
			t.Errorf("%s is composed as %s, want stable", key, e.tier)
		}
	}
}
