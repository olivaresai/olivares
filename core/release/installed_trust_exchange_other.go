// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package release

import "os"

// exchangeDirs swaps two directories without renameat2: b is moved aside, a takes its
// place and the old b ends at a; a failure moves b back.
func exchangeDirs(a, b string) error {
	aside := a + ".old"
	if err := os.Rename(b, aside); err != nil {
		return err
	}
	if err := os.Rename(a, b); err != nil {
		_ = os.Rename(aside, b)
		return err
	}
	return os.Rename(aside, a)
}

// isMountRoot is false off Linux: the trust volume of a container is a Linux installation's.
func isMountRoot(string) (bool, error) { return false, nil }
