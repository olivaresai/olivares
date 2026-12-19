// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// A selection runs what it names, what those modules require, and the kernel.
func TestModuleProfileRunsTheSelectionItsRequirementsAndTheKernel(t *testing.T) {
	for _, tc := range []struct {
		selected []string
		active   []string
	}{
		{nil, []string{"governance", "sessions"}},
		{[]string{"orchestration"}, []string{"finops", "governance", "notify", "orchestration", "sessions"}},
		{[]string{"siemforward"}, []string{"eventing", "governance", "sessions", "siemforward"}},
		// Knowledge no longer brings Compliance and its access map, nor the
		// proxy and models FinOps.
		{[]string{"inferenceproxy"}, []string{"governance", "inferenceproxy", "knowledge", "models", "sessions", "sourcescope"}},
		{[]string{"sandbox", "sandbox"}, []string{"evals", "governance", "sandbox", "sessions"}},
	} {
		p, err := resolveModuleProfile(tc.selected)
		if err != nil {
			t.Fatalf("%v: %v", tc.selected, err)
		}
		if got := p.ActiveNames(); !slices.Equal(got, tc.active) {
			t.Errorf("%v: active = %v, want %v", tc.selected, got, tc.active)
		}
	}
}

func TestModuleProfileRefusesAnUnknownModule(t *testing.T) {
	if _, err := resolveModuleProfile([]string{"sessions", "teleport"}); err == nil {
		t.Fatal("an unknown module name was accepted")
	}
}

// The profile only turns off modules it knows; edition and host modules run.
func TestModuleProfileKeepsModulesOutsideTheCatalogActive(t *testing.T) {
	p, err := resolveModuleProfile(nil)
	if err != nil {
		t.Fatal(err)
	}
	for ns, want := range map[string]bool{"session-cockpit": true, "agenttools": true, "eventing": false, "governance": true} {
		if got := p.Active(ns); got != want {
			t.Errorf("Active(%q) = %v, want %v", ns, got, want)
		}
	}
}

// An administrator sees why a module they did not select still runs.
func TestModuleProfileNamesWhatRequiresAModule(t *testing.T) {
	p, err := resolveModuleProfile([]string{"orchestration", "voice"})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.requiredBy("finops"); !slices.Equal(got, []string{"orchestration"}) {
		t.Errorf("requiredBy(finops) = %v", got)
	}
	if got := p.requiredBy("governance"); !slices.Contains(got, "orchestration") || !slices.Contains(got, "voice") {
		t.Errorf("requiredBy(governance) = %v", got)
	}
	if got := p.Selected(); !slices.Equal(got, []string{"orchestration", "voice"}) {
		t.Errorf("Selected = %v", got)
	}
	// Knowledge is Olivares AI Engineer's: turning it on runs Source scope
	// (Engineer) with it and no module of Olivares AI Business, so an Engineer server runs it
	// from its first boot. The legal holds that veto a knowledge delete are read from the
	// stored records in every edition (storedrecords.go), never from a running compliance module.
	t.Run("knowledge runs no Business module", func(t *testing.T) {
		p, err := resolveModuleProfile([]string{"knowledge"})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"knowledge", "sourcescope"} {
			if !p.Active(name) {
				t.Errorf("%s is dormant with knowledge selected", name)
			}
		}
		for name, spec := range moduleCatalog {
			if spec.Edition == "business" && p.Active(name) {
				t.Errorf("%s (Olivares AI Business) runs because knowledge is selected: required by %v", name, p.requiredBy(name))
			}
		}
	})
	// No module of Olivares AI Community or Engineer runs one of Olivares AI Business when it is
	// turned on: models and the inference proxy route and proxy with no FinOps, each budget gate
	// asking FinOps only where it runs (budgetgate.go,
	// inferenceproxyserver.go). An Engineer server turns any of them on with no Business module.
	t.Run("no Engineer module runs a Business module", func(t *testing.T) {
		for name, spec := range moduleCatalog {
			if spec.Edition == "business" {
				continue
			}
			p, err := resolveModuleProfile([]string{name})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if !p.Active(name) {
				t.Errorf("%s is dormant with itself selected", name)
			}
			for other, otherSpec := range moduleCatalog {
				if otherSpec.Edition == "business" && p.Active(other) {
					t.Errorf("%s (Olivares AI Business) runs because %s (%s) is selected: required by %v", other, name, spec.Edition, p.requiredBy(other))
				}
			}
		}
	})
}

