// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

// The console backup carries a masked copy of every file of the data directory's trees that
// holds a value (the tools' homes are there), and asks nothing of a registered folder: it gives
// the data trees, and only them, the masker (maskToolHomes), with the values it read.
func TestConsoleBackupMasksTheDataTreesOnly(t *testing.T) {
	src := t.TempDir()
	seedDataDir(t, src)
	registerFolder(t, src, "team-folder", t.TempDir(), "rw", nil)
	ctx := context.Background()
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err := dr.SnapshotSQLite(ctx, filepath.Join(src, "olivares.db"), snapshot); err != nil {
		t.Fatal(err)
	}
	read := false
	values := func(context.Context) ([][]byte, int, error) { read = true; return nil, 0, nil }
	sources, _, _, err := consoleDRConfig(bootConfig{DataDir: src}, store.EngineSQLite, nil, nil, nil, values).TreeSources(ctx, snapshot, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, folders := 0, 0
	for _, s := range sources {
		switch s.Kind {
		case dr.TreeKindData:
			data++
			// A tree packed in the engine's child is masked there, of the values it is handed;
			// every other data tree here, through its Substitute.
			if drTreeInChild(s.Kind, s.Name) {
				if s.Substitute != nil || s.MaskValues == nil {
					t.Errorf("the data tree %s, packed in the child, is not handed the values to mask (substitute %v, %d values)", s.Name, s.Substitute != nil, len(s.MaskValues))
				}
			} else if s.Substitute == nil {
				t.Errorf("the data tree %s is carried without the masker", s.Name)
			}
		case dr.TreeKindFolder:
			folders++
			if s.Substitute != nil {
				t.Errorf("the registered folder %s is given the masker", s.Name)
			}
		}
	}
	if !read {
		t.Error("the console backup did not read the values it masks")
	}
	if data == 0 || folders == 0 {
		t.Fatalf("the console backup lists %d data trees and %d folders, want both", data, folders)
	}
}
