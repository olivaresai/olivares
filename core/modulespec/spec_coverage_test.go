// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package modulespec

import (
	"slices"
	"testing"
)

func TestAll_ReturnsOwnedCopy(t *testing.T) {
	t.Parallel()

	first := All()
	if len(first) == 0 {
		t.Fatal("All() returned empty slice")
	}
	origNamespace := first[0].Namespace
	first[0].Namespace = "mutated-namespace"
	first[0].Requires = append(first[0].Requires, "mutated-req")

	second := All()
	if second[0].Namespace != origNamespace {
		t.Fatalf("All() shared backing state across calls: got %q, want %q", second[0].Namespace, origNamespace)
	}
	if slices.Contains(second[0].Requires, "mutated-req") {
		t.Fatal("All() shared Requires slice across calls")
	}
}

func TestDefaultConfig_KnownAndUnknownNamespaces(t *testing.T) {
	t.Parallel()

	unknown := DefaultConfig("nonexistent-module-namespace")
	if len(unknown.Settings) != 0 {
		t.Fatalf("DefaultConfig(unknown).Settings = %v, want empty", unknown.Settings)
	}

	for _, spec := range All() {
		got := DefaultConfig(spec.Namespace)
		if len(got.Settings) != len(spec.ConfigDefaults.Settings) {
			t.Errorf("DefaultConfig(%q) len = %d, want %d", spec.Namespace, len(got.Settings), len(spec.ConfigDefaults.Settings))
			continue
		}
		for k, v := range spec.ConfigDefaults.Settings {
			if got.Settings[k] != v {
				t.Errorf("DefaultConfig(%q).Settings[%q] = %q, want %q", spec.Namespace, k, got.Settings[k], v)
			}
		}
	}
}

func TestRetirementModules_StrictAscendingOrder(t *testing.T) {
	t.Parallel()

	orderByNS := make(map[string]int)
	wantCount := 0
	for _, spec := range All() {
		if spec.RetirementOrder > 0 {
			orderByNS[spec.Namespace] = spec.RetirementOrder
			wantCount++
		}
	}

	got := RetirementModules()
	if len(got) != wantCount {
		t.Fatalf("len(RetirementModules()) = %d, want %d", len(got), wantCount)
	}
	seen := make(map[string]bool, len(got))
	prevOrder := 0
	for _, ns := range got {
		if seen[ns] {
			t.Errorf("duplicate retirement module %q", ns)
		}
		seen[ns] = true
		order, ok := orderByNS[ns]
		if !ok {
			t.Errorf("RetirementModules() returned %q with non-positive RetirementOrder", ns)
			continue
		}
		if order <= prevOrder {
			t.Errorf("RetirementModules() out of order at %q: order %d <= previous %d", ns, order, prevOrder)
		}
		prevOrder = order
	}
}
