// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sourcescope

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type ssFakeRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
}

func (f *ssFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descs)+1 == f.failAt {
		return errors.New("register failed")
	}
	f.descs = append(f.descs, d)
	return nil
}

func (f *ssFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *ssFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *ssFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *ssFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

type ssFakeGenericRepo struct {
	store.GenericRepo
	rows []model.Record
	err  error
}

func (r *ssFakeGenericRepo) List(_ context.Context, _ model.Query) ([]model.Record, model.Page, error) {
	if r.err != nil {
		return nil, model.Page{}, r.err
	}
	return r.rows, model.Page{}, nil
}

type ssFakeScope struct {
	store.Scope
	repo   *ssFakeGenericRepo
	extErr error
}

func (s *ssFakeScope) Ext(model.Kind) (store.GenericRepo, error) {
	if s.extErr != nil {
		return nil, s.extErr
	}
	return s.repo, nil
}

func TestSourceScopeRegisterSchemas(t *testing.T) {
	reg := &ssFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	wantKinds := []model.Kind{
		BindingKind,
		AssignmentKind,
		WSConnectorKind,
		GuardPostureKind,
		PostureRequestKind,
	}
	if len(reg.descs) != len(wantKinds) {
		t.Fatalf("got %d descriptors, want %d", len(reg.descs), len(wantKinds))
	}
	for i, want := range wantKinds {
		if reg.descs[i].Kind != want {
			t.Fatalf("desc[%d].Kind = %q, want %q", i, reg.descs[i].Kind, want)
		}
	}
	if reg.descs[4].WorkspaceLineage.Column != ColPRWorkspaceID {
		t.Fatalf("PostureRequestKind WorkspaceLineage.Column = %q, want %q", reg.descs[4].WorkspaceLineage.Column, ColPRWorkspaceID)
	}
	for failAt := 1; failAt <= len(wantKinds); failAt++ {
		if err := Register(&ssFakeRegistry{failAt: failAt}); err == nil {
			t.Fatalf("Register(failAt=%d) expected error, got nil", failAt)
		}
	}
}

func TestSourceScopeBindingKinds(t *testing.T) {
	sources, recipients := BindingKinds()
	if len(sources) != len(validSourceTypes) || len(recipients) != len(validScopeTrees) {
		t.Fatalf("unexpected lengths: sources=%d recipients=%d", len(sources), len(recipients))
	}
	if !slices.IsSorted(sources) || !slices.IsSorted(recipients) {
		t.Fatalf("BindingKinds() must return sorted slices: %v %v", sources, recipients)
	}
	if !slices.Contains(sources, SourceMCP) || !slices.Contains(sources, SourceApprovalPolicy) {
		t.Fatalf("missing expected sources in %v", sources)
	}
	if !slices.Contains(recipients, ScopeUser) || !slices.Contains(recipients, ScopeWorkspace) {
		t.Fatalf("missing expected recipients in %v", recipients)
	}
}

func TestSourceScopeRetirementMetadataAndNilData(t *testing.T) {
	step := RetirementStep(nil)
	if step.Module() != retirementModule {
		t.Fatalf("Module() = %q, want %q", step.Module(), retirementModule)
	}
	covers := RetirementCovers()
	if len(covers) != 1 || covers[0] != string(BindingKind)+"."+ColScopeRef {
		t.Fatalf("RetirementCovers() = %v", covers)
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

func TestSourceScopeEffectAndSourceClassifiers(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{EffectAllow, EffectAllow},
		{EffectForbid, EffectForbid},
		{EffectRequire, EffectRequire},
		{EffectDecline, EffectDecline},
		{"", EffectAllow},
		{"unknown", EffectAllow},
	} {
		if got := normalizeEffect(tc.in); got != tc.want {
			t.Fatalf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if !isPolicySource(SourceApprovalPolicy) || !isPolicySource(SourceDLPRuleset) || isPolicySource(SourceMCP) {
		t.Fatalf("unexpected isPolicySource classification")
	}
	if !isStandardsSource(SourceInstructions) || !isStandardsSource(SourceTemplate) || isStandardsSource(SourceMCP) {
		t.Fatalf("unexpected isStandardsSource classification")
	}
	if !liftsEffect(EffectForbid) || !liftsEffect(EffectDecline) || liftsEffect(EffectAllow) || liftsEffect(EffectRequire) {
		t.Fatalf("unexpected liftsEffect classification")
	}
}

func TestSourceScopeClassifyRetirementDelete(t *testing.T) {
	cases := []struct {
		name         string
		sourceType   string
		effect       string
		enabled      bool
		otherAllows  int
		wantRelaxing bool
		wantReason   string
	}{
		{name: "approval policy always relaxes", sourceType: SourceApprovalPolicy, effect: EffectAllow, enabled: false, otherAllows: 3, wantRelaxing: true, wantReason: policyAssignmentChanged},
		{name: "dlp ruleset always relaxes", sourceType: SourceDLPRuleset, effect: EffectForbid, enabled: true, otherAllows: 1, wantRelaxing: true, wantReason: policyAssignmentChanged},
		{name: "enabled standard allow relaxes", sourceType: SourceInstructions, effect: EffectAllow, enabled: true, otherAllows: 2, wantRelaxing: true},
		{name: "enabled standard forbid does not relax", sourceType: SourceTemplate, effect: EffectForbid, enabled: true, otherAllows: 0, wantRelaxing: false},
		{name: "disabled standard does not relax", sourceType: SourceInstructions, effect: EffectAllow, enabled: false, otherAllows: 0, wantRelaxing: false},
		{name: "disabled regular source does not relax", sourceType: SourceMCP, effect: EffectForbid, enabled: false, otherAllows: 0, wantRelaxing: false},
		{name: "enabled forbid on regular source relaxes", sourceType: SourceMCP, effect: EffectForbid, enabled: true, otherAllows: 2, wantRelaxing: true},
		{name: "last enabled allow on regular source relaxes", sourceType: SourceModel, effect: EffectAllow, enabled: true, otherAllows: 0, wantRelaxing: true},
		{name: "non-last enabled allow on regular source does not relax", sourceType: SourceModel, effect: EffectAllow, enabled: true, otherAllows: 1, wantRelaxing: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			relaxing, reason := classifyRetirementDelete(tc.sourceType, tc.effect, tc.enabled, tc.otherAllows)
			if relaxing != tc.wantRelaxing {
				t.Fatalf("relaxing = %v, want %v (reason=%q)", relaxing, tc.wantRelaxing, reason)
			}
			if tc.wantRelaxing && reason == "" {
				t.Fatalf("expected non-empty reason when relaxing")
			}
			if tc.wantReason != "" && reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", reason, tc.wantReason)
			}
		})
	}
}

func TestSourceScopeCountOtherEnabledAllows(t *testing.T) {
	repo := &ssFakeGenericRepo{
		rows: []model.Record{
			{model.ColID: "b1", ColEnabled: true, ColEffect: EffectAllow},
			{model.ColID: "b2", ColEnabled: true, ColEffect: ""},
			{model.ColID: "b3", ColEnabled: false, ColEffect: EffectAllow},
			{model.ColID: "b4", ColEnabled: true, ColEffect: EffectForbid},
			{model.ColID: "b5", ColEnabled: true, ColEffect: EffectRequire},
		},
	}
	sc := &ssFakeScope{repo: repo}

	n, err := countOtherEnabledAllows(context.Background(), sc, SourceMCP, "srv-1", "b1")
	if err != nil {
		t.Fatalf("countOtherEnabledAllows() unexpected error: %v", err)
	}
	// b2 (default allow) and b5 (require != forbid) count; b1 excluded, b3 disabled, b4 forbid.
	if n != 2 {
		t.Fatalf("countOtherEnabledAllows() = %d, want 2", n)
	}

	sc.extErr = errors.New("ext failed")
	if _, err := countOtherEnabledAllows(context.Background(), sc, SourceMCP, "srv-1", "b1"); err == nil {
		t.Fatalf("expected ext error")
	}
	sc.extErr = nil
	repo.err = errors.New("list failed")
	if _, err := countOtherEnabledAllows(context.Background(), sc, SourceMCP, "srv-1", "b1"); err == nil {
		t.Fatalf("expected list error")
	}
}
