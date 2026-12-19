// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sourceseat

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func p41OpenStore(t *testing.T) (store.Store, model.TenantID) {
	t.Helper()
	reg := func(r store.ExtensionRegistry) error {
		return r.Register(model.EntityDescriptor{
			Kind:  bindingKind,
			Table: "sourcescope_binding",
			Fields: []model.FieldSpec{
				{Name: colSourceType, Kind: model.KindText, Indexed: true, Principal: model.None("test fixture")},
				{Name: colSourceRef, Kind: model.KindText, Indexed: true, Principal: model.None("test fixture")},
				{Name: colScopeTree, Kind: model.KindText, Principal: model.None("test fixture")},
				{Name: colScopeRef, Kind: model.KindText, Principal: model.None("test fixture")},
				{Name: colEnabled, Kind: model.KindBool},
				{Name: "created_by", Kind: model.KindText, Principal: model.None("test fixture")},
				{Name: colEffect, Kind: model.KindText, Nullable: true, Principal: model.None("test fixture")},
			},
		})
	}
	st, err := engine.Open(t.Context(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, reg)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(t.Context(), func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(t.Context()); err != nil {
			return err
		}
		org, err := sys.CreateOrg(t.Context(), model.Org{Name: "Beta", Slug: "beta", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenant = org.TenantID
		return nil
	}); err != nil {
		t.Fatalf("setup tenant: %v", err)
	}
	return st, tenant
}

func p41Seed(t *testing.T, st store.Store, tenant model.TenantID, ref, tree, scopeRef, effect string, enabled bool) {
	t.Helper()
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(bindingKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			colSourceType: sourceProfile,
			colSourceRef:  ref,
			colScopeTree:  tree,
			colScopeRef:   scopeRef,
			colEnabled:    enabled,
			"created_by":  "p41",
			colEffect:     effect,
		})
		return err
	}); err != nil {
		t.Fatalf("seed binding: %v", err)
	}
}

func TestNormalizeEffectP41(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{effectForbid, effectForbid},
		{effectRequire, effectRequire},
		{effectDecline, effectDecline},
		{effectAllow, effectAllow},
		{"", effectAllow},
		{"unknown_value", effectAllow},
		{"FORBID", effectAllow},
	}
	for _, tc := range cases {
		if got := normalizeEffect(tc.in); got != tc.want {
			t.Errorf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClassifySeatDisableP41(t *testing.T) {
	relaxed, reason := classifySeatDisable(0)
	if !relaxed || reason != lastAllowDisabledReason {
		t.Fatalf("classifySeatDisable(0) = (%v, %q), want (true, %q)", relaxed, reason, lastAllowDisabledReason)
	}
	for _, n := range []int{1, 2, 10, -1} {
		relaxed, reason := classifySeatDisable(n)
		if relaxed || reason != "" {
			t.Errorf("classifySeatDisable(%d) = (%v, %q), want (false, \"\")", n, relaxed, reason)
		}
	}
}

func TestEqFilterBuilderP41(t *testing.T) {
	f := eq(colSourceRef, "ppf_41")
	if f.Column != colSourceRef || f.Op != model.OpEq || f.Value != "ppf_41" {
		t.Fatalf("eq(%q, %q) = %+v", colSourceRef, "ppf_41", f)
	}
	empty := eq(colScopeRef, "")
	if empty.Column != colScopeRef || empty.Op != model.OpEq || empty.Value != "" {
		t.Fatalf("eq(%q, empty) = %+v", colScopeRef, empty)
	}
}

func TestRetireSeatSharingDryRunAndApplyDeduplicatesSubjectsP41(t *testing.T) {
	st, tenant := p41OpenStore(t)
	const ref = "ppf_dedupe_41"
	p41Seed(t, st, tenant, ref, scopeUser, "owner_a", effectAllow, true)
	p41Seed(t, st, tenant, ref, "user_group", "team_x", effectAllow, true)
	p41Seed(t, st, tenant, ref, "user_group", "team_x", effectRequire, true)

	var preview []SeatSubject
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		var err error
		preview, err = RetireSeatSharing(t.Context(), sc, ref, "owner_a", false)
		return err
	}); err != nil {
		t.Fatalf("dry-run RetireSeatSharing: %v", err)
	}
	want := []SeatSubject{{ScopeTree: "user_group", ScopeRef: "team_x"}}
	if !slices.Equal(preview, want) {
		t.Fatalf("dry-run deduplicated subjects = %v, want %v", preview, want)
	}

	var applied []SeatSubject
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		var err error
		applied, err = RetireSeatSharing(t.Context(), sc, ref, "owner_a", true)
		return err
	}); err != nil {
		t.Fatalf("apply RetireSeatSharing: %v", err)
	}
	if !slices.Equal(applied, want) {
		t.Fatalf("apply deduplicated subjects = %v, want %v", applied, want)
	}
}

func TestRetireSeatSharingUnownedNonUserAndDisabledBindingsP41(t *testing.T) {
	st, tenant := p41OpenStore(t)
	const ref = "ppf_nonuser_41"
	// Even a single enabled allow for a non-user scope (group) must be retired when owner is empty.
	p41Seed(t, st, tenant, ref, "user_group", "ops", effectDecline, true)
	// Already disabled bindings and forbids must not be retired.
	p41Seed(t, st, tenant, ref, scopeUser, "inactive_u", effectAllow, false)
	p41Seed(t, st, tenant, ref, scopeUser, "blocked_u", effectForbid, true)

	var retired []SeatSubject
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		var err error
		retired, err = RetireSeatSharing(t.Context(), sc, ref, "", true)
		return err
	}); err != nil {
		t.Fatalf("RetireSeatSharing: %v", err)
	}
	want := []SeatSubject{{ScopeTree: "user_group", ScopeRef: "ops"}}
	if !slices.Equal(retired, want) {
		t.Fatalf("retired = %v, want %v", retired, want)
	}
}
