// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestPrincipalAuthoritySealBindsSuspensions(t *testing.T) {
	baseline := deterministicPrincipalAuthoritySealFixture(t)
	a := model.TenantID("99999999-9999-7999-8999-999999999999")
	b := model.TenantID("aaaaaaaa-aaaa-7aaa-8aaa-aaaaaaaaaaaa")
	baseline.excluded = map[model.TenantID]struct{}{a: {}, b: {}}
	baseline.suspended = map[model.TenantID]struct{}{a: {}}
	var err error
	baseline.evidence.seal, err = computePrincipalAuthoritySeal(baseline)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		set  map[model.TenantID]struct{}
	}{
		{"cleared", nil},
		{"swapped", map[model.TenantID]struct{}{b: {}}},
		{"added", map[model.TenantID]struct{}{a: {}, b: {}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := cloneEvidencePrincipal(baseline)
			changed.suspended = test.set
			if validPrincipalAuthoritySeal(changed) {
				t.Fatal("a changed suspension retained the old authority seal")
			}
		})
	}
	// Policy producers receive a copy. Mutating its suspension map cannot alter
	// another producer's request or the principal whose seal was verified.
	copy := cloneEvidencePrincipal(baseline)
	delete(copy.suspended, a)
	copy.suspended[b] = struct{}{}
	if !baseline.SuspendedFrom(a) || baseline.SuspendedFrom(b) || !validPrincipalAuthoritySeal(baseline) {
		t.Fatal("a policy producer changed the original principal's suspension")
	}
	// A nil and an empty set represent the same standing.
	plain := deterministicPrincipalAuthoritySealFixture(t)
	plain.suspended = map[model.TenantID]struct{}{}
	if !validPrincipalAuthoritySeal(plain) {
		t.Fatal("an empty suspension set changed the authority seal")
	}
}
