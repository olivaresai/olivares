// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package confine

import "os"

func DirNoExec(string) (bool, error) { return false, nil }

func ChildTempRootNoExec() (string, bool, error) {
	root := childRoot()
	if root == "" {
		root = os.TempDir()
	}
	return root, false, nil
}
