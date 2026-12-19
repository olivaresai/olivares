// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A console restore unpacks the bundle in a working folder of its own beside the bundle, in the
// backup directory, private (0700), never in /tmp when the engine's TMPDIR is not set, and
// leaves nothing there.
func TestConsoleRestoreWorksInTheBackupDirectory(t *testing.T) {
	t.Setenv("TMPDIR", "")
	bundle, _ := buildTestBundle(t)
	backups := filepath.Dir(bundle)
	var seen []string
	var modes []os.FileMode
	consoleRestoreAtBoundary = func(stage, _ string) {
		if stage != "preserved" {
			return
		}
		matches, _ := filepath.Glob(filepath.Join(backups, drRestoreScratchPrefix+"*"))
		seen = append(seen, matches...)
		for _, m := range matches {
			if info, err := os.Lstat(m); err == nil {
				modes = append(modes, info.Mode())
			}
		}
	}
	t.Cleanup(func() { consoleRestoreAtBoundary = nil })
	job, dataDir, _, _ := runConsoleRestoreBundle(t, bundle, false, false)
	if job.Status != drJobCompleted {
		t.Fatalf("restore job: status=%q phase=%q error=%q", job.Status, job.Phase, job.Error)
	}
	if len(seen) != 1 || len(modes) != 1 || !modes[0].IsDir() || modes[0].Perm() != 0o700 {
		t.Fatalf("working folders in the backup directory during the restore: %v %v, want one private folder", seen, modes)
	}
	if left, _ := filepath.Glob(filepath.Join(backups, drRestoreScratchPrefix+"*")); len(left) != 0 {
		t.Fatalf("the restore left %v", left)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, "backups")); !os.IsNotExist(err) {
		t.Fatalf("the restore made a backup directory in the data directory: %v", err)
	}
}

// With TMPDIR set in the engine's service environment, the working folder is made there.
func TestConsoleRestoreWorksInTheEnginesTMPDIR(t *testing.T) {
	chosen := t.TempDir()
	t.Setenv("TMPDIR", chosen)
	var seen []string
	consoleRestoreAtBoundary = func(stage, dataDir string) {
		if stage == "preserved" {
			seen, _ = filepath.Glob(filepath.Join(chosen, drRestoreScratchPrefix+"*"))
		}
	}
	t.Cleanup(func() { consoleRestoreAtBoundary = nil })
	bundle, _ := buildTestBundle(t)
	job, _, _, _ := runConsoleRestoreBundle(t, bundle, false, false)
	if job.Status != drJobCompleted {
		t.Fatalf("restore job: status=%q phase=%q error=%q", job.Status, job.Phase, job.Error)
	}
	if len(seen) != 1 {
		t.Fatalf("working folders in TMPDIR during the restore: %v, want one", seen)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(bundle), drRestoreScratchPrefix+"*")); len(left) != 0 {
		t.Fatalf("with TMPDIR set the restore wrote in the backup directory: %v", left)
	}
}

// The folders an engine that crashed left in its backup directory are removed when the engine
// starts again: those named olivares-dr-<kind>-<digits>, which nobody else uses. A folder
// another process still holds stays, and so do folders the engine did not make: the backup
// directory may be shared with other backups, so manifest-20261217 may be someone else's, and
// what an engine before 1.0.4 left (manifest-*, host-trees-*, dr-restore-*) is the
// administrator's to delete. The Backups list never shows a folder, whatever its name.
func TestBackupDirectoryScratchACrashLeftIsRemovedAndNeverListed(t *testing.T) {
	dataDir := t.TempDir()
	backups := filepath.Join(dataDir, "backups")
	old := time.Now().Add(-2 * time.Hour)
	left := []string{"olivares-dr-manifest-123", "olivares-dr-host-trees-456", "olivares-dr-restore-789", "olivares-dr-console-pg-12"}
	kept := []string{"olivares-dr-restore-999", "manifest-20261217", "host-trees-456", "dr-restore-789", "dr-console-pg-12", "folder.drbundle", "notes"}
	for _, name := range append(append([]string{}, left...), kept...) {
		if err := os.MkdirAll(filepath.Join(backups, name, "files"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(backups, name, "files", "theirs"), []byte("theirs"), 0o600); err != nil {
			t.Fatal(err)
		}
		if name != "olivares-dr-restore-999" { // made a moment ago: its process may not hold it yet
			if err := os.Chtimes(filepath.Join(backups, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(backups, "olivares-2026-12-17.drbundle"), []byte("bundle"), 0o600); err != nil {
		t.Fatal(err)
	}

	files, err := listBundleFiles([]string{backups})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].entry.Name() != "olivares-2026-12-17.drbundle" {
		var names []string
		for _, f := range files {
			names = append(names, f.entry.Name())
		}
		t.Fatalf("the Backups list shows %v, want the bundle alone", names)
	}

	newDRService(DRConfig{DataDir: dataDir, EngineKind: "sqlite"})
	for _, name := range left {
		if _, err := os.Lstat(filepath.Join(backups, name)); !os.IsNotExist(err) {
			t.Errorf("%s, left by a crash, is still there (%v)", name, err)
		}
	}
	for _, name := range kept {
		if _, err := os.Lstat(filepath.Join(backups, name, "files", "theirs")); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(backups, "olivares-2026-12-17.drbundle")); err != nil {
		t.Errorf("the bundle was removed: %v", err)
	}
}

// A console restore removes, beside its bundle, an old working folder of its own that a crash
// left (olivares-dr-restore-<digits>, nobody holds it) and nothing else: a folder such as
// manifest-20261217 or dr-restore-20261217, in a backup directory shared with other backups,
// keeps what it holds.
func TestAConsoleRestoreLeavesFoldersItDidNotMake(t *testing.T) {
	t.Setenv("TMPDIR", "")
	bundle, _ := buildTestBundle(t)
	backups := filepath.Dir(bundle)
	old := time.Now().Add(-2 * time.Hour)
	ours := filepath.Join(backups, drRestoreScratchPrefix+"4242")
	theirs := []string{"manifest-20261217", "dr-restore-20261217", "host-trees-20261217"}
	for _, dir := range append([]string{ours}, theirs...) {
		dir = filepath.Join(backups, filepath.Base(dir))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "theirs"), []byte("theirs"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	job, _, _, _ := runConsoleRestoreBundle(t, bundle, false, false)
	if job.Status != drJobCompleted {
		t.Fatalf("restore job: status=%q phase=%q error=%q", job.Status, job.Phase, job.Error)
	}
	if _, err := os.Lstat(ours); !os.IsNotExist(err) {
		t.Fatalf("the working folder a crashed restore left is still there (%v)", err)
	}
	for _, name := range theirs {
		if _, err := os.Lstat(filepath.Join(backups, name, "theirs")); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

// What a console restore needs in its working folder: the bundle and the store it verifies.
func TestConsoleRestoreNeedIsTheBundleAndItsStore(t *testing.T) {
	bundle, _ := buildTestBundle(t)
	need, err := consoleRestoreNeed(bundle)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if need <= uint64(info.Size()) {
		t.Fatalf("need %d, want more than the bundle's %d bytes (its store too)", need, info.Size())
	}
	if _, err := consoleRestoreNeed(filepath.Join(t.TempDir(), "missing.drbundle")); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("a missing bundle = %v", err)
	}
}
