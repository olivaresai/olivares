// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"testing"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/modules/governance"
)

// The subject kinds a grant may name are one value per edition: nobody in
// Community, a person from Olivares AI Engineer, a group from Olivares AI
// Business. Another grant that names people reads it here.
func TestGrantSubjectKindsFollowTheGrantRules(t *testing.T) {
	for _, tc := range []struct {
		edition, kind string
		want          bool
	}{
		{license.EditionCommunity, "user", false},
		{license.EditionCommunity, "group", false},
		{license.EditionEngineer, "user", true},
		{license.EditionEngineer, "group", false},
		{license.EditionBusiness, "user", true},
		{license.EditionBusiness, "group", true},
		{license.EditionEnterprise, "group", true},
		{license.EditionBusiness, "role", false},
		{license.EditionBusiness, "", false},
		{"", "user", false},
	} {
		if got := governance.GrantSubjectAt(tc.edition, tc.kind); got != tc.want {
			t.Errorf("a grant to a %q at %q = %v, want %v", tc.kind, tc.edition, got, tc.want)
		}
	}
	for kind, want := range map[string]string{"user": license.EditionEngineer, "group": license.EditionBusiness} {
		if got, ok := governance.GrantSubjectEdition(kind); !ok || got != want {
			t.Errorf("the least edition for a %s = %q (%v), want %q", kind, got, ok, want)
		}
	}
	if got, ok := governance.GrantSubjectEdition("role"); ok {
		t.Errorf("a kind that names no person has an edition: %q", got)
	}
}
