// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The first start of a paid edition prepares the store once. The licensed defaults write the
// activation file during that start, after bootModuleProfile built the modules from the file
// as it was; the modules the activation adds are not boot-bound, so the engine runs them
// before serving instead of restarting, which prepared the whole store a second time (6 to 9
// minutes without service on 4 GiB guests).
func TestReconcileBeforeServingAppliesLiveActivatedModulesWithoutDoubleBoot(t *testing.T) {
	prevEdition := thisEdition.name
	thisEdition.name = "enterprise"
	t.Cleanup(func() { thisEdition.name = prevEdition })

	prevActivationModules := thisEdition.activationModules
	thisEdition.activationModules = func(addon string) []string {
		switch addon {
		case "reporting":
			return []string{"reporting", "notify"}
		case "nis2incident":
			return []string{"compliance"}
		default:
			return nil
		}
	}
	t.Cleanup(func() { thisEdition.activationModules = prevActivationModules })

	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	// Simulate an existing Community node whose module-profile.json has only standard modules.
	if err := saveNodeModuleSelection(dir, standardModuleSelection(), productSettingsT); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(context.Background(), bootConfig{
		DataDir:            dir,
		Engine:             "sqlite",
		Version:            version,
		Logger:             discardLogger(),
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if eng.moduleProfile.Active("compliance") || eng.moduleProfile.Active("reporting") {
		t.Fatalf("precondition failed: booted profile unexpectedly already activated compliance/reporting: %v", eng.moduleProfile.ActiveNames())
	}

	// Simulate armLicensedDefaults writing enterprise-activation.json during boot after
	// bootModuleProfile already ran (so the node file is newer than the empty DB record).
	nis2Active := ActivationEntry{Addon: "nis2incident", Env: "OLIVARES_NIS2INCIDENT_CONFIG", Value: "/x/nis2.json", State: ActivationActive}
	saveFile(t, dir, activationWith(reportingActive, nis2Active))

	// reconcileBeforeServing must import the activation and apply the live module additions
	// without requesting a self-restart.
	if err := reconcileBeforeServing(context.Background(), eng, discardLogger()); err != nil {
		t.Fatalf("reconcileBeforeServing returned %v, want nil (no double boot)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, settingsRestartMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reconcileBeforeServing created restart marker %s: err=%v", settingsRestartMarker, err)
	}
	for _, wantMod := range []string{"compliance", "reporting", "notify"} {
		if !eng.moduleOn(wantMod) {
			t.Errorf("module %q is not active in live profile after reconcileBeforeServing", wantMod)
		}
		if !eng.moduleProfile.Active(wantMod) {
			t.Errorf("module %q is not active in eng.moduleProfile after reconcileBeforeServing", wantMod)
		}
		if eng.live != nil && !eng.live.Runs(wantMod) {
			t.Errorf("runtime is not running module %q after reconcileBeforeServing", wantMod)
		}
	}
}

// A change of a boot-bound module (eventing), which the running engine cannot follow, still
// restarts before serving.
func TestReconcileBeforeServingStillRestartsForBootBoundModuleChanges(t *testing.T) {
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	// Boot with boot-bound "eventing" explicitly selected.
	if err := saveNodeModuleSelection(dir, append(standardModuleSelection(), "eventing"), productSettingsT); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(context.Background(), bootConfig{
		DataDir:            dir,
		Engine:             "sqlite",
		Version:            version,
		Logger:             discardLogger(),
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Deployment settings record turns off boot-bound "eventing".
	p := newProductSettings(eng.store, dir)
	if err := p.writeModules(context.Background(), operator(t), "deployment.settings.modules", []string{"consoleviews"}); err != nil {
		t.Fatal(err)
	}

	var restart *selfRestartError
	err = reconcileBeforeServing(context.Background(), eng, discardLogger())
	if !errors.As(err, &restart) {
		t.Fatalf("boot-bound module change returned %v, want selfRestartError", err)
	}
}
