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

type p44SourceScopeRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p44SourceScopeRegistry) Register(d model.EntityDescriptor) error {
	if r.failErr != nil && len(r.descriptors) == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p44SourceScopeRegistry) Migrations(string, fs.FS) error { return nil }

func (r *p44SourceScopeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *p44SourceScopeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *p44SourceScopeRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestNormalizeEffectAndSourceClassifiersP44(t *testing.T) {
	effectCases := []struct {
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
	for _, tc := range effectCases {
		if got := normalizeEffect(tc.in); got != tc.want {
			t.Fatalf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if !isPolicySource(SourceApprovalPolicy) || !isPolicySource(SourceDLPRuleset) || isPolicySource(SourceMCP) {
		t.Fatal("isPolicySource classification mismatch")
	}
	if !isStandardsSource(SourceInstructions) || !isStandardsSource(SourceTemplate) || isStandardsSource(SourceKnowledge) {
		t.Fatal("isStandardsSource classification mismatch")
	}
	if !liftsEffect(EffectForbid) || !liftsEffect(EffectDecline) || liftsEffect(EffectAllow) || liftsEffect(EffectRequire) {
		t.Fatal("liftsEffect classification mismatch")
	}
}

func TestClassifyRetirementDeleteMatrixP44(t *testing.T) {
	cases := []struct {
		name         string
		sourceType   string
		effect       string
		enabled      bool
		otherAllows  int
		wantRelaxing bool
	}{
		{
			name:         "policy source always relaxes even when disabled",
			sourceType:   SourceApprovalPolicy,
			effect:       EffectAllow,
			enabled:      false,
			otherAllows:  5,
			wantRelaxing: true,
		},
		{
			name:         "dlp ruleset source always relaxes",
			sourceType:   SourceDLPRuleset,
			effect:       EffectForbid,
			enabled:      true,
			otherAllows:  1,
			wantRelaxing: true,
		},
		{
			name:         "enabled standards require relaxes",
			sourceType:   SourceInstructions,
			effect:       EffectRequire,
			enabled:      true,
			otherAllows:  2,
			wantRelaxing: true,
		},
		{
			name:         "enabled standards decline does not relax",
			sourceType:   SourceTemplate,
			effect:       EffectDecline,
			enabled:      true,
			otherAllows:  0,
			wantRelaxing: false,
		},
		{
			name:         "disabled standards does not relax",
			sourceType:   SourceInstructions,
			effect:       EffectAllow,
			enabled:      false,
			otherAllows:  0,
			wantRelaxing: false,
		},
		{
			name:         "disabled regular binding does not relax",
			sourceType:   SourceMCP,
			effect:       EffectForbid,
			enabled:      false,
			otherAllows:  0,
			wantRelaxing: false,
		},
		{
			name:         "enabled regular forbid relaxes",
			sourceType:   SourceModel,
			effect:       EffectForbid,
			enabled:      true,
			otherAllows:  3,
			wantRelaxing: true,
		},
		{
			name:         "enabled last allow relaxes",
			sourceType:   SourceKnowledge,
			effect:       EffectAllow,
			enabled:      true,
			otherAllows:  0,
			wantRelaxing: true,
		},
		{
			name:         "enabled allow with remaining allows does not relax",
			sourceType:   SourceKnowledge,
			effect:       EffectAllow,
			enabled:      true,
			otherAllows:  1,
			wantRelaxing: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			relaxing, reason := classifyRetirementDelete(tc.sourceType, tc.effect, tc.enabled, tc.otherAllows)
			if relaxing != tc.wantRelaxing {
				t.Fatalf("classifyRetirementDelete() relaxing = %v, want %v (reason=%q)", relaxing, tc.wantRelaxing, reason)
			}
			if relaxing && reason == "" {
				t.Fatal("expected non-empty reason when relaxing is true")
			}
			if !relaxing && reason != "" {
				t.Fatalf("expected empty reason when relaxing is false, got %q", reason)
			}
		})
	}
}

func TestBindingKindsSortedVocabularyP44(t *testing.T) {
	sources, recipients := BindingKinds()
	if len(sources) != len(validSourceTypes) {
		t.Fatalf("len(sources) = %d, want %d", len(sources), len(validSourceTypes))
	}
	if len(recipients) != len(validScopeTrees) {
		t.Fatalf("len(recipients) = %d, want %d", len(recipients), len(validScopeTrees))
	}
	if !slices.IsSorted(sources) {
		t.Fatalf("sources not sorted: %v", sources)
	}
	if !slices.IsSorted(recipients) {
		t.Fatalf("recipients not sorted: %v", recipients)
	}
	if !slices.Contains(sources, SourceMCP) || !slices.Contains(recipients, ScopeUser) {
		t.Fatalf("expected core vocabulary members in (%v, %v)", sources, recipients)
	}
}

func TestRetirementStepMetadataAndNilDataP44(t *testing.T) {
	step := RetirementStep(nil)
	if got := step.Module(); got != "sourcescope" {
		t.Fatalf("Module() = %q, want %q", got, "sourcescope")
	}

	covers := RetirementCovers()
	want := string(BindingKind) + "." + ColScopeRef
	if len(covers) != 1 || covers[0] != want {
		t.Fatalf("RetirementCovers() = %v, want [%s]", covers, want)
	}
	covers[0] = "changed"
	if again := RetirementCovers(); len(again) != 1 || again[0] != want {
		t.Fatalf("RetirementCovers() was mutated: %v", again)
	}

	ctx := context.Background()
	req := auth.RetirementRequest{Tenant: "t1", User: "u1"}
	if _, err := step.RetireUser(ctx, req); err == nil {
		t.Fatal("expected error with nil data callback")
	}
	if _, err := RetirementStep(func() api.ModuleData { return nil }).RetireUser(ctx, req); err == nil {
		t.Fatal("expected error with nil data handle")
	}
}

func TestRegisterEntitiesAndErrorPropagationP44(t *testing.T) {
	reg := &p44SourceScopeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	wantOrder := []model.Kind{
		BindingKind,
		AssignmentKind,
		WSConnectorKind,
		GuardPostureKind,
		PostureRequestKind,
	}
	if len(reg.descriptors) != len(wantOrder) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantOrder))
	}
	for i, kind := range wantOrder {
		if reg.descriptors[i].Kind != kind {
			t.Fatalf("descriptor[%d].Kind = %q, want %q", i, reg.descriptors[i].Kind, kind)
		}
	}

	wantErr := errors.New("register failure")
	if err := Register(&p44SourceScopeRegistry{failAt: 3, failErr: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Register() error = %v, want %v", err, wantErr)
	}
}
