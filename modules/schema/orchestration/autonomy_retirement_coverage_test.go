// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package orchestration

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type orchFakeRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
}

func (f *orchFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descs)+1 == f.failAt {
		return errors.New("register failed")
	}
	f.descs = append(f.descs, d)
	return nil
}

func (f *orchFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *orchFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *orchFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *orchFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

type orchFakeGenericRepo struct {
	store.GenericRepo
	rows []model.Record
	page model.Page
	err  error
}

func (r *orchFakeGenericRepo) List(_ context.Context, _ model.Query) ([]model.Record, model.Page, error) {
	if r.err != nil {
		return nil, model.Page{}, r.err
	}
	return r.rows, r.page, nil
}

type orchFakeScope struct {
	store.Scope
	repo *orchFakeGenericRepo
	err  error
}

func (s *orchFakeScope) Ext(model.Kind) (store.GenericRepo, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.repo, nil
}

type orchFakeModuleData struct {
	scope   *orchFakeScope
	viewErr error
}

func (d *orchFakeModuleData) View(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	if d.viewErr != nil {
		return d.viewErr
	}
	return fn(d.scope)
}

func (d *orchFakeModuleData) Mutate(context.Context, model.TenantID, func(store.Scope) error) error {
	return errors.New("not implemented")
}

func TestOrchestrationRegisterSchemas(t *testing.T) {
	reg := &orchFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	seen := map[model.Kind]bool{}
	for _, d := range reg.descs {
		seen[d.Kind] = true
	}
	for _, want := range []model.Kind{
		SchedRevisionKind,
		WorkflowKind,
		WfRunKind,
		RelationKind,
		ScheduleKind,
		DecisionKind,
		OperationKind,
		OutboxKind,
		RunTargetBindingKind,
		AdmissionFenceKind,
		ActivationClaimKind,
		SessionScheduleKind,
	} {
		if !seen[want] {
			t.Fatalf("Register() missing descriptor kind %q", want)
		}
	}
	if err := Register(&orchFakeRegistry{failAt: 1}); err == nil {
		t.Fatalf("Register(failAt=1) expected error, got nil")
	}
	if err := Register(&orchFakeRegistry{failAt: len(reg.descs)}); err == nil {
		t.Fatalf("Register(failAt=last) expected error, got nil")
	}
}

func TestOrchestrationWireShapesAndStepKinds(t *testing.T) {
	shapes := WireShapes()
	for _, key := range []string{"steps", "run_steps", "schedule", "participant"} {
		if shapes[key] == nil {
			t.Fatalf("WireShapes() missing key %q", key)
		}
	}
	kinds := stepConfigs.Kinds()
	if len(kinds) == 0 {
		t.Fatalf("stepConfigs.Kinds() must not be empty")
	}
	for i := 1; i < len(kinds); i++ {
		if kinds[i-1] >= kinds[i] {
			t.Fatalf("stepConfigs.Kinds() not strictly sorted: %v", kinds)
		}
	}
	for _, k := range kinds {
		decl, ok := stepConfigs.Variant(k)
		if !ok || decl == nil {
			t.Fatalf("stepConfigs.Variant(%q) = (%v, %v), want non-nil true", k, decl, ok)
		}
		if shapes["step:"+k] == nil {
			t.Fatalf("WireShapes() missing step:%s", k)
		}
	}
	if decl, ok := stepConfigs.Variant("nonexistent_step_kind"); ok || decl != nil {
		t.Fatalf("stepConfigs.Variant(unknown) = (%v, %v), want nil false", decl, ok)
	}
}

func TestOrchestrationRetirementMetadataAndHelpers(t *testing.T) {
	step := RetirementStep(nil)
	if step.Module() != retirementModule {
		t.Fatalf("Module() = %q, want %q", step.Module(), retirementModule)
	}
	covers := RetirementCovers()
	if len(covers) == 0 {
		t.Fatalf("RetirementCovers() must not be empty")
	}
	if !always(model.Record{}) {
		t.Fatalf("always() must return true")
	}
	if runUnfinished(model.Record{ColWrStatus: RunStatusCompleted}) {
		t.Fatalf("completed run must not be unfinished")
	}
	if runUnfinished(model.Record{ColWrStatus: RunStatusFailed}) {
		t.Fatalf("failed run must not be unfinished")
	}
	if !runUnfinished(model.Record{ColWrStatus: "running"}) || !runUnfinished(model.Record{}) {
		t.Fatalf("non-terminal run must be unfinished")
	}

	uid := model.ID("01960000-0000-7000-8000-000000000001")
	if v, ok := storedRef(pdeclScheduleOwnerUser, uid); !ok || v != uid.String() {
		t.Fatalf("storedRef(EncodeUserID) = (%q, %v), want (%q, true)", v, ok, uid.String())
	}
	if v, ok := storedRef(pdeclScheduleOwnerActor, uid); ok || v != "" {
		t.Fatalf("storedRef(EncodeUserRef) = (%q, %v), want (\"\", false)", v, ok)
	}

	f := eq(ColSubjectRef, "agent-1")
	if f.Column != ColSubjectRef || f.Op != model.OpEq || f.Value != "agent-1" {
		t.Fatalf("eq() = %+v", f)
	}
	leaves := pdeclLeaves(pdeclNoneName, "a", "b")
	if len(leaves) != 2 || leaves[0].Path != "a" || leaves[1].Path != "b" {
		t.Fatalf("pdeclLeaves() = %+v", leaves)
	}
}

func TestOrchestrationRetirementStepNilData(t *testing.T) {
	req := auth.RetirementRequest{Tenant: "t1", User: "u1"}
	if _, err := RetirementStep(nil).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil func expected error")
	}
	if _, err := RetirementStep(func() api.ModuleData { return nil }).RetireUser(context.Background(), req); err == nil {
		t.Fatalf("RetireUser with nil ModuleData expected error")
	}
}

