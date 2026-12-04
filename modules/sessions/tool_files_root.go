// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// A session can write in its home, so a link there (from <home>/.local, or any deeper folder,
// to a path outside) would carry the mask of the tool's files, and SQLite's rewrite of a
// store, to files that are not the session's. Every folder of a tool's files is therefore
// opened through the home of the launch it lies in: an os.Root on the home, and each
// component under it inside that root, which refuses ".." and a link that leaves it, so no
// component, intermediate ones included, can leave the home. Where a folder lies only says
// which home to open; the root is the gate.

// errOutsideHomes is a folder that lies in none of the homes the launch gave the tool.
var errOutsideHomes = errors.New("it lies in none of the homes the launch gave the tool")

// openToolDir opens dir through the first of homes it lies in.
func openToolDir(homes []string, dir string) (*os.Root, error) {
	dir = filepath.Clean(dir)
	for _, home := range homes {
		if !filepath.IsAbs(home) {
			continue
		}
		rel, err := filepath.Rel(filepath.Clean(home), dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		root, err := os.OpenRoot(home)
		if err != nil || rel == "." {
			return root, err
		}
		inner, err := root.OpenRoot(rel)
		_ = root.Close()
		return inner, err
	}
	return nil, errOutsideHomes
}
