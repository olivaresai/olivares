// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openFinOpsTestStore(t *testing.T) (store.Store, model.TenantID, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.EnsureSystemTenant(ctx)
		if err != nil {
			return err
		}
		tenantA = model.TenantID(orgA.ID)
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "tenant-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantB = model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}
	return st, tenantA, tenantB
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(raw)
}

func TestJSONInt_UnmarshalAndMarshalCanonical(t *testing.T) {
	valid := []struct {
		name string
		raw  string
		want JSONInt
	}{
		{name: "zero", raw: `"0"`, want: 0},
		{name: "positive small", raw: `"42"`, want: 42},
		{name: "negative small", raw: `"-1"`, want: -1},
		{name: "micro usd amount", raw: `"125000000"`, want: 125000000},
		{name: "max int64", raw: `"9223372036854775807"`, want: JSONInt(math.MaxInt64)},
		{name: "min int64", raw: `"-9223372036854775808"`, want: JSONInt(math.MinInt64)},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			var got JSONInt
			if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
				t.Fatalf("Unmarshal(%s) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("Unmarshal(%s) = %d, want %d", tc.raw, got, tc.want)
			}
			marshaled, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("Marshal(%d) unexpected error: %v", got, err)
			}
			if string(marshaled) != tc.raw {
				t.Fatalf("Marshal(%d) = %s, want %s", got, marshaled, tc.raw)
			}
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{name: "bare integer number", raw: `42`},
		{name: "bare zero number", raw: `0`},
		{name: "float number", raw: `12.5`},
		{name: "scientific notation number", raw: `1e6`},
		{name: "json null", raw: `null`},
		{name: "json boolean", raw: `true`},
		{name: "json object", raw: `{}`},
		{name: "json array", raw: `[]`},
		{name: "empty string", raw: `""`},
		{name: "leading zero", raw: `"007"`},
		{name: "negative zero", raw: `"-0"`},
		{name: "explicit plus sign", raw: `"+7"`},
		{name: "leading space", raw: `" 7"`},
		{name: "trailing space", raw: `"7 "`},
		{name: "decimal fraction string", raw: `"1.0"`},
		{name: "underscore separator", raw: `"1_000"`},
		{name: "hex string", raw: `"0x10"`},
		{name: "max int64 plus one overflow", raw: `"9223372036854775808"`},
		{name: "min int64 minus one underflow", raw: `"-9223372036854775809"`},
		{name: "huge overflow", raw: `"999999999999999999999999999999"`},
	}

	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			var got JSONInt = 99
			if err := json.Unmarshal([]byte(tc.raw), &got); err == nil {
				t.Fatalf("Unmarshal(%s) succeeded with %d, want error", tc.raw, got)
			}
			if got != 99 {
				t.Fatalf("failed Unmarshal mutated receiver to %d, want unchanged 99", got)
			}
		})
	}
}

func TestJSONChildRow_DimensionNilVsEmptyDistinct(t *testing.T) {
	empty := ""
	nilRow := JSONChildRow{
		ID:          "row-1",
		PolicyRef:   "pol-1",
		PolicyKind:  PolicyKindBudget,
		Dimension:   nil,
		ScopeKey:    "team:eng",
		Period:      "monthly",
		PeriodStart: "2026-01-01T00:00:00Z",
		Seq:         1,
		Amount:      500000,
		Actual:      250000,
		State:       "held",
		Handle:      "handle-1",
		ExpiresAt:   "2026-01-02T00:00:00Z",
		Version:     3,
	}
	emptyRow := nilRow
	emptyRow.Dimension = &empty

	rawNil := mustJSON(t, nilRow)
	rawEmpty := mustJSON(t, emptyRow)

	if strings.Contains(rawNil, `"dimension"`) {
		t.Fatalf("nil Dimension should be omitted from JSON, got %s", rawNil)
	}
	if !strings.Contains(rawEmpty, `"dimension":""`) {
		t.Fatalf("empty-string Dimension should marshal explicitly, got %s", rawEmpty)
	}
	// Monetary fields must travel as JSON strings, never JSON numbers.
	if !strings.Contains(rawNil, `"amount_micro_usd":"500000"`) || !strings.Contains(rawNil, `"actual_micro_usd":"250000"`) {
		t.Fatalf("monetary amounts did not marshal as decimal strings: %s", rawNil)
	}

	var decodedNil, decodedEmpty JSONChildRow
	if err := json.Unmarshal([]byte(rawNil), &decodedNil); err != nil {
		t.Fatalf("unmarshal nil row: %v", err)
	}
	if err := json.Unmarshal([]byte(rawEmpty), &decodedEmpty); err != nil {
		t.Fatalf("unmarshal empty row: %v", err)
	}
	if decodedNil.Dimension != nil {
		t.Fatalf("decoded nil Dimension = %q, want nil", *decodedNil.Dimension)
	}
	if decodedEmpty.Dimension == nil || *decodedEmpty.Dimension != "" {
		t.Fatalf("decoded empty Dimension = %v, want pointer to empty string", decodedEmpty.Dimension)
	}
	if decodedNil.Amount != 500000 || decodedNil.Actual != 250000 || decodedNil.Version != 3 {
		t.Fatalf("round-trip amounts corrupted: %+v", decodedNil)
	}
}

