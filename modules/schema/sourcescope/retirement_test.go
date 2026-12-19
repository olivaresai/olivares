// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sourcescope

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openSourceScopeTestStore(t *testing.T) (store.Store, model.TenantID, model.TenantID) {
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

func TestBindingKinds_SortedAndComplete(t *testing.T) {
	sources, recipients := BindingKinds()
	if !slices.IsSorted(sources) {
		t.Errorf("sources not sorted: %v", sources)
	}
	if !slices.IsSorted(recipients) {
		t.Errorf("recipients not sorted: %v", recipients)
	}
	if len(sources) != len(validSourceTypes) {
		t.Errorf("len(sources) = %d, want %d", len(sources), len(validSourceTypes))
	}
	if len(recipients) != len(validScopeTrees) {
		t.Errorf("len(recipients) = %d, want %d", len(recipients), len(validScopeTrees))
	}
	for _, want := range []string{SourceMCP, SourceModel, SourceKnowledge, SourceApprovalPolicy, SourceDLPRuleset, SourceInstructions, SourceTemplate} {
		if !slices.Contains(sources, want) {
			t.Errorf("sources missing %q", want)
		}
	}
	for _, want := range []string{ScopeWorkspace, ScopeUser, ScopeUserGroup, ScopeRole, ScopeAgent} {
		if !slices.Contains(recipients, want) {
			t.Errorf("recipients missing %q", want)
		}
	}
}

func TestNormalizeEffectAndPredicates(t *testing.T) {
	effectTests := []struct {
		in   string
		want string
	}{
		{in: EffectAllow, want: EffectAllow},
		{in: EffectForbid, want: EffectForbid},
		{in: EffectRequire, want: EffectRequire},
		{in: EffectDecline, want: EffectDecline},
		{in: "", want: EffectAllow},
		{in: "unknown", want: EffectAllow},
	}
	for _, tc := range effectTests {
		if got := normalizeEffect(tc.in); got != tc.want {
			t.Errorf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if !isPolicySource(SourceApprovalPolicy) || !isPolicySource(SourceDLPRuleset) {
		t.Error("expected approval-policy and dlp-ruleset to be policy sources")
	}
	if isPolicySource(SourceMCP) || isPolicySource(SourceInstructions) {
		t.Error("non-policy source misclassified as policy source")
	}
	if !isStandardsSource(SourceInstructions) || !isStandardsSource(SourceTemplate) {
		t.Error("expected instructions and template to be standards sources")
	}
	if isStandardsSource(SourceMCP) || isStandardsSource(SourceApprovalPolicy) {
		t.Error("non-standards source misclassified as standards source")
	}
	if !liftsEffect(EffectForbid) || !liftsEffect(EffectDecline) {
		t.Error("expected forbid and decline to lift effects")
	}
	if liftsEffect(EffectAllow) || liftsEffect(EffectRequire) || liftsEffect("") {
		t.Error("allow/require/empty should not lift effects")
	}
}

func TestClassifyRetirementDelete(t *testing.T) {
	tests := []struct {
		name               string
		sourceType         string
		effect             string
		enabled            bool
		otherEnabledAllows int
		wantRelax          bool
		wantReason         string
	}{
		{
			name:       "approval policy always relaxes even if disabled",
			sourceType: SourceApprovalPolicy,
			effect:     EffectAllow,
			enabled:    false,
			wantRelax:  true,
			wantReason: policyAssignmentChanged,
		},
		{
			name:       "dlp ruleset always relaxes",
			sourceType: SourceDLPRuleset,
			effect:     EffectRequire,
			enabled:    true,
			wantRelax:  true,
			wantReason: policyAssignmentChanged,
		},
		{
			name:       "enabled instructions allow relaxes",
			sourceType: SourceInstructions,
			effect:     EffectAllow,
			enabled:    true,
			wantRelax:  true,
			wantReason: "assigned standard removed (a department or group stops being given it)",
		},
		{
			name:       "enabled template require relaxes",
			sourceType: SourceTemplate,
			effect:     EffectRequire,
			enabled:    true,
			wantRelax:  true,
			wantReason: "assigned standard removed (a department or group stops being given it)",
		},
		{
			name:       "enabled instructions decline does not relax",
			sourceType: SourceInstructions,
			effect:     EffectDecline,
			enabled:    true,
			wantRelax:  false,
		},
		{
			name:       "disabled standards binding does not relax",
			sourceType: SourceTemplate,
			effect:     EffectAllow,
			enabled:    false,
			wantRelax:  false,
		},
		{
			name:               "disabled regular binding does not relax",
			sourceType:         SourceMCP,
			effect:             EffectForbid,
			enabled:            false,
			otherEnabledAllows: 0,
			wantRelax:          false,
		},
		{
			name:               "enabled forbid relaxes restriction",
			sourceType:         SourceMCP,
			effect:             EffectForbid,
			enabled:            true,
			otherEnabledAllows: 2,
			wantRelax:          true,
			wantReason:         "forbid deleted (a restriction removed)",
		},
		{
			name:               "last enabled allow relaxes source to global",
			sourceType:         SourceKnowledge,
			effect:             EffectAllow,
			enabled:            true,
			otherEnabledAllows: 0,
			wantRelax:          true,
			wantReason:         "last allow deleted (the source becomes global)",
		},
		{
			name:               "empty stored effect defaults to allow and relaxes when last",
			sourceType:         SourceModel,
			effect:             "",
			enabled:            true,
			otherEnabledAllows: 0,
			wantRelax:          true,
			wantReason:         "last allow deleted (the source becomes global)",
		},
		{
			name:               "enabled allow with remaining allows does not relax",
			sourceType:         SourceKnowledge,
			effect:             EffectAllow,
			enabled:            true,
			otherEnabledAllows: 1,
			wantRelax:          false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRelax, gotReason := classifyRetirementDelete(tc.sourceType, tc.effect, tc.enabled, tc.otherEnabledAllows)
			if gotRelax != tc.wantRelax || gotReason != tc.wantReason {
				t.Fatalf("classifyRetirementDelete(%q, %q, %v, %d) = (%v, %q), want (%v, %q)",
					tc.sourceType, tc.effect, tc.enabled, tc.otherEnabledAllows,
					gotRelax, gotReason, tc.wantRelax, tc.wantReason)
			}
		})
	}
}

func TestRetireUserBindings_DeletesUserBindingsAuditsAndPreservesOthers(t *testing.T) {
	ctx := context.Background()

	// Nil handle fails closed; RetirementCovers returns a defensive copy.
	step := RetirementStep(nil)
	if step.Module() != "sourcescope" {
		t.Fatalf("Module() = %q, want sourcescope", step.Module())
	}
	if _, err := step.RetireUser(ctx, auth.RetirementRequest{}); err == nil {
		t.Fatal("RetireUser with nil handle succeeded, want error")
	}
	covers := RetirementCovers()
	if !slices.Equal(covers, []string{string(BindingKind) + "." + ColScopeRef}) {
		t.Fatalf("RetirementCovers() = %v", covers)
	}
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatal("RetirementCovers() did not return a defensive copy")
	}

	st, tenantA, tenantB := openSourceScopeTestStore(t)
	user := model.NewID()
	other := model.NewID()

	var userAllowID, userForbidID, otherUserID, wsBindingID, tenantBUserID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(BindingKind)
		if err != nil {
			return err
		}
		r1, err := repo.Create(ctx, model.Record{
			ColSourceType: SourceMCP, ColSourceRef: "mcp-1",
			ColScopeTree: ScopeUser, ColScopeRef: user.String(),
			ColEnabled: true, ColCreatedBy: "user:admin", ColEffect: EffectAllow,
		})
		if err != nil {
			return err
		}
		userAllowID = model.ID(r1.String(model.ColID))

		r2, err := repo.Create(ctx, model.Record{
			ColSourceType: SourceModel, ColSourceRef: "model-1",
			ColScopeTree: ScopeUser, ColScopeRef: user.String(),
			ColEnabled: true, ColCreatedBy: "user:admin", ColEffect: EffectForbid,
		})
		if err != nil {
			return err
		}
		userForbidID = model.ID(r2.String(model.ColID))

		// Another user's enabled allow on mcp-1 (so mcp-1 still has 1 remaining allow).
		r3, err := repo.Create(ctx, model.Record{
			ColSourceType: SourceMCP, ColSourceRef: "mcp-1",
			ColScopeTree: ScopeUser, ColScopeRef: other.String(),
			ColEnabled: true, ColCreatedBy: "user:admin", ColEffect: EffectAllow,
		})
		if err != nil {
			return err
		}
		otherUserID = model.ID(r3.String(model.ColID))

		// Non-user scope binding must remain untouched.
		r4, err := repo.Create(ctx, model.Record{
			ColSourceType: SourceMCP, ColSourceRef: "mcp-1",
			ColScopeTree: ScopeWorkspace, ColScopeRef: "eng",
			ColEnabled: true, ColCreatedBy: "user:admin", ColEffect: EffectAllow,
		})
		if err != nil {
			return err
		}
		wsBindingID = model.ID(r4.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed tenant A bindings: %v", err)
	}

	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(BindingKind)
		if err != nil {
			return err
		}
		r, err := repo.Create(ctx, model.Record{
			ColSourceType: SourceMCP, ColSourceRef: "mcp-1",
			ColScopeTree: ScopeUser, ColScopeRef: user.String(),
			ColEnabled: true, ColCreatedBy: "user:admin", ColEffect: EffectAllow,
		})
		if err != nil {
			return err
		}
		tenantBUserID = model.ID(r.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed tenant B binding: %v", err)
	}

	// countOtherEnabledAllows excludes forbid rows, disabled rows, and excludeID.
	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		n, err := countOtherEnabledAllows(ctx, sc, SourceMCP, "mcp-1", userAllowID.String())
		if err != nil {
			return err
		}
		if n != 2 {
			t.Errorf("countOtherEnabledAllows(mcp-1) = %d, want 2 (otherUser + workspace)", n)
		}
		m, err := countOtherEnabledAllows(ctx, sc, SourceModel, "model-1", "")
		if err != nil {
			return err
		}
		if m != 0 {
			t.Errorf("countOtherEnabledAllows(model-1 forbid only) = %d, want 0", m)
		}
		return nil
	}); err != nil {
		t.Fatalf("countOtherEnabledAllows: %v", err)
	}

	// Retire user in tenant A.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		return retireUserBindings(ctx, sc, user)
	}); err != nil {
		t.Fatalf("retireUserBindings: %v", err)
	}

	if err := st.View(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(BindingKind)
		if err != nil {
			return err
		}
		for _, id := range []model.ID{userAllowID, userForbidID} {
			if _, err := repo.Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("retired user binding %s still exists: %v", id, err)
			}
		}
		for _, id := range []model.ID{otherUserID, wsBindingID} {
			if _, err := repo.Get(ctx, id); err != nil {
				t.Errorf("unrelated binding %s should remain: %v", id, err)
			}
		}
		var retired []model.ID
		if err := sc.Audit().Walk(ctx, 1, func(ev model.AuditEvent) error {
			if ev.Action == "sourcescope.binding.retire" {
				retired = append(retired, ev.TargetID)
			}
			return nil
		}); err != nil {
			return err
		}
		if !slices.Contains(retired, userAllowID) || !slices.Contains(retired, userForbidID) {
			t.Errorf("audit retired targets = %v, want %s and %s", retired, userAllowID, userForbidID)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant A retirement: %v", err)
	}

	// Tenant B binding for the same user ID remains untouched.
	if err := st.View(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(BindingKind)
		if err != nil {
			return err
		}
		_, err = repo.Get(ctx, tenantBUserID)
		return err
	}); err != nil {
		t.Fatalf("tenant B binding should remain untouched: %v", err)
	}
}

func TestRegister_UniqueBindingIndex(t *testing.T) {
	ctx := context.Background()
	st, tenantA, _ := openSourceScopeTestStore(t)

	rec := model.Record{
		ColSourceType: SourceMCP, ColSourceRef: "mcp-uniq",
		ColScopeTree: ScopeWorkspace, ColScopeRef: "default",
		ColEnabled: true, ColCreatedBy: "user:admin", ColEffect: EffectAllow,
	}
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(BindingKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("first create: %v", err)
	}

	err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(BindingKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, rec)
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate binding err = %v, want store.ErrConflict", err)
	}
}
