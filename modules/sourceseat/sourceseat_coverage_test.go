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

func TestNormalizeEffect(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: effectForbid, want: effectForbid},
		{in: effectRequire, want: effectRequire},
		{in: effectDecline, want: effectDecline},
		{in: effectAllow, want: effectAllow},
		{in: "", want: effectAllow},
		{in: "unknown", want: effectAllow},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := normalizeEffect(tc.in); got != tc.want {
				t.Fatalf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestClassifySeatDisable(t *testing.T) {
	cases := []struct {
		name        string
		otherAllows int
		wantRelax   bool
		wantReason  string
	}{
		{name: "no other allows relaxes posture", otherAllows: 0, wantRelax: true, wantReason: lastAllowDisabledReason},
		{name: "one other allow preserves posture", otherAllows: 1, wantRelax: false, wantReason: ""},
		{name: "many other allows preserves posture", otherAllows: 4, wantRelax: false, wantReason: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			relax, reason := classifySeatDisable(tc.otherAllows)
			if relax != tc.wantRelax || reason != tc.wantReason {
				t.Fatalf("classifySeatDisable(%d) = (%v, %q), want (%v, %q)", tc.otherAllows, relax, reason, tc.wantRelax, tc.wantReason)
			}
		})
	}
}

func TestEqFilter(t *testing.T) {
	got := eq(colSourceRef, "ppf_1")
	want := model.Filter{Column: colSourceRef, Op: model.OpEq, Value: "ppf_1"}
	if got != want {
		t.Fatalf("eq() = %+v, want %+v", got, want)
	}
}

func openCoverageStore(t *testing.T) (store.Store, model.TenantID) {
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
		t.Fatal(err)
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
		t.Fatal(err)
	}
	return st, tenant
}

func TestRetireSeatSharingDeduplicatesAndHandlesNonForbidEffects(t *testing.T) {
	st, tenant := openCoverageStore(t)
	const ref = "ppf_dedup"

	rows := []model.Record{
		{colSourceType: sourceProfile, colSourceRef: ref, colScopeTree: "user_group", colScopeRef: "eng", colEnabled: true, "created_by": "seed", colEffect: effectRequire},
		{colSourceType: sourceProfile, colSourceRef: ref, colScopeTree: "user_group", colScopeRef: "eng", colEnabled: true, "created_by": "seed", colEffect: effectDecline},
		{colSourceType: sourceProfile, colSourceRef: ref, colScopeTree: "user_group", colScopeRef: "ops", colEnabled: true, "created_by": "seed", colEffect: effectForbid},
	}
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(bindingKind)
		if err != nil {
			return err
		}
		for _, rec := range rows {
			if _, err := repo.Create(t.Context(), rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var retired []SeatSubject
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		var err error
		retired, err = RetireSeatSharing(t.Context(), sc, ref, "missing-owner", true)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	want := []SeatSubject{{ScopeTree: "user_group", ScopeRef: "eng"}}
	if !slices.Equal(retired, want) {
		t.Fatalf("retired = %v, want %v", retired, want)
	}

	// Only the forbid row should remain enabled.
	var remaining []string
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		all, err := allExt(t.Context(), sc, bindingKind, eq(colSourceType, sourceProfile), eq(colSourceRef, ref))
		if err != nil {
			return err
		}
		for _, rec := range all {
			if rec.Bool(colEnabled) {
				remaining = append(remaining, rec.String(colEffect)+":"+rec.String(colScopeRef))
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(remaining, []string{"forbid:ops"}) {
		t.Fatalf("remaining enabled bindings = %v, want [forbid:ops]", remaining)
	}
}