func TestAttemptPhases_KnownAndHeldClassification(t *testing.T) {
	tests := []struct {
		phase AttemptPhase
		known bool
		held  bool
	}{
		{phase: PhasePrepared, known: true, held: true},
		{phase: PhaseDispatchPossible, known: true, held: true},
		{phase: PhaseOutcomeUnknown, known: true, held: true},
		{phase: PhaseUsageKnown, known: true, held: true},
		{phase: PhaseCostReady, known: true, held: true},
		{phase: PhaseSettled, known: true, held: false},
		{phase: phaseReleased, known: true, held: false},
		{phase: phaseExpired, known: true, held: false},
		{phase: "", known: false, held: false},
		{phase: "PREPARED", known: false, held: false},
		{phase: "canceled", known: false, held: false},
		{phase: "unknown_future_phase", known: false, held: false},
	}

	for _, tc := range tests {
		t.Run(string(tc.phase), func(t *testing.T) {
			gotKnown := KnownPhase(tc.phase)
			gotHeld := HeldPhase(tc.phase)
			if gotKnown != tc.known {
				t.Errorf("KnownPhase(%q) = %v, want %v", tc.phase, gotKnown, tc.known)
			}
			if gotHeld != tc.held {
				t.Errorf("HeldPhase(%q) = %v, want %v", tc.phase, gotHeld, tc.held)
			}
			if gotHeld && !gotKnown {
				t.Errorf("invariant violation: HeldPhase(%q)=true but KnownPhase=false", tc.phase)
			}
		})
	}
}

func TestStoredSpendLimitSpec_MapValueAndPolicyKindDeclarations(t *testing.T) {
	userID := model.NewID()
	spec := StoredSpendLimitSpec{
		ScopeType:      "user",
		ScopeKey:       "user:" + userID.String(),
		AmountMicroUSD: 10_000_000,
		Unlimited:      false,
		Period:         "monthly",
	}
	mv := spec.MapValue()
	if mv["scope_type"] != "user" || mv["scope_key"] != "user:"+userID.String() ||
		mv["amount_micro_usd"] != int64(10_000_000) || mv["unlimited"] != false || mv["period"] != "monthly" {
		t.Fatalf("MapValue() = %#v, unexpected fields", mv)
	}

	// Both budget and spend_limit must be registered in model.PolicyKinds.
	for _, kind := range []string{PolicyKindBudget, PolicyKindSpendLimit} {
		if decl, ok := model.PolicyKinds.Variant(kind); !ok || decl == nil {
			t.Fatalf("model.PolicyKinds missing registered variant %q", kind)
		}
	}

	// CountedUserIDs extracts spend_limit user scope_key.
	ids, err := PolicySpecDecl.CountedUserIDs(model.Record{
		"kind": PolicyKindSpendLimit,
		"spec": mustJSON(t, spec),
	}, "spec")
	if err != nil {
		t.Fatalf("PolicySpecDecl.CountedUserIDs(spend_limit): %v", err)
	}
	if !slices.Equal(ids, []model.ID{userID}) {
		t.Fatalf("spend_limit counted users = %v, want [%s]", ids, userID)
	}

	// Unknown policy kind fails closed with model.ErrUnknownKind.
	if _, err := PolicySpecDecl.CountedUserIDs(model.Record{
		"kind": "unregistered_kind",
		"spec": `{}`,
	}, "spec"); !errors.Is(err, model.ErrUnknownKind) {
		t.Fatalf("unknown policy kind err = %v, want model.ErrUnknownKind", err)
	}
}

