// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package modulespec

import (
	"slices"
	"testing"
)

func TestAllReturnsIndependentCopiesP32(t *testing.T) {
	t.Parallel()

	first := All()
	if len(first) == 0 {
		t.Fatal("All() returned empty slice")
	}
	origNamespace := first[0].Namespace
	first[0].Namespace = "mutated-by-p32"
	if len(first[0].Requires) > 0 {
		first[0].Requires[0] = "mutated-req"
	}

	second := All()
	if len(second) != len(first) {
		t.Fatalf("second All() length = %d, want %d", len(second), len(first))
	}
	if second[0].Namespace != origNamespace {
		t.Fatalf("All() did not return an owned copy: got %q, want %q", second[0].Namespace, origNamespace)
	}
}

func TestDefaultConfigKnownAndUnknownP32(t *testing.T) {
	t.Parallel()

	unknown := DefaultConfig("nonexistent-namespace-p32")
	if len(unknown.Settings) != 0 {
		t.Fatalf("DefaultConfig(unknown) = %+v, want empty settings", unknown)
	}

	for _, spec := range All() {
		got := DefaultConfig(spec.Namespace)
		if len(got.Settings) != len(spec.ConfigDefaults.Settings) {
			t.Fatalf("DefaultConfig(%q) len = %d, want %d", spec.Namespace, len(got.Settings), len(spec.ConfigDefaults.Settings))
		}
		for k, want := range spec.ConfigDefaults.Settings {
			if got.Get(k) != want {
				t.Fatalf("DefaultConfig(%q).Get(%q) = %q, want %q", spec.Namespace, k, got.Get(k), want)
			}
		}
	}
}

func TestRetirementModulesOrderAndUniquenessP32(t *testing.T) {
	t.Parallel()

	got := RetirementModules()
	var expected []Spec
	for _, spec := range All() {
		if spec.RetirementOrder > 0 {
			expected = append(expected, spec)
		}
	}
	if len(got) != len(expected) {
		t.Fatalf("RetirementModules() len = %d, want %d", len(got), len(expected))
	}
	slices.SortFunc(expected, func(a, b Spec) int { return a.RetirementOrder - b.RetirementOrder })
	seen := make(map[string]bool, len(got))
	for i, ns := range got {
		if ns != expected[i].Namespace {
			t.Fatalf("RetirementModules()[%d] = %q, want %q", i, ns, expected[i].Namespace)
		}
		if seen[ns] {
			t.Fatalf("duplicate namespace %q in RetirementModules()", ns)
		}
		seen[ns] = true
	}
}

func TestSpecInvariantsAndRefusalShapesP32(t *testing.T) {
	t.Parallel()

	specs := All()
	byNamespace := make(map[string]int, len(specs))
	for i, spec := range specs {
		byNamespace[spec.Namespace] = i
		switch spec.Edition {
		case "community", "engineer", "business":
		default:
			t.Fatalf("%s has unexpected edition %q", spec.Namespace, spec.Edition)
		}
		if spec.Refusal != nil {
			if spec.Refusal.Status < 400 || spec.Refusal.Status >= 600 || spec.Refusal.Code == "" || spec.Refusal.Message == "" {
				t.Fatalf("%s has invalid refusal: %+v", spec.Namespace, spec.Refusal)
			}
		}
		for argName, input := range spec.ConstructorInputs {
			if argName == "" || input.Namespace == "" || input.Type == "" {
				t.Fatalf("%s has incomplete constructor input %q: %+v", spec.Namespace, argName, input)
			}
			depIdx, ok := byNamespace[input.Namespace]
			if !ok || depIdx >= i {
				t.Fatalf("%s constructor input %q references %q which is not an earlier row", spec.Namespace, argName, input.Namespace)
			}
		}
	}
}
