// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestWithHoldReleaseAndHoldPlanHashP26(t *testing.T) {
	rel := HoldRelease{
		Tenant:  model.TenantID("tn_p26"),
		ID:      model.ID("hold-1"),
		Version: 3,
		Plan:    "plan-digest",
	}
	ctx := WithHoldRelease(context.Background(), rel)
	got, ok := ctx.Value(holdReleaseKey{}).(HoldRelease)
	if !ok || got != rel {
		t.Fatalf("WithHoldRelease round-trip = (%+v, %v), want (%+v, true)", got, ok, rel)
	}

	rec1 := model.Record{
		model.ColID:    "hold-1",
		ColLHMatterRef: "MAT-100",
		ColLHScopeKind: HoldScopeSubject,
		ColDataClass:   ClassAgentMemory,
		ColSubjectKind: SubjectKindAgent,
		ColSubjectRef:  "ag-1",
	}
	h1 := HoldPlanHash(rec1)
	h2 := HoldPlanHash(rec1)
	if h1 == "" || h1 != h2 {
		t.Fatalf("HoldPlanHash not deterministic: %q vs %q", h1, h2)
	}

	rec2 := model.Record{
		model.ColID:    "hold-1",
		ColLHMatterRef: "MAT-200",
		ColLHScopeKind: HoldScopeSubject,
		ColDataClass:   ClassAgentMemory,
		ColSubjectKind: SubjectKindAgent,
		ColSubjectRef:  "ag-1",
	}
	if HoldPlanHash(rec2) == h1 {
		t.Error("HoldPlanHash did not change when matter_ref changed")
	}
}

func TestDispositionClassAndClassifiesMaterialP26(t *testing.T) {
	d := Disposition{HoldReadPermission: "compliance:hold:read"}

	dc := DispositionClass("knowledge.memory")
	if dc == nil || dc.ID != ClassAgentMemory {
		t.Fatalf("DispositionClass(knowledge.memory) = %+v, want %q", dc, ClassAgentMemory)
	}
	if !d.ClassifiesMaterial("knowledge.memory") {
		t.Error("ClassifiesMaterial(knowledge.memory) = false, want true")
	}

	if got := DispositionClass("unknown.kind"); got != nil {
		t.Errorf("DispositionClass(unknown.kind) = %+v, want nil", got)
	}
	if d.ClassifiesMaterial("unknown.kind") {
		t.Error("ClassifiesMaterial(unknown.kind) = true, want false")
	}
}

