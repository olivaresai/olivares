// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package models

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p42Registry struct {
	descs    []model.EntityDescriptor
	failAt   int // 1-based call index to fail; 0 means never fail
	failErr  error
	regCalls int
}

func (r *p42Registry) Register(d model.EntityDescriptor) error {
	r.regCalls++
	if r.failAt > 0 && r.regCalls == r.failAt {
		return r.failErr
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *p42Registry) Migrations(string, fs.FS) error { return nil }

func (r *p42Registry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *p42Registry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *p42Registry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterDeclaresAllSeventeenEntitiesP42(t *testing.T) {
	reg := &p42Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	wantKinds := []model.Kind{
		AvailabilityKind,
		KeyRefKind,
		OwnedModelKind,
		ModelVersionKind,
		InferenceDeploymentKind,
		FinetuneJobKind,
		GPAIPostureKind,
		AdmissionPolicyKind,
		ModelAdmissionKind,
		DatasetKind,
		AIBOMKind,
		AgentAIBOMKind,
		AgentArtifactKind,
		WorkspaceResidencyKind,
		AccessTierEntitlementKind,
		ModelGroupKind,
		ModelAccessKind,
	}

	if len(reg.descs) != len(wantKinds) {
		t.Fatalf("registered %d entities, want %d", len(reg.descs), len(wantKinds))
	}

	seenKinds := make(map[model.Kind]bool, len(reg.descs))
	seenTables := make(map[string]bool, len(reg.descs))
	for _, d := range reg.descs {
		if d.Kind == "" || d.Table == "" {
			t.Fatalf("entity descriptor missing kind or table: %+v", d)
		}
		if len(d.Fields) == 0 {
			t.Fatalf("entity %s has no fields", d.Kind)
		}
		if seenKinds[d.Kind] {
			t.Fatalf("duplicate kind registered: %s", d.Kind)
		}
		if seenTables[d.Table] {
			t.Fatalf("duplicate table registered: %s", d.Table)
		}
		seenKinds[d.Kind] = true
		seenTables[d.Table] = true
	}

	for _, k := range wantKinds {
		if !seenKinds[k] {
			t.Errorf("expected entity kind %s was not registered", k)
		}
	}
}

func TestRegisterPropagatesFirstErrorP42(t *testing.T) {
	sentinel := errors.New("registry write rejected")
	for _, failAt := range []int{1, 5, 10, 17} {
		reg := &p42Registry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: Register error = %v, want %v", failAt, err, sentinel)
		}
		if reg.regCalls != failAt {
			t.Fatalf("failAt=%d: Register made %d calls, want %d", failAt, reg.regCalls, failAt)
		}
		if len(reg.descs) != failAt-1 {
			t.Fatalf("failAt=%d: recorded %d descriptors, want %d", failAt, len(reg.descs), failAt-1)
		}
	}
}

func TestRetirementCoversDefensiveCopyP42(t *testing.T) {
	want := []string{string(ModelAccessKind) + "." + ColMASubjectRef}
	first := RetirementCovers()
	if !slices.Equal(first, want) {
		t.Fatalf("RetirementCovers() = %v, want %v", first, want)
	}

	first[0] = "tampered.column"
	second := RetirementCovers()
	if !slices.Equal(second, want) {
		t.Fatalf("mutating returned slice affected RetirementCovers(): got %v, want %v", second, want)
	}
}

func TestRetirementStepMetadataAndNilDataRefusalP42(t *testing.T) {
	nilFnStep := RetirementStep(nil)
	if got := nilFnStep.Module(); got != "models" {
		t.Fatalf("Module() = %q, want \"models\"", got)
	}
	if _, err := nilFnStep.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil || !strings.Contains(err.Error(), "no data handle") {
		t.Fatalf("RetireUser(nil fn) = %v, want no data handle error", err)
	}

	nilHandleStep := RetirementStep(func() api.ModuleData { return nil })
	if got := nilHandleStep.Module(); got != "models" {
		t.Fatalf("Module() = %q, want \"models\"", got)
	}
	if _, err := nilHandleStep.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil || !strings.Contains(err.Error(), "no data handle") {
		t.Fatalf("RetireUser(nil handle) = %v, want no data handle error", err)
	}
}

func TestNormalizeEffectBehaviorP42(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{EffectForbid, EffectForbid},
		{EffectAllow, EffectAllow},
		{"", EffectAllow},
		{"FORBID", EffectAllow},
		{" forbid ", EffectAllow},
		{"deny", EffectAllow},
	}

	for _, tc := range cases {
		if got := normalizeEffect(tc.in); got != tc.want {
			t.Errorf("normalizeEffect(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
