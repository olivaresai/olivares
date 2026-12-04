// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A run's grants join its next launch's policy as grants, exactly as stored:
// the proxy checks them on the addresses it pins at that start, so nothing is
// resolved here. The provider list is not touched.
func TestEgressGrantsJoinTheNextLaunchAsGrants(t *testing.T) {
	grants := []string{"https://203.0.113.7:8443", "ssh://git.example:22"}
	p := &CreateRunParams{egressGrants: grants}
	spec := &LaunchSpec{NetworkPolicy: &egress.Policy{Providers: []string{"https://api.bound.example/"}}}
	applyEgressGrants(p, spec)
	if !reflect.DeepEqual(spec.NetworkPolicy.Granted, grants) || !reflect.DeepEqual(spec.NetworkPolicy.Providers, []string{"https://api.bound.example/"}) {
		t.Fatalf("granted %v providers %v", spec.NetworkPolicy.Granted, spec.NetworkPolicy.Providers)
	}
	if !strings.Contains(p.egressDetail, "203.0.113.7:8443") || !strings.Contains(p.egressDetail, "git.example:22") {
		t.Errorf("egress detail %q", p.egressDetail)
	}
	// An unconfined launch has no boundary to widen.
	applyEgressGrants(p, &LaunchSpec{})
}