func TestValidateMaterialP26(t *testing.T) {
	d := Disposition{}

	// LegalHoldKind requires PreservationAuthority.
	if err := d.ValidateMaterial(model.EntityDescriptor{
		Kind:         LegalHoldKind,
		Preservation: model.PreservationAuthority,
	}); err != nil {
		t.Errorf("ValidateMaterial(LegalHoldKind valid) = %v, want nil", err)
	}
	if err := d.ValidateMaterial(model.EntityDescriptor{
		Kind:         LegalHoldKind,
		Preservation: model.PreservationMaterial,
	}); !errors.Is(err, store.ErrInvalidDescriptor) {
		t.Errorf("ValidateMaterial(LegalHoldKind wrong role) = %v, want ErrInvalidDescriptor", err)
	}

	// RiskKind requires PreservationMaterial.
	if err := d.ValidateMaterial(model.EntityDescriptor{
		Kind:         RiskKind,
		Preservation: model.PreservationMaterial,
	}); err != nil {
		t.Errorf("ValidateMaterial(RiskKind valid) = %v, want nil", err)
	}

	// PreservesMaterialOnUpdate is allowed only on the audited kinds
	// (recording.session, sessions.live and sessions.template) and rejected on every other kind.
	for _, kind := range []model.Kind{
		"recording.session", "sessions.live", "sessions.template",
	} {
		if err := d.ValidateMaterial(model.EntityDescriptor{
			Kind:                      kind,
			Preservation:              model.PreservationMaterial,
			PreservesMaterialOnUpdate: func(old, next model.Record) bool { return true },
		}); err != nil {
			t.Errorf("ValidateMaterial(PreservesMaterialOnUpdate on %s) = %v, want nil", kind, err)
		}
	}
	for _, kind := range []model.Kind{
		RiskKind, "sessions.timeline", "voice.session",
		"finops.cost_sample", "knowledge.base", "knowledge.chunk",
		"knowledge.document", "knowledge.access_history", "knowledge.memory", "knowledge.memory_scoped",
		"reporting.schedule_run", "reporting.schedule_delivery",
	} {
		if err := d.ValidateMaterial(model.EntityDescriptor{
			Kind:                      kind,
			Preservation:              model.PreservationMaterial,
			PreservesMaterialOnUpdate: func(old, next model.Record) bool { return true },
		}); !errors.Is(err, store.ErrInvalidDescriptor) {
			t.Errorf("ValidateMaterial(PreservesMaterialOnUpdate on %s) = %v, want ErrInvalidDescriptor", kind, err)
		}
	}

	// Unclassified mutable kind in protected namespace is rejected with ErrUnknownEntity.
	if err := d.ValidateMaterial(model.EntityDescriptor{
		Kind: "compliance.unclassified_p26",
	}); !errors.Is(err, store.ErrUnknownEntity) {
		t.Errorf("ValidateMaterial(unclassified compliance kind) = %v, want ErrUnknownEntity", err)
	}

	// Append-only kind in protected namespace with zero preservation passes.
	if err := d.ValidateMaterial(model.EntityDescriptor{
		Kind:       "compliance.append_only_p26",
		AppendOnly: true,
	}); err != nil {
		t.Errorf("ValidateMaterial(append-only compliance kind) = %v, want nil", err)
	}
}

func TestClassifyHoldsForClassAndSubjectHeldP26(t *testing.T) {
	dc := DataClass{
		ID:           ClassAgentMemory,
		SubjectKinds: []string{SubjectKindAgent, SubjectKindUser},
		SubjectColumns: map[string]string{
			SubjectKindAgent: "agent_ref",
		},
	}

	// Tenant hold skips whole class.
	skip, refs := ClassifyHoldsForClass([]model.Record{
		{ColLHScopeKind: HoldScopeTenant},
	}, dc)
	if !skip || refs != nil {
		t.Errorf("tenant hold: got (skip=%v, refs=%v), want (true, nil)", skip, refs)
	}

	// Matching data_class hold skips whole class.
	skip, _ = ClassifyHoldsForClass([]model.Record{
		{ColLHScopeKind: HoldScopeClass, ColDataClass: ClassAgentMemory},
	}, dc)
	if !skip {
		t.Error("matching class hold: skip = false, want true")
	}

	// Related subject kind without a mapped column conservatively skips whole class.
	skip, _ = ClassifyHoldsForClass([]model.Record{
		{ColLHScopeKind: HoldScopeSubject, ColSubjectKind: SubjectKindUser, ColSubjectRef: "u-1"},
	}, dc)
	if !skip {
		t.Error("unmapped related subject hold: skip = false, want true")
	}

	// Mapped subject hold returns per-column held refs; unrelated subject is ignored.
	skip, refs = ClassifyHoldsForClass([]model.Record{
		{ColLHScopeKind: HoldScopeSubject, ColSubjectKind: SubjectKindDocument, ColSubjectRef: "doc-1"},
		{ColLHScopeKind: HoldScopeSubject, ColSubjectKind: SubjectKindAgent, ColSubjectRef: "ag-42"},
	}, dc)
	if skip {
		t.Fatal("mapped subject hold: skip = true, want false")
	}
	if !SubjectHeld(model.Record{"agent_ref": "ag-42"}, dc, refs) {
		t.Error("SubjectHeld(matching agent_ref) = false, want true")
	}
	if SubjectHeld(model.Record{"agent_ref": "ag-99"}, dc, refs) {
		t.Error("SubjectHeld(non-matching agent_ref) = true, want false")
	}
	if SubjectHeld(model.Record{"agent_ref": "ag-42"}, dc, nil) {
		t.Error("SubjectHeld(nil refs) = true, want false")
	}
}