func TestOrchestrationDeclaredAutonomy(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("01960000-0000-7000-8000-000000000010")

	if got, err := DeclaredAutonomy(ctx, nil, tenant, "agent-1"); err == nil || got.State != "unknown" {
		t.Fatalf("nil data = (%+v, %v), want unknown+error", got, err)
	}

	data := &orchFakeModuleData{scope: &orchFakeScope{repo: &orchFakeGenericRepo{}}}
	for _, tc := range []struct {
		name   string
		tenant model.TenantID
		ref    string
	}{
		{name: "zero tenant", tenant: "", ref: "agent-1"},
		{name: "blank ref", tenant: tenant, ref: "   "},
		{name: "too long ref", tenant: tenant, ref: strings.Repeat("a", maxRefLen+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DeclaredAutonomy(ctx, data, tc.tenant, tc.ref)
			if err != nil || got.State != "unknown" {
				t.Fatalf("DeclaredAutonomy = (%+v, %v), want unknown+nil", got, err)
			}
		})
	}

	// none_declared
	got, err := DeclaredAutonomy(ctx, data, tenant, "agent-1")
	if err != nil || got.State != "none_declared" || got.Scheduled || got.Autonomous {
		t.Fatalf("none_declared got (%+v, %v)", got, err)
	}

	// declared manual (scheduled but not autonomous)
	data.scope.repo.rows = []model.Record{{ColTriggerKind: "manual"}}
	got, err = DeclaredAutonomy(ctx, data, tenant, "agent-1")
	if err != nil || got.State != "declared" || !got.Scheduled || got.Autonomous {
		t.Fatalf("manual schedule got (%+v, %v)", got, err)
	}

	// declared cron (scheduled and autonomous)
	data.scope.repo.rows = []model.Record{{ColTriggerKind: "cron"}}
	got, err = DeclaredAutonomy(ctx, data, tenant, "agent-1")
	if err != nil || got.State != "declared" || !got.Scheduled || !got.Autonomous {
		t.Fatalf("cron schedule got (%+v, %v)", got, err)
	}

	// partial with event trigger
	data.scope.repo.rows = []model.Record{{ColTriggerKind: "event"}}
	data.scope.repo.page = model.Page{HasMore: true}
	got, err = DeclaredAutonomy(ctx, data, tenant, "agent-1")
	if err != nil || got.State != "partial" || !got.Scheduled || !got.Autonomous {
		t.Fatalf("partial schedule got (%+v, %v)", got, err)
	}

	// store error -> unknown + err
	data.scope.repo.err = errors.New("db down")
	got, err = DeclaredAutonomy(ctx, data, tenant, "agent-1")
	if err == nil || got.State != "unknown" {
		t.Fatalf("store error got (%+v, %v), want unknown+err", got, err)
	}
}
