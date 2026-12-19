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

	"github.com/olivaresai/olivares/core/dr"
)

// A restore the engine runs in its own process for the console (PostgreSQL) makes its scratch
// folders where the engine makes its own, in the backup directory core/api put in its context,
// not in /var/tmp or the data directory, which the engine's SELinux domain and its restore child
// may not use.
func TestDRScratchOfARestoreTheEngineRunsIsInItsBackupDirectory(t *testing.T) {
	t.Setenv("TMPDIR", "")
	backups, dataDir := t.TempDir(), t.TempDir()
	ctx := dr.WithEngineScratch(context.Background(), backups)
	for _, prefix := range []string{"olivares-dr-console-pg-", "olivares-dr-restore-"} {
		s, err := drScratch(ctx, prefix, 1, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(s.Dir) != backups || !strings.HasPrefix(filepath.Base(s.Dir), prefix) {
			t.Fatalf("%s scratch folder %s, want it in %s", prefix, s.Dir, backups)
		}
		s.Remove()
		if _, err := os.Lstat(s.Dir); !os.IsNotExist(err) {
			t.Fatalf("Remove left %s (%v)", s.Dir, err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(dataDir, "tmp")); len(entries) != 0 {
		t.Fatalf("the engine's restore wrote in the data directory's tmp: %v", entries)
	}
}
