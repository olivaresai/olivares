// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package schema

import (
	"strings"
	"sync"
	"testing"
)

func TestForReturnsAllRegisteredNamespacesP45(t *testing.T) {
	t.Parallel()

	expected := []string{
		"adoption",
		"capabilities",
		"catalog",
		"compliance",
		"deploy",
		"evals",
		"eventing",
		"finops",
		"health",
		"inferenceproxy",
		"inventory",
		"knowledge",
		"models",
		"notify",
		"orchestration",
		"recording",
		"redteam",
		"reporting",
		"sandbox",
		"security",
		"siemforward",
		"skills",
		"sourcescope",
		"voice",
	}

	if len(byNamespace) != len(expected) {
		t.Fatalf("byNamespace len = %d, want %d", len(byNamespace), len(expected))
	}

	for _, ns := range expected {
		fn, ok := For(ns)
		if !ok {
			t.Errorf("For(%q) ok = false, want true", ns)
			continue
		}
		if fn == nil {
			t.Errorf("For(%q) returned nil registrar", ns)
		}
	}
}

func TestForUnknownAndCaseSensitiveNamespacesP45(t *testing.T) {
	t.Parallel()

	invalid := []string{
		"",
		"unknown",
		"Catalog",
		"MODELS",
		" catalog",
		"catalog ",
		"session-cockpit",
		"governance",
	}

	for _, ns := range invalid {
		fn, ok := For(ns)
		if ok || fn != nil {
			t.Errorf("For(%q) = (non-nil=%v, %v), want (false, false)", ns, fn != nil, ok)
		}
	}
}

func TestRetirementForRegisteredNamespacesP45(t *testing.T) {
	t.Parallel()

	expected := []string{
		"compliance",
		"eventing",
		"finops",
		"models",
		"orchestration",
		"skills",
		"sourcescope",
	}

	if len(retirementByNamespace) != len(expected) {
		t.Fatalf("retirementByNamespace len = %d, want %d", len(retirementByNamespace), len(expected))
	}

	for _, ns := range expected {
		r, ok := RetirementFor(ns)
		if !ok {
			t.Errorf("RetirementFor(%q) ok = false, want true", ns)
			continue
		}
		if r.Step == nil {
			t.Errorf("RetirementFor(%q).Step is nil", ns)
		}
		if r.Covers == nil {
			t.Errorf("RetirementFor(%q).Covers is nil", ns)
			continue
		}
		covers := r.Covers()
		if len(covers) == 0 {
			t.Errorf("RetirementFor(%q).Covers() returned empty slice", ns)
		}
		for _, entry := range covers {
			if !strings.Contains(entry, ".") {
				t.Errorf("RetirementFor(%q).Covers() entry %q missing kind.column dot separator", ns, entry)
			}
		}
	}
}

func TestRetirementForUnregisteredNamespacesP45(t *testing.T) {
	t.Parallel()

	missing := []string{
		"",
		"unknown",
		"catalog",
		"knowledge",
		"Compliance",
		"MODELS",
		" models ",
	}

	for _, ns := range missing {
		r, ok := RetirementFor(ns)
		if ok {
			t.Errorf("RetirementFor(%q) ok = true, want false", ns)
		}
		if r.Step != nil || r.Covers != nil {
			t.Errorf("RetirementFor(%q) returned non-zero Retirement on miss", ns)
		}
	}
}

func TestSchemaLookupsConcurrentReadSafetyP45(t *testing.T) {
	t.Parallel()

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if fn, ok := For("models"); !ok || fn == nil {
					t.Errorf("For(models) failed under concurrency")
				}
				if fn, ok := For("nonexistent"); ok || fn != nil {
					t.Errorf("For(nonexistent) unexpectedly succeeded")
				}
				if r, ok := RetirementFor("compliance"); !ok || r.Step == nil || r.Covers == nil {
					t.Errorf("RetirementFor(compliance) failed under concurrency")
				}
				if _, ok := RetirementFor("catalog"); ok {
					t.Errorf("RetirementFor(catalog) unexpectedly succeeded")
				}
			}
		}()
	}
	wg.Wait()
}