func TestAttemptPrincipalDeclarations_CountedUserExtraction(t *testing.T) {
	actorUser := model.NewID()
	targetUser := model.NewID()
	tokenID := model.NewID()

	binding := JSONBinding{
		Status:     "bound",
		RequestRef: "req-1",
		Subject: JSONSubject{
			ActorRef:  "user:" + actorUser.String(),
			ActorKind: "user",
			UserID:    actorUser.String(),
		},
	}
	gotBinding, err := pdeclAttemptBinding.CountedUserIDs(model.Record{
		ColAttemptBinding: mustJSON(t, binding),
	}, ColAttemptBinding)
	if err != nil {
		t.Fatalf("pdeclAttemptBinding.CountedUserIDs: %v", err)
	}
	if !slices.Contains(gotBinding, actorUser) {
		t.Fatalf("binding counted users = %v, want %s", gotBinding, actorUser)
	}

	// Token-only subject yields no user IDs.
	tokenBinding := JSONBinding{
		Status:     "bound",
		RequestRef: "req-2",
		Subject: JSONSubject{
			ActorRef:  "token:" + tokenID.String(),
			ActorKind: "token",
		},
	}
	gotToken, err := pdeclAttemptBinding.CountedUserIDs(model.Record{
		ColAttemptBinding: mustJSON(t, tokenBinding),
	}, ColAttemptBinding)
	if err != nil {
		t.Fatalf("token binding CountedUserIDs: %v", err)
	}
	if len(gotToken) != 0 {
		t.Fatalf("token-only binding counted users = %v, want empty", gotToken)
	}

	targets := []JSONTarget{
		{
			ChildID:    "child-1",
			PolicyID:   "pol-1",
			PolicyKind: PolicyKindSpendLimit,
			Dimension:  "actor",
			ScopeKey:   "user:" + targetUser.String(),
		},
	}
	gotTargets, err := pdeclAttemptTargets.CountedUserIDs(model.Record{
		ColAttemptTargets: mustJSON(t, targets),
	}, ColAttemptTargets)
	if err != nil {
		t.Fatalf("pdeclAttemptTargets.CountedUserIDs: %v", err)
	}
	if !slices.Equal(gotTargets, []model.ID{targetUser}) {
		t.Fatalf("targets counted users = %v, want [%s]", gotTargets, targetUser)
	}
}

func TestRegister_AttemptAndLifecycleScopeUniqueConstraints(t *testing.T) {
	ctx := context.Background()
	st, tenantA, tenantB := openFinOpsTestStore(t)

	now := model.NewTimestamp(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)).String()
	digest := strings.Repeat("a", 64)
	makeAttempt := func(ref string, handle model.ID) model.Record {
		return model.Record{
			ColAttemptContractVersion: int64(1),
			ColAttemptRef:             ref,
			ColAttemptRequestRef:      ref,
			ColAttemptHandle:          handle.String(),
			ColAttemptPhase:           string(PhasePrepared),
			ColAttemptBindingDigest:   digest,
			ColAttemptBinding:         mustJSON(t, JSONBinding{Status: "bound", RequestRef: ref}),
			ColAttemptTargets:         mustJSON(t, []JSONTarget{}),
			ColAttemptResvDigest:      digest,
			ColAttemptReviewAfter:     now,
			ColAttemptOwnerRef:        "owner-1",
			ColAttemptOwnerEpoch:      int64(1),
			ColAttemptPublication:     "none",
			ColAttemptAccountingBasis: mustJSON(t, JSONAccountingBasis{Kind: "request_time"}),
		}
	}

	handle1 := model.NewID()
	handle2 := model.NewID()

	// Seed attempt in tenant A.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(AttemptKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, makeAttempt("attempt-1", handle1))
		return err
	}); err != nil {
		t.Fatalf("create first attempt: %v", err)
	}

	// Duplicate attempt_ref in same tenant must conflict.
	err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(AttemptKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, makeAttempt("attempt-1", handle2))
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate attempt_ref err = %v, want store.ErrConflict", err)
	}

	// Duplicate handle in same tenant must conflict.
	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(AttemptKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, makeAttempt("attempt-2", handle1))
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate attempt handle err = %v, want store.ErrConflict", err)
	}

	// Same attempt_ref and handle in tenant B must succeed (tenant-scoped uniqueness).
	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(AttemptKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, makeAttempt("attempt-1", handle1))
		return err
	}); err != nil {
		t.Fatalf("same attempt_ref in tenant B should succeed: %v", err)
	}

	// LifecycleScope enforces at most one row per tenant.
	scopeRec := model.Record{
		ColScopeState:      "active",
		ColScopeFrontierAt: now,
		ColScopeFrontier:   mustJSON(t, JSONFrontier{FrontierDigest: digest, FrontierAt: now}),
	}
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(LifecycleScopeKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, scopeRec)
		return err
	}); err != nil {
		t.Fatalf("create first lifecycle_scope: %v", err)
	}
	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(LifecycleScopeKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, scopeRec)
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second lifecycle_scope in same tenant err = %v, want store.ErrConflict", err)
	}
}

