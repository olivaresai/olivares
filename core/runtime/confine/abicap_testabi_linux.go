// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && olivares_testabi

package confine

import (
	"os"
	"strconv"
)

// capABI caps the Landlock ABI below the kernel's own when OLIVARES_TEST_LANDLOCK_ABI asks for it, in
// a binary built with the olivares_testabi tag only. CI's test scripts (ci-go-changed-leg.sh,
// pr-suite-shards.sh) build every test with it, so the paths of Landlock ABI 1 and 2 run in the engine
// and its helper on a newer kernel. No release build sets the tag: a release binary never reads the
// variable.
func capABI(abi int) int {
	if v, err := strconv.Atoi(os.Getenv("OLIVARES_TEST_LANDLOCK_ABI")); err == nil && v >= 1 && v < abi {
		return v
	}
	return abi
}
