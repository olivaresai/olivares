// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDRBackupNamesAMissingOutputDirectory is the package-install witness of the backup guide's command: the
// directory it writes to does not exist on a fresh install. The command must say so, name the directory and the
// way out, and never name the internal temporary file it was about to create; with the directory made the way the
// guide says, the same command writes the bundle.
func TestDRBackupNamesAMissingOutputDirectory(t *testing.T) {
	clearSealerKeyEnv(t)
	src := t.TempDir()
	seedDataDir(t, src)
	missing := filepath.Join(t.TempDir(), "backups")
	bundle := filepath.Join(missing, "olivares-dr-20261123T000000Z.drbundle")
	pass := l3Passphrase(t)
	args := []string{"backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pass}

	out, err := runDR(t, args...)
	if err == nil {
		t.Fatalf("dr backup into a directory that does not exist must fail:\n%s", out)
	}
	msg := err.Error() + "\n" + out
	for _, want := range []string{"the output directory " + missing + " does not exist", "install -d", "--out"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal must say %q; got:\n%s", want, msg)
		}
	}
	for _, internal := range []string{"tree-", ".sealed", ".drbundle-"} {
		if strings.Contains(msg, internal) {
			t.Errorf("the refusal names an internal temporary file (%q):\n%s", internal, msg)
		}
	}

	if err := os.Mkdir(missing, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, args...); err != nil {
		t.Fatalf("with the directory made, the documented command must write the bundle: %v\n%s", err, out)
	}
	if info, err := os.Stat(bundle); err != nil || info.Size() == 0 {
		t.Fatalf("no bundle at %s: %v", bundle, err)
	}
}
