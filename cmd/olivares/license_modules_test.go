// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// withEditionModules makes this build name names for a license that covers Engineer, as the
// licensed build does.
func withEditionModules(t *testing.T, names ...string) {
	t.Helper()
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.freshInstallModules = func(licensed string) []string {
		if license.EditionCovers(licensed, license.EditionEngineer) {
			return names
		}
		return nil
	}
}

// installEngineerLicense puts a live Engineer license in dir, as `olivares license install` does.
// It covers no add-on, so no module runs because an add-on needs it.
func installEngineerLicense(t *testing.T, dir string) {
	t.Helper()
	now := time.Now()
	blob := editionSurfaceCredential(t, "self_hosted.engineer", now.Add(-time.Hour), now.Add(30*24*time.Hour))
	if err := os.WriteFile(licenseDataDirPath(dir), []byte(blob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// startServer starts the server on dir as serve does, up to its first listener and through the
// one restart it may ask for before it, and names the catalog modules it runs then.
func startServer(t *testing.T, dir string) (running []string, p *productSettings, stop func()) {
	t.Helper()
	ctx := context.Background()
	for start := 1; ; start++ {
		eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: discardLogger(), ApplyModuleProfile: true})
		if err != nil {
			t.Fatalf("boot: %v", err)
		}
		stop = func() { _ = eng.Close() }
		err = reconcileBeforeServing(ctx, eng, discardLogger())
		if err == nil {
			return eng.moduleProfile.ActiveNames(), newProductSettings(eng.store, dir), stop
		}
		stop()
		var restart *selfRestartError
		if !errors.As(err, &restart) || start > 1 {
			t.Fatalf("start %d: %v", start, err)
		}
	}
}

// The documented file route on a server that already ran without a license: `olivares license
// install` and a restart. The modules of the edition run from that start, and one that an
// administrator turns off afterwards stays off through every later start, license or not.
func TestALicenseInstalledWhileTheServerIsStoppedTurnsOnTheEditionModules(t *testing.T) {
	if !license.HasDevKey {
		t.Skip("this build ships no dev signing key")
	}
	prepareCompositionTestBoot(t)
	withEditionModules(t, "inventory", "models")
	dir := t.TempDir()

	running, _, stop := startServer(t, dir)
	stop()
	if slices.Contains(running, "inventory") || slices.Contains(running, "models") {
		t.Fatalf("without a license the server runs %v", running)
	}

	installEngineerLicense(t, dir)
	running, p, stop := startServer(t, dir)
	if !slices.Contains(running, "inventory") || !slices.Contains(running, "models") {
		stop()
		t.Fatalf("the first start with the license runs %v, want inventory and models too", running)
	}
	off := slices.DeleteFunc(recordedSelection(t, p), func(name string) bool { return name == "inventory" || name == "models" })
	err := p.writeModules(context.Background(), operator(t), "deployment.settings.modules", off)
	stop()
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []string{"a restart", "a start without the license", "a start with the license again"} {
		switch step {
		case "a start without the license":
			if err := os.Remove(licenseDataDirPath(dir)); err != nil {
				t.Fatal(err)
			}
		case "a start with the license again":
			installEngineerLicense(t, dir)
		}
		running, _, stop := startServer(t, dir)
		stop()
		if slices.Contains(running, "inventory") || slices.Contains(running, "models") {
			t.Fatalf("%s turned on what the administrator turned off: %v", step, running)
		}
	}
}

// What the selection is given, and when: each edition gives its own modules once.
func TestAnEditionGivesTheSelectionItsModulesOnce(t *testing.T) {
	withEditionModules(t, "inventory", "models")
	standard := standardModuleSelection()
	trimmed := slices.DeleteFunc(slices.Clone(standard), func(name string) bool { return name == "documents" })
	for _, tc := range []struct {
		name, offered, licensed string
		selected, added         []string
		wantOffered             string
	}{
		{"the first license", "community", "engineer", standard, []string{"inventory", "models"}, "engineer"},
		{"a Community module turned off is no answer about the edition's", "community", "engineer", trimmed, []string{"inventory", "models"}, "engineer"},
		{"one already selected", "community", "business", append(slices.Clone(standard), "models"), []string{"inventory"}, "business"},
		{"a renewal", "engineer", "engineer", standard, nil, "engineer"},
		{"a higher edition with the same modules", "engineer", "business", standard, nil, "business"},
		{"a lapse", "engineer", "community", standard, nil, "engineer"},
		{"no license yet", "", "community", standard, nil, "community"},
		{"a record from before, still the default", "", "engineer", standard, []string{"inventory", "models"}, "engineer"},
		{"a record from before that an administrator changed", "", "engineer", trimmed, nil, "engineer"},
		{"nobody read the license", "", "", standard, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := productSettingsDoc{ModulesOfferedAt: tc.offered, Modules: &moduleSelectionDoc{Version: moduleProfileVersion, Selected: slices.Clone(tc.selected)}}
			added, changed := doc.offerEditionModules(tc.licensed)
			if !slices.Equal(added, tc.added) || doc.ModulesOfferedAt != tc.wantOffered {
				t.Fatalf("added %v at %q, want %v at %q", added, doc.ModulesOfferedAt, tc.added, tc.wantOffered)
			}
			if want := sortedUnion(tc.selected, tc.added); !slices.Equal(doc.Modules.Selected, want) {
				t.Fatalf("selection %v, want %v", doc.Modules.Selected, want)
			}
			if changed != (tc.offered != tc.wantOffered) {
				t.Fatalf("changed = %v from %q to %q", changed, tc.offered, tc.wantOffered)
			}
		})
	}

	// The Community build runs none of them, so it leaves them to the licensed build's first start.
	thisEdition.freshInstallModules = nil
	doc := productSettingsDoc{Modules: &moduleSelectionDoc{Version: moduleProfileVersion, Selected: slices.Clone(standard)}}
	if added, _ := doc.offerEditionModules(license.EditionBusiness); len(added) != 0 || doc.ModulesOfferedAt != license.EditionCommunity {
		t.Fatalf("the Community build added %v and recorded %q", added, doc.ModulesOfferedAt)
	}
}

