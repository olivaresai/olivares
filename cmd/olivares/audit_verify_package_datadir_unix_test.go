// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

func TestAuditVerifyAsRootHandsOverSQLiteSidecarsToDataDirOwner(t *testing.T) {
	host := t.TempDir()
	pkgDir := filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(pkgDir, 0o750); err != nil {
		t.Fatal(err)
	}
	tenant := seedVerifiedAuditInstall(t, pkgDir)
	stubPackageHostPaths(t, filepath.Join(host, "absent.env"), pkgDir, nil)

	t.Chdir(t.TempDir())
	t.Setenv("HOME", filepath.Join(host, "root-home"))
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")

	given := map[string][2]int{}
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot: func() bool { return true },
		DirOwner: func(d string) (int, int, error) {
			if d == pkgDir {
				return 64042, 64043, nil
			}
			return dataowner.DirAccount(d)
		},
		Give: func(_ *os.Root, name string, uid, gid int) error {
			given[name] = [2]int{uid, gid}
			return nil
		},
	}))

	before := snapshotDirEntries(t, pkgDir)
	out, err := runAuditVerifyCLI(t, "--tenant", tenant.String(), "--strict")
	assertAuditVerifyOK(t, out, err)
	assertDirUnchanged(t, pkgDir, before)

	after := snapshotDirEntries(t, pkgDir)
	for rel := range after {
		if _, existed := before[rel]; existed {
			continue
		}
		got, ok := given[rel]
		if !ok {
			t.Errorf("sudo olivares audit verify left newly created %q without handing ownership to data-dir owner", rel)
			continue
		}
		if got != [2]int{64042, 64043} {
			t.Errorf("handed %q to %v, want [64042 64043]", rel, got)
		}
	}
}

func TestAuditVerifyByNonOwnerNonRootRefusesBeforeOpeningSQLite(t *testing.T) {
	host := t.TempDir()
	pkgDir := filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tenant := seedVerifiedAuditInstall(t, pkgDir)
	stubPackageHostPaths(t, filepath.Join(host, "absent.env"), pkgDir, nil)

	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")

	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	}))

	before := snapshotDirEntries(t, pkgDir)
	_, err := runAuditVerifyCLI(t, "--tenant", tenant.String(), "--strict")
	if err == nil {
		t.Fatal("expected refusal for non-owner non-root account")
	}
	if got := exitcode.From(err); got != exitcode.Usage {
		t.Errorf("exit = %d, want %d (Usage): %v", got, exitcode.Usage, err)
	}
	if !strings.Contains(err.Error(), "sudo -u '#64042'") {
		t.Errorf("refusal must name the data-dir owner command, got: %v", err)
	}
	after := snapshotDirEntries(t, pkgDir)
	if len(after) != len(before) {
		t.Errorf("refused audit verify changed directory entries: before=%d after=%d", len(before), len(after))
	}
}
