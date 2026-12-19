// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package orchestration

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

type p34Registry struct {
	descs   []model.EntityDescriptor
	failAt  int
	failErr error
}

func (r *p34Registry) Register(d model.EntityDescriptor) error {
	if r.failErr != nil && len(r.descs) == r.failAt {
		return r.failErr
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *p34Registry) Migrations(string, fs.FS) error { return nil }
func (r *p34Registry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p34Registry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p34Registry) RolloutControl(store.RolloutControl) error             { return nil }

type p34GenericRepo struct {
	store.GenericRepo
	records []model.Record
	page    model.Page
	err     error
}

func (r p34GenericRepo) List(context.Context, model.Query) ([]model.Record, model.Page, error) {
	return r.records, r.page, r.err
}

type p34Scope struct {
	store.Scope
	repo store.GenericRepo
	err  error
}

func (s p34Scope) Ext(model.Kind) (store.GenericRepo, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.repo, nil
}

type p34ModuleData struct {
	viewFn   func(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
	mutateFn func(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
}

func (d p34ModuleData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.viewFn(ctx, tenant, fn)
}

func (d p34ModuleData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.mutateFn(ctx, tenant, fn)
}

func TestRegisterAndDescriptorInvariantsP34(t *testing.T) {
	reg := &p34Registry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descs) == 0 {
		t.Fatal("Register() registered zero descriptors")
	}

	byKind := map[model.Kind]model.EntityDescriptor{}
	for _, d := range reg.descs {
		if _, dup := byKind[d.Kind]; dup {
			t.Errorf("duplicate descriptor registered for kind %q", d.Kind)
		}
		byKind[d.Kind] = d
	}

	requiredKinds := []model.Kind{
		RelationKind,
		ScheduleKind,
		DecisionKind,
		OperationKind,
		OutboxKind,
		RunTargetBindingKind,
		AdmissionFenceKind,
		ActivationClaimKind,
		WorkflowKind,
		WfRunKind,
		SessionScheduleKind,
	}
	for _, k := range requiredKinds {
		if _, ok := byKind[k]; !ok {
			t.Errorf("Register() did not register required kind %q", k)
		}
	}

	boom := errors.New("register failed")
	failReg := &p34Registry{failAt: 0, failErr: boom}
	if err := Register(failReg); !errors.Is(err, boom) {
		t.Fatalf("Register(failReg) = %v, want %v", err, boom)
	}
}

func TestWireShapesAndStepKindTableP34(t *testing.T) {
	shapes := WireShapes()
	for _, key := range []string{"steps", "run_steps", "schedule", "participant"} {
		if shapes[key] == nil {
			t.Errorf("WireShapes() missing key %q", key)
		}
	}

	kinds := stepConfigs.Kinds()
	if len(kinds) == 0 {
		t.Fatal("stepConfigs.Kinds() returned empty slice")
	}
	if !slices.IsSorted(kinds) {
		t.Fatalf("stepConfigs.Kinds() is not sorted: %v", kinds)
	}
	for _, k := range kinds {
		if decl, ok := stepConfigs.Variant(k); !ok || decl == nil {
			t.Errorf("stepConfigs.Variant(%q) = (%v, %v), want non-nil true", k, decl, ok)
		}
		if shapes["step:"+k] == nil {
			t.Errorf("WireShapes() missing step:%s", k)
		}
	}
	if decl, ok := stepConfigs.Variant("nonexistent.kind"); ok || decl != nil {
		t.Errorf("stepConfigs.Variant(nonexistent) = (%v, %v), want nil false", decl, ok)
	}
}

func TestRetirementCoversAndStepHelpersP34(t *testing.T) {
	covers := RetirementCovers()
	if len(covers) == 0 {
		t.Fatal("RetirementCovers() returned empty slice")
	}
	for _, c := range covers {
		if !strings.Contains(c, ".") {
			t.Errorf("RetirementCovers() entry %q missing kind.column separator", c)
		}
	}

	stepNil := RetirementStep(nil)
	if stepNil.Module() != retirementModule {
		t.Fatalf("Module() = %q, want %q", stepNil.Module(), retirementModule)
	}
	if _, err := stepNil.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil {
		t.Error("expected error when RetirementStep has nil data provider")
	}
	stepNilData := RetirementStep(func() api.ModuleData { return nil })
	if _, err := stepNilData.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil {
		t.Error("expected error when RetirementStep data provider returns nil")
	}

	if !always(model.Record{}) {
		t.Error("always() returned false")
	}
	if runUnfinished(model.Record{ColWrStatus: RunStatusCompleted}) {
		t.Error("completed run should not be unfinished")
	}
	if runUnfinished(model.Record{ColWrStatus: RunStatusFailed}) {
		t.Error("failed run should not be unfinished")
	}
	if !runUnfinished(model.Record{ColWrStatus: "running"}) {
		t.Error("running run should be unfinished")
	}

	uid := model.ID("user-123")
	if v, ok := storedRef(model.Ref(model.EncodeUserID, model.ClassObligation), uid); !ok || v != uid.String() {
		t.Errorf("storedRef(EncodeUserID) = (%q, %v), want (%q, true)", v, ok, uid.String())
	}
	if v, ok := storedRef(model.Ref(model.EncodeUserRef, model.ClassObligation), uid); ok || v != "" {
		t.Errorf("storedRef(EncodeUserRef) = (%q, %v), want ('', false)", v, ok)
	}
}

func TestDeclaredAutonomyGuardsAndStatesP34(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tenant-1")

	// Nil ModuleData returns unknown + error.
	if got, err := DeclaredAutonomy(ctx, nil, tenant, "agent-1"); err == nil || got.State != "unknown" {
		t.Fatalf("nil data: got=%+v err=%v", got, err)
	}

	// Zero tenant, blank ref, or overlong ref returns unknown + nil without calling View.
	called := false
	guardData := p34ModuleData{
		viewFn: func(context.Context, model.TenantID, func(store.Scope) error) error {
			called = true
			return nil
		},
	}
	for _, tc := range []struct {
		tid model.TenantID
		ref string
	}{
		{"", "agent-1"},
		{tenant, "   "},
		{tenant, strings.Repeat("a", maxRefLen+1)},
	} {
		got, err := DeclaredAutonomy(ctx, guardData, tc.tid, tc.ref)
		if err != nil || got.State != "unknown" {
			t.Errorf("guard(%q, len=%d): got=%+v err=%v", tc.tid, len(tc.ref), got, err)
		}
	}
	if called {
		t.Fatal("View should not have been called for invalid guard inputs")
	}

	// View/Ext error propagates with State="unknown".
	viewErr := errors.New("ext unavailable")
	errData := p34ModuleData{
		viewFn: func(ctx context.Context, tid model.TenantID, fn func(store.Scope) error) error {
			return fn(p34Scope{err: viewErr})
		},
	}
	if got, err := DeclaredAutonomy(ctx, errData, tenant, "agent-1"); !errors.Is(err, viewErr) || got.State != "unknown" {
		t.Fatalf("Ext error: got=%+v err=%v", got, err)
	}

	// none_declared, declared (manual vs cron), and partial.
	makeData := func(recs []model.Record, hasMore bool) api.ModuleData {
		return p34ModuleData{
			viewFn: func(ctx context.Context, tid model.TenantID, fn func(store.Scope) error) error {
				return fn(p34Scope{repo: p34GenericRepo{records: recs, page: model.Page{HasMore: hasMore}}})
			},
		}
	}

	none, err := DeclaredAutonomy(ctx, makeData(nil, false), tenant, "agent-1")
	if err != nil || none.State != "none_declared" || none.Scheduled || none.Autonomous {
		t.Fatalf("none_declared: %+v err=%v", none, err)
	}

	manual, err := DeclaredAutonomy(ctx, makeData([]model.Record{{ColTriggerKind: "manual"}}, false), tenant, "agent-1")
	if err != nil || manual.State != "declared" || !manual.Scheduled || manual.Autonomous {
		t.Fatalf("manual schedule: %+v err=%v", manual, err)
	}

	partial, err := DeclaredAutonomy(ctx, makeData([]model.Record{{ColTriggerKind: "cron"}}, true), tenant, "agent-1")
	if err != nil || partial.State != "partial" || !partial.Scheduled || !partial.Autonomous {
		t.Fatalf("partial cron schedule: %+v err=%v", partial, err)
	}
}
