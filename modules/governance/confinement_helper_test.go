// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"os"
	"testing"

	"github.com/olivaresai/olivares/core/runtime/confine"
)

// TestMain serves the confinement helper: the folder checks of a session run git confined, through this
// binary started again. Without it, each of those starts ran all the tests of the package.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == confine.HelperArg {
		os.Exit(confine.RunHelper(os.Args[2:]))
	}
	os.Exit(m.Run())
}
