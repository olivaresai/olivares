// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package entitledrepo

import (
	"fmt"
	"os"
)

// openHandoff opens name in root; off Linux ownerUID reports no owner, so whatever it opens is refused.
func openHandoff(root *os.Root, name string) (*os.File, error) { return root.Open(name) }

// openNoFollow opens path for reading after refusing a symbolic link there (no O_NOFOLLOW on this platform).
func openNoFollow(path string) (*os.File, error) {
	if info, err := os.Lstat(path); err != nil {
		return nil, err
	} else if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link", path)
	}
	return os.Open(path)
}
