// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/modules/governance"
)

// The test harness serves the route composition boot serves (set.apiModules) and runs no
// host tools, so apiModules(nil) must give the composition without a nil module: a nil
// module in api.New's list is not a module. An edition's route wrappers then reach the
// harness's routes as they reach the served engine's.
func TestAPIModulesWithoutHostToolsAddsNoNilModule(t *testing.T) {
	gov := &governance.Module{}
	set := moduleSet{all: []api.Module{gov}}
	got := set.apiModules(nil)
	for i, m := range got {
		if m == nil {
			t.Fatalf("apiModules(nil)[%d] is nil: the harness would hand api.New a module that is not one", i)
		}
	}
	if len(got) != 1 {
		t.Fatalf("apiModules(nil) has %d modules, want the 1 of the set", len(got))
	}
	if len(set.all) != 1 {
		t.Fatalf("apiModules changed the set itself: %d modules", len(set.all))
	}
}
