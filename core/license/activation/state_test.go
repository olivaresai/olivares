// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteEditionSwitchStatusHardening(t *testing.T) {
	now := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	st := EditionSwitchStatus{
		Phase:     SwitchPhaseChecking,
		Edition:   "business",
		UpdatedAt: now,
		Message:   "checking",
	}

	t.Run("missing public directory is refused and not created (SP-7)", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := WriteEditionSwitchStatus(dataDir, st); err == nil {
			t.Fatal("expected error when public/ is missing")
		}
		if _, err := os.Lstat(filepath.Join(dataDir, PublicSubdir)); !os.IsNotExist(err) {
			t.Fatalf("SP-7 violation: WriteEditionSwitchStatus created public/: %v", err)
		}
	})

	t.Run("symlink public pointing outside dataDir is refused", func(t *testing.T) {
		dataDir := t.TempDir()
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dataDir, PublicSubdir)); err != nil {
			t.Fatal(err)
		}
		if err := WriteEditionSwitchStatus(dataDir, st); err == nil {
			t.Fatal("expected error when public is a symlink outside dataDir")
		}
		entries, err := os.ReadDir(outside)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("symlink escape wrote %d entries into outside dir", len(entries))
		}
	})

	t.Run("symlink public pointing inside dataDir is refused", func(t *testing.T) {
		dataDir := t.TempDir()
		sibling := filepath.Join(dataDir, "other")
		if err := os.Mkdir(sibling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sibling, filepath.Join(dataDir, PublicSubdir)); err != nil {
			t.Fatal(err)
		}
		if err := WriteEditionSwitchStatus(dataDir, st); err == nil {
			t.Fatal("expected error when public is a symlink inside dataDir")
		}
		entries, err := os.ReadDir(sibling)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("symlink wrote %d entries into sibling dir", len(entries))
		}
	})

	t.Run("symlink edition-switch.status is replaced without modifying external target", func(t *testing.T) {
		dataDir := t.TempDir()
		pubDir := filepath.Join(dataDir, PublicSubdir)
		if err := os.Mkdir(pubDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "victim")
		if err := os.WriteFile(outside, []byte("untouched\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(pubDir, EditionSwitchStatusFile)
		if err := os.Symlink(outside, dst); err != nil {
			t.Fatal(err)
		}
		if err := WriteEditionSwitchStatus(dataDir, st); err != nil {
			t.Fatalf("WriteEditionSwitchStatus failed: %v", err)
		}
		gotOutside, err := os.ReadFile(outside)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotOutside) != "untouched\n" {
			t.Fatalf("external symlink target was modified: %q", string(gotOutside))
		}
		info, err := os.Lstat(dst)
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("expected replaced status file to be regular, got mode %v", info.Mode())
		}
		got := ReadEditionSwitchStatus(dataDir)
		if got == nil || got.Phase != SwitchPhaseChecking || got.Edition != "business" {
			t.Fatalf("ReadEditionSwitchStatus = %+v, want checking/business", got)
		}
	})
}