func TestRetirement_AttemptsAndPoliciesNaming(t *testing.T) {
	ctx := context.Background()

	// Nil handle fails closed; RetirementCovers returns a defensive copy.
	step := RetirementStep(nil)
	if step.Module() != "finops" {
		t.Fatalf("Module() = %q, want finops", step.Module())
	}
	if _, err := step.RetireUser(ctx, auth.RetirementRequest{}); err == nil {
		t.Fatal("RetireUser with nil data handle succeeded, want error")
	}
	covers := RetirementCovers()
	if len(covers) != 3 {
		t.Fatalf("RetirementCovers() = %v, want 3 columns", covers)
	}
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatal("RetirementCovers() did not return a defensive copy")
	}

	st, tenantA, _ := openFinOpsTestStore(t)
	user := model.NewID()
	other := model.NewID()
	now := model.NewTimestamp(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)).String()
	digest := strings.Repeat("b", 64)

	var activeAttemptID, corruptPhaseAttemptID, spendLimitID, budgetID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(AttemptKind)
		if err != nil {
			return err
		}
		createAttempt := func(ref string, phase AttemptPhase, bindUser, targetUser model.ID) (model.ID, error) {
			var binding JSONBinding
			binding.Status = "bound"
			binding.RequestRef = ref
			if !bindUser.IsZero() {
				binding.Subject = JSONSubject{ActorRef: "user:" + bindUser.String(), ActorKind: "user", UserID: bindUser.String()}
			}
			targets := []JSONTarget{}
			if !targetUser.IsZero() {
				targets = []JSONTarget{{ChildID: "c-1", PolicyID: "p-1", PolicyKind: PolicyKindSpendLimit, ScopeKey: "user:" + targetUser.String()}}
			}
			rec, err := repo.Create(ctx, model.Record{
				ColAttemptContractVersion: int64(1),
				ColAttemptRef:             ref,
				ColAttemptRequestRef:      ref,
				ColAttemptHandle:          model.NewID().String(),
				ColAttemptPhase:           string(phase),
				ColAttemptBindingDigest:   digest,
				ColAttemptBinding:         mustJSON(t, binding),
				ColAttemptTargets:         mustJSON(t, targets),
				ColAttemptResvDigest:      digest,
				ColAttemptReviewAfter:     now,
				ColAttemptOwnerRef:        "owner-1",
				ColAttemptOwnerEpoch:      int64(1),
				ColAttemptPublication:     "none",
				ColAttemptAccountingBasis: mustJSON(t, JSONAccountingBasis{Kind: "request_time"}),
			})
			if err != nil {
				return "", err
			}
			return model.ID(rec.String(model.ColID)), nil
		}

		// Non-terminal attempt naming user in BOTH binding and targets -> blocks once (deduplicated).
		activeAttemptID, err = createAttempt("att-active", PhasePrepared, user, user)
		if err != nil {
			return err
		}
		// Terminal attempts naming user -> must NOT block.
		if _, err := createAttempt("att-settled", PhaseSettled, user, ""); err != nil {
			return err
		}
		if _, err := createAttempt("att-released", phaseReleased, user, ""); err != nil {
			return err
		}
		if _, err := createAttempt("att-expired", phaseExpired, "", user); err != nil {
			return err
		}
		// Unknown phase naming user -> fail closed, MUST block.
		corruptPhaseAttemptID, err = createAttempt("att-unknown", AttemptPhase("corrupt_phase"), "", user)
		if err != nil {
			return err
		}
		// Active attempt for a different user -> must NOT block.
		if _, err := createAttempt("att-other", PhaseOutcomeUnknown, other, other); err != nil {
			return err
		}

		// Spend limit naming user -> blocks.
		sl, err := sc.Policies().Create(ctx, model.Policy{
			Name:    "user-limit",
			Kind:    PolicyKindSpendLimit,
			Enabled: true,
			Spec: StoredSpendLimitSpec{
				ScopeType:      "user",
				ScopeKey:       "user:" + user.String(),
				AmountMicroUSD: 5_000_000,
				Period:         "monthly",
			}.MapValue(),
		})
		if err != nil {
			return err
		}
		spendLimitID = sl.ID

		// Budget naming user in exempt_actors -> blocks.
		b, err := sc.Policies().Create(ctx, model.Policy{
			Name:    "group-budget",
			Kind:    PolicyKindBudget,
			Enabled: true,
			Spec: map[string]any{
				"dimension":       "user_group",
				"key":             "eng",
				"limit_micro_usd": int64(10_000_000),
				"period":          "monthly",
				"exempt_actors":   []any{"user:" + user.String()},
			},
		})
		if err != nil {
			return err
		}
		budgetID = b.ID

		// Spend limit naming another user -> must NOT block.
		_, err = sc.Policies().Create(ctx, model.Policy{
			Name:    "other-limit",
			Kind:    PolicyKindSpendLimit,
			Enabled: true,
			Spec: StoredSpendLimitSpec{
				ScopeType:      "user",
				ScopeKey:       "user:" + other.String(),
				AmountMicroUSD: 5_000_000,
				Period:         "monthly",
			}.MapValue(),
		})
		return err
	}); err != nil {
		t.Fatalf("seed retirement fixtures: %v", err)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		gotAttempts, unkAttempts, err := attemptsNaming(ctx, sc, user)
		if err != nil {
			return err
		}
		if unkAttempts {
			t.Errorf("attemptsNaming unknown = true, want false")
		}
		wantAttempts := []string{
			string(AttemptKind) + ":" + activeAttemptID.String(),
			string(AttemptKind) + ":" + corruptPhaseAttemptID.String(),
		}
		slices.Sort(gotAttempts)
		slices.Sort(wantAttempts)
		if !slices.Equal(gotAttempts, wantAttempts) {
			t.Errorf("attemptsNaming = %v, want %v", gotAttempts, wantAttempts)
		}

		gotPolicies, unkPolicies, err := PoliciesNaming(ctx, sc, user)
		if err != nil {
			return err
		}
		if unkPolicies {
			t.Errorf("PoliciesNaming unknown = true, want false")
		}
		wantPolicies := []string{
			string(corePolicyKind) + ":" + spendLimitID.String(),
			string(corePolicyKind) + ":" + budgetID.String(),
		}
		slices.Sort(gotPolicies)
		slices.Sort(wantPolicies)
		if !slices.Equal(gotPolicies, wantPolicies) {
			t.Errorf("PoliciesNaming = %v, want %v", gotPolicies, wantPolicies)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify retirement naming: %v", err)
	}
}

