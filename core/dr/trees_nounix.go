// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package dr

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// openNoFollow is zero off unix: the flag is not portable.
const openNoFollow = 0

// treeOwnerOf knows no numeric owner off unix: a backup records no folder above a tree.
func treeOwnerOf(fs.FileInfo) (int, int, bool) { return 0, 0, false }

// makeTreeParents makes the folders above dest that do not exist, outermost first, and holds
// each open; off unix a backup records no folder above a tree, so each only gets mode 0755.
func makeTreeParents(dest string) ([]madeTreeDir, error) {
	var missing []string
	for d := filepath.Dir(dest); d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		missing = append([]string{d}, missing...)
	}
	var made []madeTreeDir
	for _, d := range missing {
		if err := os.Mkdir(d, 0o700); err != nil {
			closeMadeTreeDirs(made)
			return nil, err
		}
		f, err := os.Open(d)
		if err != nil {
			closeMadeTreeDirs(made)
			return nil, err
		}
		made = append(made, madeTreeDir{path: d, f: f})
	}
	return made, nil
}

// madeTreeDirStill cannot compare devices and inodes off unix: it checks m's path is a folder.
func madeTreeDirStill(m madeTreeDir) bool {
	info, err := os.Lstat(m.path)
	return err == nil && info.IsDir()
}

// treeDestinationBlocked finds nothing in the way off unix: the restore reports what it could
// not make as it goes.
func treeDestinationBlocked(string) (string, error) { return "", nil }
