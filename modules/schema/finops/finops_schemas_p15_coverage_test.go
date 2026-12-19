// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p15FakeRegistry struct {
	descs    []model.EntityDescriptor
	failAt   int
	failErr  error
	attempts int
}

func (r *p15FakeRegistry) Register(d model.EntityDescriptor) error {
	r.attempts++
	if r.failErr != nil && r.attempts == r.failAt {
		return r.failErr
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *p15FakeRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p15FakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p15FakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p15FakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestFinOpsAttemptPhasePredicatesP15(t *testing.T) {
	t.Parallel()

	if Name != "olivares.finops" {
		t.Fatalf("Name = %q, want olivares.finops", Name)
	}
	if ListCap != 1000 {
		t.Fatalf("ListCap = %d, want 1000", ListCap)
	}

	tests := []struct {
		phase     AttemptPhase
		wantKnown bool
		wantHeld  bool
	}{
		{PhasePrepared, true, true},
		{PhaseDispatchPossible, true, true},
		{PhaseOutcomeUnknown, true, true},
		{PhaseUsageKnown, true, true},
		{PhaseCostReady, true, true},
		{PhaseSettled, true, false},
		{phaseReleased, true, false},
		{phaseExpired, true, false},
		{"", false, false},
		{"unknown_phase", false, false},
	}

	for _, tc := range tests {
		t.Run(string(tc.phase), func(t *testing.T) {
			t.Parallel()
			if got := KnownPhase(tc.phase); got != tc.wantKnown {
				t.Fatalf("KnownPhase(%q) = %v, want %v", tc.phase, got, tc.wantKnown)
			}
			if got := HeldPhase(tc.phase); got != tc.wantHeld {
				t.Fatalf("HeldPhase(%q) = %v, want %v", tc.phase, got, tc.wantHeld)
			}
		})
	}
}

func TestFinOpsStoredSpendLimitAndEvidenceJSONP15(t *testing.T) {
	t.Parallel()

	if PolicyKindBudget != "budget" || PolicyKindSpendLimit != "spend_limit" {
		t.Fatalf("unexpected policy kinds: %q / %q", PolicyKindBudget, PolicyKindSpendLimit)
	}

	spec := StoredSpendLimitSpec{
		ScopeType:      "user",
		ScopeKey:       "user:abc",
		AmountMicroUSD: 5_000_000,
		Unlimited:      false,
		Period:         "monthly",
	}
	m := spec.MapValue()
	if m["scope_type"] != "user" || m["scope_key"] != "user:abc" || m["amount_micro_usd"] != int64(5_000_000) || m["unlimited"] != false || m["period"] != "monthly" {
		t.Fatalf("unexpected MapValue(): %+v", m)
	}

	val := "1250000"
	env := AlertEvidenceEnvelope{
		SchemaVersion: 1,
		DigestVersion: 1,
		AlertID:       "alert-1",
		TenantID:      "tenant-1",
		BudgetID:      "budget-1",
		Policy: AlertEvidencePolicy{
			ID:            "budget-1",
			Version:       2,
			Name:          "prod-cap",
			Dimension:     "tenant",
			Period:        "monthly",
			Currency:      "USD",
			Action:        "alert",
			LimitMicroUSD: "1000000",
		},
		Amount: AlertEvidenceAmount{
			Class:    "exact",
			Value:    &val,
			Currency: "USD",
		},
		Components: AlertEvidenceComponents{
			Cost: AlertEvidenceComponent{State: "established", Value: &val, Rows: 3, Pages: 1},
		},
		Decision: AlertEvidenceDecision{
			Result:            "crossed",
			Threshold:         "1.0",
			TargetNumerator:   "1000000",
			TargetDenominator: "1",
			LegacyPct:         100,
		},
		Context: AlertEvidenceContext{
			WindowBounds:    "[start,end)",
			Provenance:      "all",
			EvaluatedAt:     "2026-12-15T00:00:00Z",
			SampleAt:        "2026-12-15T00:00:00Z",
			ReadConsistency: "best_effort",
		},
		Legacy: AlertEvidenceLegacy{
			ValueKind:     "exact",
			SpendMicroUSD: 1_250_000,
		},
	}

	b1, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("json.Marshal(AlertEvidenceEnvelope) err: %v", err)
	}
	b2, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("second json.Marshal err: %v", err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("AlertEvidenceEnvelope serialization is not deterministic")
	}
	if !strings.Contains(string(b1), `"value_micro_usd":"1250000"`) {
		t.Fatalf("unexpected AlertEvidenceEnvelope JSON: %s", string(b1))
	}
}

func TestFinOpsSchemaRegisterAndErrorPropagationP15(t *testing.T) {
	t.Parallel()

	reg := &p15FakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	if len(reg.descs) == 0 {
		t.Fatalf("Register() registered zero descriptors")
	}

	seen := make(map[model.Kind]bool, len(reg.descs))
	for _, d := range reg.descs {
		if !d.Kind.Valid() {
			t.Fatalf("registered invalid Kind %q", d.Kind)
		}
		if d.Kind.Namespace() != "finops" {
			t.Fatalf("registered unexpected namespace %q for kind %q", d.Kind.Namespace(), d.Kind)
		}
		if seen[d.Kind] {
			t.Fatalf("duplicate descriptor kind %q", d.Kind)
		}
		seen[d.Kind] = true
		if len(d.Fields) == 0 {
			t.Fatalf("descriptor %q has no fields", d.Kind)
		}
	}

	boom := errors.New("registry boom")
	failReg := &p15FakeRegistry{failAt: 1, failErr: boom}
	if err := Register(failReg); !errors.Is(err, boom) {
		t.Fatalf("Register() err = %v, want %v", err, boom)
	}
}

func TestFinOpsRetirementStepMetadataAndNilDataP15(t *testing.T) {
	t.Parallel()

	covers := RetirementCovers()
	if len(covers) == 0 {
		t.Fatalf("RetirementCovers() returned empty slice")
	}
	orig0 := covers[0]
	covers[0] = "mutated"
	if RetirementCovers()[0] != orig0 {
		t.Fatalf("RetirementCovers() returned aliased slice")
	}

	stepNilFn := RetirementStep(nil)
	if stepNilFn.Module() == "" {
		t.Fatalf("RetirementStep.Module() returned empty string")
	}
	if _, err := stepNilFn.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil {
		t.Fatalf("RetireUser with nil data func expected error, got nil")
	}

	stepNilData := RetirementStep(func() api.ModuleData { return nil })
	if _, err := stepNilData.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil {
		t.Fatalf("RetireUser with nil ModuleData expected error, got nil")
	}
}
