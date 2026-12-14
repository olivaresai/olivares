// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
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

// Pre-migration snapshots run during openStore before bindSources. Under SELinux enforcing,
// pg_dump runs in olivares_pgbackup_t, which reads <dataDir>/tool-tmp (olivares_tmp_t) and
// is denied search on /tmp/olv-tmp-* (olivares_engine_tmp_t). Verify boot sets the child
// temporary root inside <dataDir>/tool-tmp before snapshotPackageUpgradeWithSchema runs,
// and still releases it if the snapshot fails.
func TestPreMigrationSnapshotUsesChildTempRootInsideDataDir(t *testing.T) {
	dir := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{
		DataDir:   dir,
		Engine:    "sqlite",
		Version:   "test",
		ServeMode: true,
		Logger:    discardLogger(),
	})
	if err != nil {
		t.Fatalf("initial boot: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("initial close: %v", err)
	}

	req := filepath.Join(t.TempDir(), "upgrade-snapshot")
	if err := os.WriteFile(req, []byte("upgrade-snapshot.test-child-temp\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	wantRoot := filepath.Join(dir, "tool-tmp")
	var observedChild string
	sentinel := errors.New("stop after measuring child temp dir")
	prev := packageSnapshotSQLite
	t.Cleanup(func() { packageSnapshotSQLite = prev })
	packageSnapshotSQLite = func(_ context.Context, _, _ string) error {
		child, err := confine.ChildTempDir()
		if err != nil {
			return err
		}
		observedChild = child
		confine.RemoveChildTemp(child)
		return sentinel
	}

	eng2, err := boot(context.Background(), bootConfig{
		DataDir:                dir,
		Engine:                 "sqlite",
		Version:                "test",
		ServeMode:              true,
		upgradeSnapshotRequest: req,
		Logger:                 discardLogger(),
	})
	if eng2 != nil || !errors.Is(err, sentinel) {
		t.Fatalf("boot with snapshot hook = (eng=%v, err=%v), want nil engine and sentinel error", eng2, err)
	}
	rel, err := filepath.Rel(wantRoot, observedChild)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("pre-migration snapshot ChildTempDir() = %q, want under %q (otherwise pg_dump under olivares_pgbackup_t is denied search on /tmp/olv-tmp-*)", observedChild, wantRoot)
	}
	childTempOutside(t, dir)
}