// A license applied to a server in use stops no session: the modules the running engine can
// follow turn on now, and the one it only builds at a start is selected for the next.
func TestALicenseAppliedWhileSessionsRunTurnsOnWhatNeedsNoRestart(t *testing.T) {
	withEditionModules(t, "eventing", "inventory")
	_, p := bootForSettings(t)
	ctx := context.Background()
	if err := p.writeModulesOffered(ctx, operator(t), "test.modules", standardModuleSelection(), license.EditionCommunity); err != nil {
		t.Fatal(err)
	}
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	restarts := 0
	svc := moduleSelectionService{settings: p, running: live.Load(), live: live, log: discardLogger(),
		restart:  func(string) error { restarts++; return nil },
		sessions: func() int { return 1 },
		apply: func(context.Context) error {
			want := mustProfile(t, recordedSelection(t, p))
			if bound := bootBoundChange(live.Load(), want); len(bound) > 0 {
				return fmt.Errorf("%w: %v", errBootBound, bound)
			}
			live.p.Store(&want)
			return nil
		},
		applyNow: func(context.Context) error {
			now := followNow(live.Load(), mustProfile(t, recordedSelection(t, p)))
			live.p.Store(&now)
			return nil
		}}

	followLicense(svc, discardLogger())(ctx, license.EditionEngineer)

	if !live.Active("inventory") || live.Active("eventing") || restarts != 0 {
		t.Fatalf("running %v after %d restarts, want inventory on, eventing waiting and no restart", live.Load().ActiveNames(), restarts)
	}
	if got := recordedSelection(t, p); !slices.Contains(got, "inventory") || !slices.Contains(got, "eventing") {
		t.Fatalf("recorded selection %v, want both for the next start", got)
	}
	doc, _, err := p.load(ctx)
	if err != nil || doc.ModulesOfferedAt != license.EditionEngineer {
		t.Fatalf("recorded %q, %v; want engineer", doc.ModulesOfferedAt, err)
	}
}

// withBusinessPorts makes this build name modules as the licensed build does: some for
// Engineer, one more for Business, and those of its first Business activation.
func withBusinessPorts(t *testing.T) {
	t.Helper()
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.freshInstallModules = func(licensed string) []string {
		var names []string
		if license.EditionCovers(licensed, license.EditionEngineer) {
			names = append(names, "eventing", "inventory", "skills")
		}
		if license.EditionCovers(licensed, license.EditionBusiness) {
			names = append(names, "siemforward")
		}
		return names
	}
	thisEdition.activationDefaults = func(before, after *ActivationManifest) []string {
		if (before == nil || len(before.Modules) == 0) && len(after.Modules) > 0 {
			return []string{"deploy", "inventory", "redteam"}
		}
		return nil
	}
}

// startReconciled is a start of the server licensed for edition over the settings p: it brings
// the record in step and leaves the restart it may ask for to the next call.
func startReconciled(t *testing.T, eng *engine, p *productSettings, edition string) {
	t.Helper()
	mods := &moduleReconcile{booted: eng.moduleProfile, licensed: edition, used: usedReturns()}
	err := reconcileSettings(context.Background(), p, mods, discardLogger())
	var restart *selfRestartError
	if err != nil && !errors.As(err, &restart) {
		t.Fatal(err)
	}
}

