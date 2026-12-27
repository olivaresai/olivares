// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
)

// drScratch makes the private scratch folder of a DR command that writes about need bytes in
// it (dr.MakeScratch: TMPDIR when set, else /var/tmp, else dataDir's tmp; never a place held in
// memory unless TMPDIR names it). No place with room is a conflict, as a restore without room
// is, refused before anything was written. The caller removes the folder (Remove). A restore
// the engine runs for the console (ctx from dr.WithEngineScratch) makes it where the engine
// makes its own (dr.MakeEngineScratch).
func drScratch(ctx context.Context, prefix string, need uint64, dataDir string) (*dr.Scratch, error) {
	var s *dr.Scratch
	var err error
	if backupDir, ok := dr.EngineScratchDir(ctx); ok {
		s, err = dr.MakeEngineScratch(prefix, need, backupDir)
	} else {
		s, err = dr.MakeScratch(prefix, need, dataDir)
	}
	if noRoom := (*dr.NoScratchError)(nil); errors.As(err, &noRoom) {
		return nil, exitcode.New(exitcode.Conflict, err)
	}
	return s, err
}

// drFolderOwner is dr.AnotherAccounts; a test replaces it, to be root.
var drFolderOwner = dr.AnotherAccounts

// drRestoreScratch is drScratch for a restore into dataDir, which writes over the live data what it has in its
// scratch folder. Root does not make it in the data directory's tmp when that is another account's: the account
// could put a link in its place and choose where root writes.
func drRestoreScratch(ctx context.Context, prefix string, need uint64, dataDir string) (*dr.Scratch, error) {
	for _, dir := range []string{dataDir, filepath.Join(dataDir, "tmp")} {
		if info, err := os.Stat(dir); err == nil {
			if _, is := drFolderOwner(info); is {
				return drScratch(ctx, prefix, need, "")
			}
		}
	}
	return drScratch(ctx, prefix, need, dataDir)
}

// drScratchRoom refuses, as drScratch does, when the scratch folder dir has no room for need
// more bytes.
func drScratchRoom(dir string, need uint64) error {
	if err := dr.CheckScratchRoom(dir, need); err != nil {
		return exitcode.New(exitcode.Conflict, err)
	}
	return nil
}

// drFileBytes is the size of the regular file at path, 0 when it is not one: what a command
// that unpacks a bundle writes in its scratch folder.
func drFileBytes(path string) uint64 {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return uint64(info.Size())
}
