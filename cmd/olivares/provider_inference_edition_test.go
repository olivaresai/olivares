// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// A model call on a provider record's key requires Olivares AI Engineer: below it the key
// does not open and the refusal names Engineer; an engine that checks no edition holds it.
func TestProviderInferenceIsEngineer(t *testing.T) {
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	for edition, held := range map[string]bool{
		license.EditionCommunity: false, license.EditionEngineer: true, license.EditionBusiness: true,
	} {
		thisEdition.routeGate = func(method, pattern string) error { return api.EditionRouteRefusal(edition, method, pattern) }
		err := providerInferenceEdition()
		var refusal *api.EditionRequiredError
		switch {
		case held && err != nil:
			t.Errorf("%s: refused: %v", edition, err)
		case !held && (!errors.As(err, &refusal) || refusal.Edition != license.EditionEngineer):
			t.Errorf("%s: answer %v, want edition_required naming Engineer", edition, err)
		}
	}
	thisEdition.routeGate = nil
	if err := providerInferenceEdition(); err != nil {
		t.Errorf("no gate: %v", err)
	}
}
