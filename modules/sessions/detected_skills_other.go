//go:build !linux

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"strings"
)

// openSkillDir opens the folder at the absolute path following no link in any part of it.
func openSkillDir(path string) (*os.Root, error) {
	root, err := os.OpenRoot(filepath.VolumeName(path) + string(os.PathSeparator))
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Split(strings.TrimLeft(strings.TrimPrefix(path, filepath.VolumeName(path)), string(os.PathSeparator)), string(os.PathSeparator)) {
		if name == "" {
			continue
		}
		child, err := openRealDir(root, name)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}