// A server that ran Community before the record said which edition its selection was offered
// (1.0.5 and earlier), then got a license: the first licensed start imports the activation,
// whose defaults widen the selection, and that is not an administrator's choice. Every module
// of the edition is selected, and one an administrator turns off afterwards stays off.
func TestTheFirstLicensedStartOfAnEarlierServerSelectsEveryEditionModule(t *testing.T) {
	standard := standardModuleSelection()
	engineer := []string{"eventing", "inventory", "skills"}
	business := []string{"deploy", "eventing", "inventory", "redteam", "siemforward", "skills"}
	trimmed := slices.DeleteFunc(slices.Clone(standard), func(name string) bool { return name == "documents" })
	for _, tc := range []struct {
		name, edition string
		before        []string
		addons        []string
		added         []string
	}{
		{"Business", license.EditionBusiness, standard, []string{"example"}, business},
		{"Business with an optional Community module on", license.EditionBusiness, append(slices.Clone(standard), "ocr"), []string{"example"}, business},
		{"Business over the selection 1.0.0 to 1.0.3 saved", license.EditionBusiness, published100To103ModuleSelection(), []string{"example"}, business},
		{"Engineer, whose license turns on no add-on", license.EditionEngineer, standard, nil, engineer},
		{"Business over a selection an administrator changed", license.EditionBusiness, trimmed, []string{"example"}, []string{"deploy", "inventory", "redteam"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withBusinessPorts(t)
			eng, p := bootForSettings(t)
			ctx := context.Background()
			if err := p.writeModules(ctx, operator(t), "test.modules", tc.before); err != nil {
				t.Fatal(err)
			}
			if tc.addons != nil {
				saveFile(t, p.dataDir, &ActivationManifest{Modules: tc.addons})
			}

			startReconciled(t, eng, p, tc.edition)
			if got, want := recordedSelection(t, p), sortedUnion(tc.before, tc.added); !slices.Equal(got, want) {
				t.Fatalf("the first licensed start selects %v, want %v", got, want)
			}

			off := slices.DeleteFunc(recordedSelection(t, p), func(name string) bool { return name == "skills" || name == "inventory" })
			if err := p.writeModules(ctx, operator(t), "test.modules", off); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				startReconciled(t, eng, p, tc.edition)
			}
			if got := recordedSelection(t, p); !slices.Equal(got, off) {
				t.Fatalf("a later start selects %v, want the administrator's %v", got, off)
			}
		})
	}
}

// 1.0.5 and 1.0.6 left a Business server without some of its modules, and 1.0.6 recorded that it
// had offered them. While no administrator has saved a selection (previews_hidden), what is
// missing is nobody's choice, so the next start selects it. A server that kept neither record,
// as every one installed before them, gets it while its selection is still the default one with
// what the activation added. One that an administrator changed is left as it is.
func TestAServerLeftWithoutItsEditionModulesGetsThemUnlessAnAdministratorChose(t *testing.T) {
	addons := []string{"deploy", "inventory", "redteam"}
	missing := []string{"eventing", "siemforward", "skills"}
	widened := sortedUnion(standardModuleSelection(), addons)
	without := func(name string) []string {
		return slices.DeleteFunc(slices.Clone(widened), func(s string) bool { return s == name })
	}
	for _, tc := range []struct {
		name, offered string
		untouched     bool
		licensed      string
		left, added   []string
	}{
		{"as 1.0.5 left it", "", true, license.EditionBusiness, widened, missing},
		{"as 1.0.6 left it", license.EditionBusiness, true, license.EditionBusiness, widened, missing},
		{"as 1.0.5 left one installed earlier", "", false, license.EditionBusiness, widened, missing},
		{"as 1.0.5 left one with an optional Community module on", "", false, license.EditionBusiness, sortedUnion(widened, []string{"ocr"}), missing},
		{"as 1.0.5 left one installed with 1.0.0 to 1.0.3", "", false, license.EditionBusiness, sortedUnion(published100To103ModuleSelection(), addons), []string{"siemforward"}},
		{"an administrator turned a Community module off on 1.0.5", "", false, license.EditionBusiness, without("documents"), nil},
		{"an administrator turned a module of the add-on off on 1.0.5", "", false, license.EditionBusiness, without("redteam"), nil},
		{"an administrator turned every module of the add-on off on 1.0.5", "", false, license.EditionBusiness, standardModuleSelection(), nil},
		{"an administrator saved it on 1.0.6", license.EditionBusiness, false, license.EditionBusiness, widened, nil},
		{"the license has lapsed", license.EditionBusiness, true, license.EditionCommunity, widened, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withBusinessPorts(t)
			eng, p := bootForSettings(t)
			if err := p.update(context.Background(), operator(t), "test.modules", nil, func(doc *productSettingsDoc) {
				doc.Activation = &ActivationManifest{Modules: []string{"example"}}
				doc.Modules = &moduleSelectionDoc{Version: moduleProfileVersion, Selected: slices.Clone(tc.left)}
				doc.ModulesOfferedAt, doc.PreviewsHidden, doc.ActivationDefaultsApplied = tc.offered, tc.untouched, true
			}); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				startReconciled(t, eng, p, tc.licensed)
				if got, want := recordedSelection(t, p), sortedUnion(tc.left, tc.added); !slices.Equal(got, want) {
					t.Fatalf("the next start selects %v, want %v", got, want)
				}
			}
		})
	}
}
