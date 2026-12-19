// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package schema

import "testing"

func TestFor_KnownAndUnknownNamespaces(t *testing.T) {
	t.Parallel()

	if len(byNamespace) == 0 {
		t.Fatal("byNamespace is empty")
	}
	for ns := range byNamespace {
		fn, ok := For(ns)
		if !ok {
			t.Errorf("For(%q) ok = false, want true", ns)
		}
		if fn == nil {
			t.Errorf("For(%q) returned nil register function", ns)
		}
	}

	for _, unknown := range []string{"", "nonexistent", "Compliance", " adoption"} {
		fn, ok := For(unknown)
		if ok || fn != nil {
			t.Errorf("For(%q) = (%v, %v), want (nil, false)", unknown, fn != nil, ok)
		}
	}
}

func TestRetirementFor_KnownAndUnknownNamespaces(t *testing.T) {
	t.Parallel()

	if len(retirementByNamespace) == 0 {
		t.Fatal("retirementByNamespace is empty")
	}
	for ns := range retirementByNamespace {
		ret, ok := RetirementFor(ns)
		if !ok {
			t.Errorf("RetirementFor(%q) ok = false, want true", ns)
			continue
		}
		if ret.Step == nil {
			t.Errorf("RetirementFor(%q).Step is nil", ns)
		}
		if ret.Covers == nil {
			t.Errorf("RetirementFor(%q).Covers is nil", ns)
			continue
		}
		if len(ret.Covers()) == 0 {
			t.Errorf("RetirementFor(%q).Covers() is empty", ns)
		}
		if _, hasSchema := For(ns); !hasSchema {
			t.Errorf("retirement namespace %q is not present in For()", ns)
		}
	}

	for _, unknown := range []string{"", "nonexistent", "health", "Compliance"} {
		ret, ok := RetirementFor(unknown)
		if ok || ret.Step != nil || ret.Covers != nil {
			t.Errorf("RetirementFor(%q) = (%+v, %v), want zero value and false", unknown, ret, ok)
		}
	}
}