// Every requirement names a catalog module, and every catalog module resolves.
func TestModuleCatalogRequirementsNameCatalogModules(t *testing.T) {
	for name, spec := range moduleCatalog {
		for _, req := range spec.Requires {
			if _, ok := moduleCatalog[req]; !ok {
				t.Errorf("%s requires %q, which is not in the catalog", name, req)
			}
		}
		if _, err := resolveModuleProfile([]string{name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := resolveModuleProfile(allModuleSelection()); err != nil {
		t.Fatal(err)
	}
}

// An engine composed without a profile (tests, embedders) runs every module.
func TestZeroModuleProfileRunsEveryModule(t *testing.T) {
	var p moduleProfile
	for name := range moduleCatalog {
		if !p.Active(name) {
			t.Fatalf("zero profile turned %s off", name)
		}
	}
}

// Consumers keep their data/event owners active even when the administrator did
// not select those owners; the console explains why and releases them afterwards.
func TestModuleProfileKeepsDataAndEventOwnersActive(t *testing.T) {
	for _, tc := range []struct {
		selected   []string
		owner      string
		requiredBy []string
	}{
		{[]string{"compliance"}, "accessmap", []string{"compliance"}},
		{[]string{"posture"}, "accessmap", []string{"posture"}},
		{[]string{"compliance", "posture"}, "accessmap", []string{"compliance", "posture"}},
		{[]string{"reporting"}, "accessmap", []string{"compliance"}},
	} {
		t.Run(tc.owner+"/"+tc.selected[0], func(t *testing.T) {
			p, err := resolveModuleProfile(tc.selected)
			if err != nil {
				t.Fatal(err)
			}
			if !p.Active(tc.owner) {
				t.Errorf("%s dormant with %v selected", tc.owner, tc.selected)
			}
			if got := p.requiredBy(tc.owner); !slices.Equal(got, tc.requiredBy) {
				t.Errorf("requiredBy(%s) = %v, want %v", tc.owner, got, tc.requiredBy)
			}
			if slices.Contains(p.Selected(), tc.owner) {
				t.Errorf("dependency %s added to saved selection", tc.owner)
			}
			empty, err := resolveModuleProfile(nil)
			if err != nil {
				t.Fatal(err)
			}
			if empty.Active(tc.owner) {
				t.Errorf("%s still active without a consumer", tc.owner)
			}
		})
	}
}

// The 26.10.1 upgrade keeps liveingest on (sessions forced it there); that must
// not start voice or finops, which that release did not run.
func TestModuleProfileLiveIngestDoesNotStartVoiceOrFinops(t *testing.T) {
	p, err := resolveModuleProfile([]string{"capabilities", "claude-policy", "consoleviews", "identity", "liveingest"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"voice", "finops"} {
		if p.Active(name) {
			t.Errorf("%s runs because liveingest is selected", name)
		}
	}
}

// Voice is Engineer's and FinOps Business's (U5): turning voice on runs
// voice and governance, never FinOps, so an Engineer server runs voice from its first boot.
func TestVoiceRunsWithoutFinops(t *testing.T) {
	p, err := resolveModuleProfile([]string{"voice"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Active("voice") || !p.Active("governance") {
		t.Fatalf("voice selected: voice %t, governance %t; want both running", p.Active("voice"), p.Active("governance"))
	}
	if p.Active("finops") {
		t.Fatal("selecting voice runs FinOps, a Business module")
	}
}

// A gate built before the live profile asks every module running until boot binds it, and
// then follows the profile.
func TestModuleActivityFollowsTheBoundProfile(t *testing.T) {
	var unbound *moduleActivity
	if !unbound.runs("finops") || !(&moduleActivity{}).runs("finops") {
		t.Fatal("an unbound activity says a module is off")
	}
	set := moduleSet{activity: &moduleActivity{}}
	set.bindActivity(func(m string) bool { return m != "finops" })
	if set.activity.runs("finops") || !set.activity.runs("voice") {
		t.Fatal("the bound activity does not follow the profile")
	}
}

// Enabling an optional Community module (such as ocr or claude-agents) before upgrading to
// Engineer or Business must never block additive first-day commercial module auto-enablement,
// while explicit edits to paid or standard modules are still respected.
func TestModuleProfileLicensedModulesAddAfterCommunityExtrasLikeOCR(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.freshInstallModules = func(licensed string) []string {
		if license.EditionCovers(licensed, license.EditionEngineer) {
			return []string{"inventory", "models", "security"}
		}
		return nil
	}

	standard := standardModuleSelection()
	withOCR := append(slices.Clone(standard), "ocr")
	for _, edition := range []string{license.EditionEngineer, license.EditionBusiness} {
		got := licensedModulesToAdd(withOCR, edition)
		if !slices.Equal(got, []string{"inventory", "models", "security"}) {
			t.Fatalf("licensedModulesToAdd(standard+ocr, %s) = %v, want [inventory models security]", edition, got)
		}
	}
	withBothCommunityExtras := append(slices.Clone(withOCR), "claude-agents")
	if got := licensedModulesToAdd(withBothCommunityExtras, license.EditionEngineer); !slices.Equal(got, []string{"inventory", "models", "security"}) {
		t.Fatalf("licensedModulesToAdd(standard+ocr+claude-agents, engineer) = %v, want [inventory models security]", got)
	}
	// Paid module customizations and trimmed standard modules are still respected.
	withPaidCustom := append(slices.Clone(withOCR), "finops")
	if got := licensedModulesToAdd(withPaidCustom, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a paid customization was added to: %v", got)
	}
	trimmedStandard := slices.DeleteFunc(slices.Clone(withOCR), func(n string) bool { return n == "documents" })
	if got := licensedModulesToAdd(trimmedStandard, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a trimmed standard selection was added to: %v", got)
	}
	alreadyApplied := append(slices.Clone(withOCR), "inventory")
	if got := licensedModulesToAdd(alreadyApplied, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a selection with paid first-day modules already applied was added to: %v", got)
	}
}

// Scenario 4, 5, and 6: an unlicensed store whose default selection was saved by 1.0.0-1.0.3
// (today's standard plus capabilities, claude-policy, eventing, and skills) receives the
// remaining Engineer first-day modules when licensed, while keeping those four. Customized
// selections and already-licensed paid 1.0.0 stores are never modified.
func TestModuleProfileLicensedModulesAddFor100To103DefaultSelection(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	engineerAll := []string{
		"accessmap", "capabilities", "claude-policy", "evals", "eventing",
		"health", "inventory", "knowledge", "models", "notify",
		"sandbox", "security", "skills", "sourcescope", "voice",
	}
	thisEdition.freshInstallModules = func(licensed string) []string {
		if license.EditionCovers(licensed, license.EditionEngineer) {
			return engineerAll
		}
		return nil
	}

	// Exact default selection saved by Community 1.0.0..1.0.3 (olivaresai/olivares tags 1.0.0..1.0.3).
	saved100To103 := []string{
		"capabilities", "claude-policy", "consoleviews", "documents", "eventing",
		"gitpublish", "identity", "liveingest", "observability", "skills",
	}
	wantAdded := []string{
		"accessmap", "evals", "health", "inventory", "knowledge",
		"models", "notify", "sandbox", "security", "sourcescope", "voice",
	}

	for _, edition := range []string{license.EditionEngineer, license.EditionBusiness} {
		got := licensedModulesToAdd(saved100To103, edition)
		if !slices.Equal(got, wantAdded) {
			t.Fatalf("licensedModulesToAdd(1.0.0-1.0.3 default, %s) = %v, want %v", edition, got, wantAdded)
		}
	}
	withCommunityExtras := append(slices.Clone(saved100To103), "ocr", "claude-agents")
	if got := licensedModulesToAdd(withCommunityExtras, license.EditionEngineer); !slices.Equal(got, wantAdded) {
		t.Fatalf("licensedModulesToAdd(1.0.0-1.0.3 default+community extras, engineer) = %v, want %v", got, wantAdded)
	}
	if got := licensedModulesToAdd(saved100To103, license.EditionCommunity); len(got) != 0 {
		t.Fatalf("licensedModulesToAdd(1.0.0-1.0.3 default, community) = %v, want empty", got)
	}

	// Scenario 5: administrator customizations to a 1.0.0-1.0.3 store are preserved untouched.
	withPaidCustom := append(slices.Clone(saved100To103), "finops")
	if got := licensedModulesToAdd(withPaidCustom, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("customized 1.0.0-1.0.3 selection (+finops) was added to: %v", got)
	}
	trimmedEventing := slices.DeleteFunc(slices.Clone(saved100To103), func(n string) bool { return n == "eventing" })
	if got := licensedModulesToAdd(trimmedEventing, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("customized 1.0.0-1.0.3 selection (-eventing) was added to: %v", got)
	}
	trimmedStandard := slices.DeleteFunc(slices.Clone(saved100To103), func(n string) bool { return n == "documents" })
	if got := licensedModulesToAdd(trimmedStandard, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("customized 1.0.0-1.0.3 selection (-documents) was added to: %v", got)
	}

	// Scenario 6: a paid 1.0.0 store already holding the full Engineer selection keeps it unchanged.
	paid100 := append(slices.Clone(saved100To103), wantAdded...)
	if got := licensedModulesToAdd(paid100, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("paid 1.0.0 selection was added to: %v", got)
	}
}
