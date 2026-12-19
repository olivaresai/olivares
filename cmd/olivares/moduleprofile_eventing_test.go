// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestModuleProfileEventingDefaultPreservesExplicitSelection(t *testing.T) {
	t.Setenv(envKeyWrap, "")
	t.Setenv(envCommunicationActivation, "")
	t.Setenv(envCommunicationContentKeyringFile, "")
	t.Setenv(envCommunicationCursorKeyringFile, "")
	for _, tc := range []struct {
		name         string
		selected     []string
		explicit     bool
		wantEventing bool
	}{
		{name: "fresh", wantEventing: false},
		{name: "empty", selected: []string{}, explicit: true, wantEventing: false},
		{name: "saved", selected: []string{"identity"}, explicit: true, wantEventing: false},
		{name: "eventing-selected", selected: []string{"eventing"}, explicit: true, wantEventing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: version, Logger: discardLogger(), ApplyModuleProfile: true}
			if tc.explicit {
				if err := saveNodeModuleSelection(cfg.DataDir, tc.selected, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			for attempt := 0; attempt < 2; attempt++ {
				eng := reconcileModuleUpgradeEngine(t, cfg, startModuleUpgradeEngine(t, cfg))
				if eng.moduleProfile.Active("eventing") != tc.wantEventing {
					t.Errorf("boot %d eventing active=%t, want %t", attempt, eng.moduleProfile.Active("eventing"), tc.wantEventing)
				}
				if tc.explicit && !slices.Equal(recordedSelection(t, newProductSettings(eng.store, eng.dataDir)), tc.selected) {
					t.Error("persisted explicit selection changed")
				}
				// Fresh local SQLite custody activates the communication plane only when
				// eventing is selected and the build carries it (Engineer and above).
				if readiness := mustCompositionReadiness(t, eng); readiness.Effective != (tc.wantEventing && carriesWithheldModules()) {
					t.Errorf("boot %d readiness=%+v", attempt, readiness)
				}
				_ = eng.Close()
			}
		})
	}
	published := published26100ModuleSelection()
	if len(published) != 34 || !slices.Contains(published, "eventing") || slices.Contains(published, "skills") {
		t.Fatal("published module selection changed")
	}
}

// Scenario 3: a fresh Community SQLite installation keeps the four Engineer modules off,
// keeps communication_ready false, and creates neither local K3 keyring file on disk.
func TestCommunityFreshSQLiteCreatesNoLocalCommunicationKeyrings(t *testing.T) {
	if carriesWithheldModules() {
		t.Skip("community-only test: enterprise builds create local K3 keyrings on fresh SQLite init")
	}
	t.Setenv(envKeyWrap, "")
	t.Setenv(envCommunicationActivation, "")
	t.Setenv(envCommunicationContentKeyringFile, "")
	t.Setenv(envCommunicationCursorKeyringFile, "")

	dir := t.TempDir()
	cfg := bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: discardLogger(), ApplyModuleProfile: true}
	eng := reconcileModuleUpgradeEngine(t, cfg, startModuleUpgradeEngine(t, cfg))
	defer eng.Close()

	for _, ns := range []string{"capabilities", "claude-policy", "eventing", "skills"} {
		if eng.moduleProfile.Active(ns) {
			t.Errorf("fresh Community install activated Engineer module %s", ns)
		}
	}
	if readiness := mustCompositionReadiness(t, eng); readiness.Effective {
		t.Fatalf("fresh Community install readiness = %+v, want Effective=false", readiness)
	}
	for _, name := range []string{localCommunicationContentKeyFile, localCommunicationCursorKeyFile} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fresh Community install created %s (err=%v)", name, err)
		}
	}
}
