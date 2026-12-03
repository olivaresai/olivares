// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build release

package auth

// SetTestHashParams changes nothing in a release build (-tags release, which every
// published artifact carries): every hash keeps the production cost. A test that
// calls it still runs, at that cost.
func SetTestHashParams(memKiB, timeCost uint32, threads uint8) {
	if memKiB == 0 || timeCost == 0 || threads == 0 {
		panic("auth.SetTestHashParams: argon2id parameters must be non-zero")
	}
}
