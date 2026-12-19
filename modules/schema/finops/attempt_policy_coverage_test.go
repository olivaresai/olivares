// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type finopsFakeRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
}

func (f *finopsFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descs)+1 == f.failAt {
		return errors.New("register failed")
	}
	f.descs = append(f.descs, d)
	return nil
}

func (f *finopsFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *finopsFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *finopsFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *finopsFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestFinopsRegisterSchemas(t *testing.T) {
	reg := &finopsFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	if len(reg.descs) == 0 {
		t.Fatalf("Register() registered zero descriptors")
	}
	seen := map[model.Kind]bool{}
	for _, d := range reg.descs {
		seen[d.Kind] = true
	}
	for _, want := range []model.Kind{AttemptKind, LifecycleScopeKind, BudgetReservationKind} {
		if !seen[want] {
			t.Fatalf("Register() missing descriptor kind %q", want)
		}
	}
	if err := Register(&finopsFakeRegistry{failAt: 1}); err == nil {
		t.Fatalf("Register(failAt=1) expected error, got nil")
	}
	if err := Register(&finopsFakeRegistry{failAt: len(reg.descs)}); err == nil {
		t.Fatalf("Register(failAt=last) expected error, got nil")
	}
}

func TestFinopsJSONIntCodec(t *testing.T) {
	for _, n := range []JSONInt{0, 1, -1, 42, math.MaxInt64, math.MinInt64} {
		b, err := json.Marshal(n)
		if err != nil {
			t.Fatalf("Marshal(%d) error: %v", n, err)
		}
		var got JSONInt
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatalf("Unmarshal(%s) error: %v", string(b), err)
		}
		if got != n {
			t.Fatalf("round-trip %d -> %s -> %d", n, string(b), got)
		}
	}

	invalid := []string{
		`42`,
		`true`,
		`""`,
		`"abc"`,
		`"007"`,
		`"+7"`,
		`" 7"`,
		`"-0"`,
		`"99999999999999999999999999"`,
	}
	for _, raw := range invalid {
		var got JSONInt
		if err := json.Unmarshal([]byte(raw), &got); err == nil {
			t.Fatalf("Unmarshal(%s) unexpectedly succeeded with %d", raw, got)
		}
	}
}

func TestFinopsAttemptPhaseVocabulary(t *testing.T) {
	held := []AttemptPhase{
		PhasePrepared,
		PhaseDispatchPossible,
		PhaseOutcomeUnknown,
		PhaseUsageKnown,
		PhaseCostReady,
	}
	terminal := []AttemptPhase{
		PhaseSettled,
		phaseReleased,
		phaseExpired,
	}
	for _, p := range held {
		if !KnownPhase(p) || !HeldPhase(p) {
			t.Fatalf("phase %q: KnownPhase=%v HeldPhase=%v, want true/true", p, KnownPhase(p), HeldPhase(p))
		}
	}
	for _, p := range terminal {
		if !KnownPhase(p) || HeldPhase(p) {
			t.Fatalf("phase %q: KnownPhase=%v HeldPhase=%v, want true/false", p, KnownPhase(p), HeldPhase(p))
		}
	}
	for _, p := range []AttemptPhase{"", "unknown_phase", "SETTLED"} {
		if KnownPhase(p) || HeldPhase(p) {
			t.Fatalf("unknown phase %q: KnownPhase=%v HeldPhase=%v, want false/false", p, KnownPhase(p), HeldPhase(p))
		}
	}
}

func TestFinopsStoredSpendLimitSpecAndPolicyKinds(t *testing.T) {
	spec := StoredSpendLimitSpec{
		ScopeType:      "user",
		ScopeKey:       "user:u1",
		AmountMicroUSD: 5000000,
		Unlimited:      false,
		Period:         "monthly",
	}
	m := spec.MapValue()
	if m["scope_type"] != "user" || m["scope_key"] != "user:u1" || m["amount_micro_usd"] != int64(5000000) || m["unlimited"] != false || m["period"] != "monthly" {
		t.Fatalf("unexpected MapValue(): %+v", m)
	}
	if _, ok := model.PolicyKinds.Variant(PolicyKindBudget); !ok {
		t.Fatalf("PolicyKindBudget not registered in model.PolicyKinds")
	}
	if _, ok := model.PolicyKinds.Variant(PolicyKindSpendLimit); !ok {
		t.Fatalf("PolicyKindSpendLimit not registered in model.PolicyKinds")
	}
}

func TestFinopsRetirementMetadataAndNilData(t *testing.T) {
	step := RetirementStep(nil)
	if step.Module() != retirementModule {
		t.Fatalf("Module() = %q, want %q", step.Module(), retirementModule)
	}
	covers := RetirementCovers()
	if len(covers) != 3 {
		t.Fatalf("RetirementCovers() = %v, want 3 entries", covers)
	}
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatalf("RetirementCovers() must return a defensive copy")
	}

	req := auth.RetirementRequest{Tenant: "t1", User: "u1"}
	if _, err := RetirementStep(nil).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil func expected error")
	}
	if _, err := RetirementStep(func() api.ModuleData { return nil }).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil ModuleData expected error")
	}
}

func TestFinopsPdeclLeaves(t *testing.T) {
	leaves := pdeclLeaves(pdeclNoneAttemptID, "a", "b.c")
	if len(leaves) != 2 || leaves[0].Path != "a" || leaves[1].Path != "b.c" {
		t.Fatalf("pdeclLeaves() = %+v", leaves)
	}
}
