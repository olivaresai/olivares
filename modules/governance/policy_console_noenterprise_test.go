// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise && !licensedspec

package governance

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

type recordingRouteRegistrar struct {
	count int
}

func (r *recordingRouteRegistrar) Handle(string, string, auth.Permission, api.ModuleHandler) {
	r.count++
}

func (r *recordingRouteRegistrar) HandleEntity(string, string, auth.Permission, api.EntityRef, api.ModuleHandler) {
	r.count++
}

// Regression (A3-001): in default Community (!enterprise) builds, commercial files inside
// modules/governance must not compile in: OPAAdapterInBuild() must be false, NewOPAEvaluator
// and NewExternalPDP(PDPOPA) must refuse with errOPANotInBuild, PolicyConsole must mount zero
// routes, and SessionSecretsReachedBy must return no reach rows.
func TestCommunityBuildExcludesCommercialGovernanceCode(t *testing.T) {
	if OPAAdapterInBuild() {
		t.Fatal("OPAAdapterInBuild() = true in !enterprise build; want false")
	}
	if ev, err := NewOPAEvaluator("http://127.0.0.1:8181", "authz/allow", "", nil); !errors.Is(err, errOPANotInBuild) || ev != nil {
		t.Fatalf("NewOPAEvaluator = (%v, %v); want (nil, errOPANotInBuild)", ev, err)
	}
	if ev, err := NewExternalPDP(PDPConfig{Engine: PDPOPA, OPABaseURL: "http://127.0.0.1:8181", OPADecisionPath: "authz/allow"}); !errors.Is(err, errOPANotInBuild) || ev != nil {
		t.Fatalf("NewExternalPDP(opa) = (%v, %v); want (nil, errOPANotInBuild)", ev, err)
	}
	var reg recordingRouteRegistrar
	NewPolicyConsole().APIRoutes(&reg)
	if reg.count != 0 {
		t.Fatalf("PolicyConsole mounted %d routes in !enterprise build; want 0", reg.count)
	}
	var m Module
	got, err := m.SessionSecretsReachedBy(context.Background(), model.TenantID("t_test"), auth.Principal{}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("SessionSecretsReachedBy = (%v, %v); want (nil, nil)", got, err)
	}
}
