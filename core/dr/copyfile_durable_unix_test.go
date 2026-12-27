// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dr

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/secure/securetest"
)

// What a restore copies is on the disk before the rename that puts it in place.
func TestCopyFileSurvivesAPowerCut(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "snapshot.db"), filepath.Join(dir, "olivares.db")
	if err := os.WriteFile(src, []byte("the database"), 0o600); err != nil {
		t.Fatal(err)
	}
	disk := securetest.Watch(t)
	if err := CopyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := secure.SyncDir(dir); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, dst)
}
