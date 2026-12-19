// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package models

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type modelsFakeRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
}

func (f *modelsFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descs)+1 == f.failAt {
		return errors.New("register failed")
	}
	f.descs = append(f.descs, d)
	return nil
}

func (f *modelsFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *modelsFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *modelsFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *modelsFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

type modelsFakeGenericRepo struct {
	store.GenericRepo
	rows      []model.Record
	deleted   []model.ID
	listErr   error
	deleteErr error
}

func (r *modelsFakeGenericRepo) List(_ context.Context, _ model.Query) ([]model.Record, model.Page, error) {
	if r.listErr != nil {
		return nil, model.Page{}, r.listErr
	}
	return r.rows, model.Page{}, nil
}

func (r *modelsFakeGenericRepo) Delete(_ context.Context, id model.ID) error {
	if r.deleteErr != nil {
		return r.deleteErr
	}
	r.deleted = append(r.deleted, id)
	return nil
}

type modelsFakeAuditLog struct {
	store.AuditLog
	drafts []model.AuditDraft
	err    error
}

func (a *modelsFakeAuditLog) Append(_ context.Context, d model.AuditDraft) (model.AuditEvent, error) {
	if a.err != nil {
		return model.AuditEvent{}, a.err
	}
	a.drafts = append(a.drafts, d)
	return model.AuditEvent{Seq: int64(len(a.drafts))}, nil
}

type modelsFakeScope struct {
	store.Scope
	repo   *modelsFakeGenericRepo
	audit  *modelsFakeAuditLog
	extErr error
}

func (s *modelsFakeScope) Ext(model.Kind) (store.GenericRepo, error) {
	if s.extErr != nil {
		return nil, s.extErr
	}
	return s.repo, nil
}

func (s *modelsFakeScope) Audit() store.AuditLog { return s.audit }

func TestModelsRegisterSchemas(t *testing.T) {
	reg := &modelsFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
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
		t.Fatalf("got %d descriptors, want %d", len(reg.descs), len(wantKinds))
	}
	byKind := map[model.Kind]model.EntityDescriptor{}
	for _, d := range reg.descs {
		byKind[d.Kind] = d
	}
	for _, k := range wantKinds {
		if _, ok := byKind[k]; !ok {
			t.Fatalf("missing descriptor kind %q", k)
		}
	}
	if !byKind[AIBOMKind].AppendOnly || !byKind[AgentAIBOMKind].AppendOnly {
		t.Fatalf("AIBOM descriptors must be AppendOnly")
	}
	for failAt := 1; failAt <= len(wantKinds); failAt++ {
		if err := Register(&modelsFakeRegistry{failAt: failAt}); err == nil {
			t.Fatalf("Register(failAt=%d) expected error, got nil", failAt)
		}
	}
}

func TestModelsRetirementMetadataAndNormalizeEffect(t *testing.T) {
	step := RetirementStep(nil)
	if step.Module() != retirementModule {
		t.Fatalf("Module() = %q, want %q", step.Module(), retirementModule)
	}
	covers := RetirementCovers()
	if len(covers) != 1 || covers[0] != string(ModelAccessKind)+"."+ColMASubjectRef {
		t.Fatalf("RetirementCovers() = %v", covers)
	}
	// Returned slice must be a defensive copy.
	covers[0] = "mutated"
	if RetirementCovers()[0] == "mutated" {
		t.Fatalf("RetirementCovers() must return a copy")
	}

	if got := normalizeEffect(EffectForbid); got != EffectForbid {
		t.Fatalf("normalizeEffect(forbid) = %q", got)
	}
	for _, in := range []string{EffectAllow, "", "unknown"} {
		if got := normalizeEffect(in); got != EffectAllow {
			t.Fatalf("normalizeEffect(%q) = %q, want %q", in, got, EffectAllow)
		}
	}
}

func TestModelsRetirementStepNilData(t *testing.T) {
	req := auth.RetirementRequest{Tenant: "t1", User: "u1"}
	if _, err := RetirementStep(nil).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil func expected error")
	}
	if _, err := RetirementStep(func() api.ModuleData { return nil }).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil ModuleData expected error")
	}
}

func TestModelsRetireUserAccess(t *testing.T) {
	userID := model.ID("01960000-0000-7000-8000-000000000099")
	repo := &modelsFakeGenericRepo{
		rows: []model.Record{
			{model.ColID: "rule-allow", ColMASubjectKind: SubjectUser, ColMASubjectRef: userID.String(), ColMAEffect: EffectAllow},
			{model.ColID: "rule-forbid", ColMASubjectKind: SubjectUser, ColMASubjectRef: userID.String(), ColMAEffect: EffectForbid},
			{model.ColID: "rule-default", ColMASubjectKind: SubjectUser, ColMASubjectRef: userID.String(), ColMAEffect: ""},
		},
	}
	audit := &modelsFakeAuditLog{}
	sc := &modelsFakeScope{repo: repo, audit: audit}

	if err := retireUserAccess(context.Background(), sc, userID); err != nil {
		t.Fatalf("retireUserAccess() unexpected error: %v", err)
	}
	if len(repo.deleted) != 2 || repo.deleted[0] != "rule-allow" || repo.deleted[1] != "rule-default" {
		t.Fatalf("deleted = %v, want [rule-allow rule-default]", repo.deleted)
	}
	if len(audit.drafts) != 2 || audit.drafts[0].Action != string(ModelAccessKind)+".retire" {
		t.Fatalf("audit drafts = %+v", audit.drafts)
	}

	// Error paths
	sc.extErr = errors.New("ext failed")
	if err := retireUserAccess(context.Background(), sc, userID); err == nil {
		t.Fatalf("expected ext error")
	}
	sc.extErr = nil
	repo.deleteErr = errors.New("delete failed")
	if err := retireUserAccess(context.Background(), sc, userID); err == nil {
		t.Fatalf("expected delete error")
	}
	repo.deleteErr = nil
	audit.err = errors.New("audit failed")
	if err := retireUserAccess(context.Background(), sc, userID); err == nil {
		t.Fatalf("expected audit error")
	}
}
