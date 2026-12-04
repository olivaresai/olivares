// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"testing"
)

// gateT records what a gate did to the test it was given.
type gateT struct{ skipped, failed bool }

func (*gateT) Helper()                 {}
func (g *gateT) Skipf(string, ...any)  { g.skipped = true }
func (g *gateT) Fatalf(string, ...any) { g.failed = true }

// TestTheProcessViewGateFailsWhenConfinementIsRequired: a test of what the private view of
// processes separates skips on a host that cannot give the view, and fails there under
// OLIVARES_TEST_REQUIRE_CONFINEMENT=1, as a test that needs Landlock does: a skip is a pass, so a
// runner that lost the view would otherwise turn the person-isolation tests green having run none.
func TestTheProcessViewGateFailsWhenConfinementIsRequired(t *testing.T) {
	unavailable := errors.New("this host gives no user namespace")
	for _, c := range []struct {
		env          string
		err          error
		skip, failed bool
	}{
		{"", unavailable, true, false},
		{"1", unavailable, false, true},
		{"", nil, false, false},
		{"1", nil, false, false},
	} {
		t.Setenv(RequireConfinementEnv, c.env)
		var g gateT
		requireView(&g, c.err)
		if g.skipped != c.skip || g.failed != c.failed {
			t.Errorf("%s=%q, view unavailable: %v: skipped %v, failed %v; want skipped %v, failed %v",
				RequireConfinementEnv, c.env, c.err, g.skipped, g.failed, c.skip, c.failed)
		}
	}
}
