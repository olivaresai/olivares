// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// The guard keeps a tenant's providers granted when either Business answer says so; writing
// the stored fact and refusing the lift need both. Two reads that disagree across a license
// change therefore never open the providers, and never write a fact the edition did not hold.
func TestProvidersRuleIsOnByEitherBusinessAnswer(t *testing.T) {
	saved := thisEdition
	t.Cleanup(func() { thisEdition = saved })
	for _, tc := range []struct {
		edition      string
		rule         bool
		guard, write bool
	}{
		{license.EditionBusiness, true, true, true},
		{license.EditionBusiness, false, true, false},
		{license.EditionEngineer, true, true, false},
		{license.EditionEngineer, false, false, false},
		{license.EditionCommunity, false, false, false},
	} {
		edition, rule := tc.edition, tc.rule
		thisEdition.grantEdition = func() string { return edition }
		thisEdition.providersGranted = func() bool { return rule }
		if got := providersRuleOn(); got != tc.guard {
			t.Errorf("edition %s, rule %t: the guard's rule = %t, want %t", edition, rule, got, tc.guard)
		}
		if got := providersEditionLive(); got != tc.write {
			t.Errorf("edition %s, rule %t: the edition in force (write, refuse the lift) = %t, want %t", edition, rule, got, tc.write)
		}
	}
	thisEdition.grantEdition, thisEdition.providersGranted = nil, nil
	if providersRuleOn() || providersEditionLive() {
		t.Error("a build with no license and no providers rule must leave the rule to the store")
	}
}
