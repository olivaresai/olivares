// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

func TestAssignedProviderRecordsNilData(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("t_test")

	refs, err := listAssignedProviderRecordRefs(ctx, nil, tenant)
	if err != nil || refs != nil {
		t.Fatalf("listAssignedProviderRecordRefs(nil) = (%v, %v), want (nil, nil)", refs, err)
	}

	held, err := tenantHoldsProviderGrant(ctx, nil, tenant)
	if err != nil || held {
		t.Fatalf("tenantHoldsProviderGrant(nil) = (%v, %v), want (false, nil)", held, err)
	}
}

func TestProvidersEditionLiveAndRuleOnTable(t *testing.T) {
	origGrant := thisEdition.grantEdition
	origProviders := thisEdition.providersGranted
	t.Cleanup(func() {
		thisEdition.grantEdition = origGrant
		thisEdition.providersGranted = origProviders
	})

	cases := []struct {
		name             string
		grantEdition     func() string
		providersGranted func() bool
		wantLive         bool
		wantRuleOn       bool
	}{
		{
			name:       "both hooks nil",
			wantLive:   false,
			wantRuleOn: false,
		},
		{
			name:             "community edition with rule off",
			grantEdition:     func() string { return license.EditionCommunity },
			providersGranted: func() bool { return false },
			wantLive:         false,
			wantRuleOn:       false,
		},
		{
			name:             "engineer edition with rule on",
			grantEdition:     func() string { return license.EditionEngineer },
			providersGranted: func() bool { return true },
			wantLive:         false,
			wantRuleOn:       true,
		},
		{
			name:             "business edition with rule off",
			grantEdition:     func() string { return license.EditionBusiness },
			providersGranted: func() bool { return false },
			wantLive:         false,
			wantRuleOn:       true,
		},
		{
			name:             "business edition with rule on",
			grantEdition:     func() string { return license.EditionBusiness },
			providersGranted: func() bool { return true },
			wantLive:         true,
			wantRuleOn:       true,
		},
		{
			name:             "enterprise edition with rule on",
			grantEdition:     func() string { return license.EditionEnterprise },
			providersGranted: func() bool { return true },
			wantLive:         true,
			wantRuleOn:       true,
		},
		{
			name:             "nil grantEdition with rule on",
			providersGranted: func() bool { return true },
			wantLive:         false,
			wantRuleOn:       true,
		},
		{
			name:         "business edition with nil providersGranted",
			grantEdition: func() string { return license.EditionBusiness },
			wantLive:     false,
			wantRuleOn:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			thisEdition.grantEdition = tc.grantEdition
			thisEdition.providersGranted = tc.providersGranted
			if got := providersEditionLive(); got != tc.wantLive {
				t.Errorf("providersEditionLive() = %v, want %v", got, tc.wantLive)
			}
			if got := providersRuleOn(); got != tc.wantRuleOn {
				t.Errorf("providersRuleOn() = %v, want %v", got, tc.wantRuleOn)
			}
		})
	}
}
