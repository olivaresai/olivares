// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// These tests set thisEdition in place and restore it in t.Cleanup, so none of them may
// call t.Parallel.

// A new installation runs the standard selection, and an edition may add the read-only
// modules whose page would otherwise open on «Turn on» (the Inventory of an Engineer
// install). The edition names them through one port, which is told the edition the loaded
// license entitles; the selection stays a closed, sorted set of catalog modules, and a
// name the catalog does not hold is dropped, not an error that stops a first boot.
func TestAFreshInstallationRunsTheStandardSelectionPlusWhatTheEditionNames(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })

	thisEdition.freshInstallModules = nil
	if got, want := freshModuleSelection("business"), standardModuleSelection(); !slices.Equal(got, want) {
		t.Fatalf("with no edition port the selection = %v, want the standard %v", got, want)
	}

	var asked []string
	thisEdition.freshInstallModules = func(licensed string) []string {
		asked = append(asked, licensed)
		return []string{"inventory", "observability", "no-such-module", "inventory"}
	}
	got := freshModuleSelection("engineer")
	if !slices.Equal(asked, []string{"engineer"}) {
		t.Fatalf("the port was asked %v, want the licensed edition once", asked)
	}
	if !slices.Contains(got, "inventory") {
		t.Fatalf("the edition's module is not selected: %v", got)
	}
	if slices.Contains(got, "no-such-module") {
		t.Fatalf("a name the catalog does not hold was kept: %v", got)
	}
	for _, ns := range standardModuleSelection() {
		if !slices.Contains(got, ns) {
			t.Errorf("standard module %s left the fresh selection: %v", ns, got)
		}
	}
	if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Fatalf("the selection must be sorted and free of repeats: %v", got)
	}
	if _, err := resolveModuleProfile(got); err != nil {
		t.Fatalf("the fresh selection does not resolve: %v", err)
	}
}

// The first boot asks the port at the edition the license the binary resolves entitles
// (the same precedence boot uses: flag, environment, the data directory's file): none is
// Community, a live one is what it entitles. A build with no port never reads a license.
func TestTheFreshSelectionIsAskedAtTheEditionTheLicenceEntitles(t *testing.T) {
	if !license.HasDevKey {
		t.Skip("this build ships no dev signing key")
	}
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	var asked []string
	thisEdition.freshInstallModules = func(licensed string) []string {
		asked = append(asked, licensed)
		return nil
	}
	none := func(string) string { return "" }

	dir := t.TempDir()
	if got := licensedEditionAt(dir, "", none); got != license.EditionCommunity {
		t.Fatalf("no license entitles %q, want community", got)
	}
	_ = freshModuleSelectionAt(dir, "", none)
	if !slices.Equal(asked, []string{license.EditionCommunity}) {
		t.Fatalf("an unlicensed first boot asked the port at %v, want community", asked)
	}

	blob, err := license.Sign(license.Claims{
		Licensee: "fresh-boot", Plan: "business", IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(24 * time.Hour),
	}, license.DevPrivateKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(licenseDataDirPath(dir), []byte(blob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	asked = nil
	if got := licensedEditionAt(dir, "", none); got != license.EditionBusiness {
		t.Fatalf("a live flat license entitles %q, want business", got)
	}
	_ = freshModuleSelectionAt(dir, "", none)
	if !slices.Equal(asked, []string{license.EditionBusiness}) {
		t.Fatalf("a licensed first boot asked the port at %v, want business", asked)
	}

	thisEdition.freshInstallModules = nil
	asked = nil
	if got, want := freshModuleSelectionAt(t.TempDir(), "", none), standardModuleSelection(); !slices.Equal(got, want) || len(asked) != 0 {
		t.Fatalf("a build with no port changed the selection or asked: %v %v", got, asked)
	}
}

// A license applied later reaches an installation that is still on the default selection:
// the edition's modules are added then, and only then. A selection an administrator changed
// keeps what they chose, and a module already selected is not added twice.
func TestALicenseAppliedToTheDefaultSelectionAddsTheEditionModules(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.freshInstallModules = func(licensed string) []string {
		if licensed == license.EditionEngineer || licensed == license.EditionBusiness {
			return []string{"inventory"}
		}
		return nil
	}
	standard := standardModuleSelection()

	if got := licensedModulesToAdd(standard, license.EditionEngineer); !slices.Equal(got, []string{"inventory"}) {
		t.Fatalf("the default selection under an Engineer license adds %v, want inventory", got)
	}
	if got := licensedModulesToAdd(standard, license.EditionCommunity); len(got) != 0 {
		t.Fatalf("an unlicensed apply added %v", got)
	}
	changed := append(slices.Clone(standard), "finops")
	if got := licensedModulesToAdd(changed, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a selection the administrator changed was added to: %v", got)
	}
	trimmed := slices.DeleteFunc(slices.Clone(standard), func(n string) bool { return n == "documents" })
	if got := licensedModulesToAdd(trimmed, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a selection the administrator trimmed was added to: %v", got)
	}
	already := append(slices.Clone(standard), "inventory")
	if got := licensedModulesToAdd(already, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a module already selected was added again: %v", got)
	}
	thisEdition.freshInstallModules = nil
	if got := licensedModulesToAdd(standard, license.EditionEngineer); len(got) != 0 {
		t.Fatalf("a build with no port added %v", got)
	}
}

// Installing and removing a license tell the engine what it now entitles, after the swap,
// so the module selection can follow it; the engine itself gates nothing here.
func TestApplyingALicenseTellsTheEngineWhatItEntitles(t *testing.T) {
	if !license.HasDevKey {
		t.Skip("this build ships no dev signing key")
	}
	svc, _, _ := newTestLicenseService(t)
	var told []string
	svc.afterApply = func(_ context.Context, licensed string) { told = append(told, licensed) }

	blob, err := license.Sign(license.Claims{
		Licensee: "apply", Plan: "business", IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(24 * time.Hour),
	}, license.DevPrivateKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallLicense(context.Background(), blob, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(told, []string{license.EditionBusiness}) {
		t.Fatalf("an install told the engine %v, want business", told)
	}
	told = nil
	if _, err := svc.UninstallLicense(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(told, []string{license.EditionCommunity}) {
		t.Fatalf("a removal told the engine %v, want community", told)
	}
}
