// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package modulespec

import "testing"

// TestEngineerFirstDayModulesAreNamedByTheEditionNotTheSharedSelection: an Engineer
// installation opens the access map (and reach, served by the same module), the evaluations,
// Health and Alerts with their content on its first day, never a «Turn on» page. They are
// Engineer's (an internal design note (not shipped)), and a module in the selection runs and fills for everyone
// whatever its routes refuse, so they are not in the standard selection every edition shares:
// the commercial build names them for a license that covers Engineer (the freshInstallModules
// port, cmd/olivares edition_ports.go), and a Community installation does not run them. Each
// stays independently optional. Observability stays standard: the proof of origin of the
// running binary (EDITIONS V9) is read through it in every edition.
func TestEngineerFirstDayModulesAreNamedByTheEditionNotTheSharedSelection(t *testing.T) {
	want := map[string]bool{"accessmap": false, "evals": false, "health": false, "notify": false, "observability": true}
	for _, spec := range All() {
		standard, named := want[spec.Namespace]
		if !named {
			continue
		}
		delete(want, spec.Namespace)
		if spec.Standard != standard || !spec.Selectable || spec.Kind == "kernel" || spec.Edition != "engineer" {
			t.Errorf("%s: want an optional Engineer module with standard=%v: %+v", spec.Namespace, standard, spec)
		}
	}
	for missing := range want {
		t.Errorf("%s absent from the module catalog", missing)
	}
}