// Removing a person from the organization removes the spend limits they set for themself and
// records it; the limit an administrator set for them still waits for the organization.
func TestRetirementRemovesTheLimitsAPersonSetThemself(t *testing.T) {
	ctx := context.Background()
	st, tenant, _ := openFinOpsTestStore(t)
	user, other := model.NewID(), model.NewID()
	limit := func(sc store.Scope, person model.ID, kind string) model.ID {
		p, err := sc.Policies().Create(ctx, model.Policy{
			Name: "limit", Kind: kind, Enabled: true,
			Spec: StoredSpendLimitSpec{ScopeType: "user", ScopeKey: "user:" + person.String(), AmountMicroUSD: 5_000_000, Period: "monthly"}.MapValue(),
		})
		if err != nil {
			t.Fatalf("create the limit: %v", err)
		}
		return p.ID
	}
	var own, set, others model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		own, set, others = limit(sc, user, PolicyKindSelfSpendLimit), limit(sc, user, PolicyKindSpendLimit), limit(sc, other, PolicyKindSelfSpendLimit)
		return removeSelfSetLimits(ctx, sc, user)
	}); err != nil {
		t.Fatalf("retire the limits: %v", err)
	}
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		if _, err := sc.Policies().Get(ctx, own); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("the limit the person set themself = %v; want removed", err)
		}
		for _, id := range []model.ID{set, others} {
			if _, err := sc.Policies().Get(ctx, id); err != nil {
				t.Errorf("limit %s = %v; want kept", id, err)
			}
		}
		blocking, _, err := PoliciesNaming(ctx, sc, user)
		if err != nil {
			return err
		}
		if want := string(corePolicyKind) + ":" + set.String(); !slices.Equal(blocking, []string{want}) {
			t.Errorf("blocking = %v; want the administrator's limit alone (%s)", blocking, want)
		}
		history, err := sc.Ext(SpendLimitAuditKind)
		if err != nil {
			return err
		}
		rows, _, err := history.List(ctx, model.Query{Limit: 10})
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].String(ColSpendAuditAction) != "delete" || rows[0].String(ColSpendAuditLimitID) != "spl_"+own.String() ||
			!strings.Contains(rows[0].String(ColSpendAuditBefore), `"amount":"500"`) {
			t.Errorf("the history = %v; want the removal of %s, 500 cents", rows, own)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
