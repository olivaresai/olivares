// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A boot points the root of every confined child's temporary directory at <data>/tool-tmp, for the whole process. Once
// its engine closed, or its boot failed, a child the process starts afterwards (another engine's, a tool probe's, the
// next test's) makes its directory elsewhere: that data directory may be removed at that very moment, and a directory
// made in it while it goes leaves it «not empty» (a test's t.TempDir cleanup: «unlinkat …: directory not empty»).
func TestAClosedEngineLeavesNoChildTempRootInItsDataDirectory(t *testing.T) {
	for _, serve := range []bool{false, true} {
		dir := t.TempDir()
		prepareCompositionTestBoot(t)
		eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", ServeMode: serve,
			Logger: discardLogger()})
		if err != nil {
			t.Fatalf("boot (serve %v): %v", serve, err)
		}
		if err := eng.Close(); err != nil {
			t.Fatalf("close (serve %v): %v", serve, err)
		}
		childTempOutside(t, dir)
	}
}

// A boot that fails after it set the root releases it as Close would: the hook enforcement configuration is read after
// the sources are bound, where the root is set.
func TestAFailedBootLeavesNoChildTempRootInItsDataDirectory(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "hook-pep.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_HOOK_PEP_CONFIG", bad)
	dir := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", ServeMode: true,
		Logger: discardLogger()})
	if eng != nil || err == nil {
		t.Fatalf("boot with a malformed hook config = engine:%v err:%v, want nil engine and the refusal", eng, err)
	}
	childTempOutside(t, dir)
}

// childTempOutside makes one confined child's temporary directory, as a child the process starts now would, and fails
// when it is inside dataDir.
func childTempOutside(t *testing.T, dataDir string) {
	t.Helper()
	child, err := confine.ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	defer confine.RemoveChildTemp(child)
	if rel, err := filepath.Rel(dataDir, child); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("a child started after its engine ended made its temporary directory %s inside that engine's data directory %s",
			child, dataDir)
	}
}
