// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package holdtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

type p46FakeRepo struct {
	store.GenericRepo
	created []model.Record
	err     error
}

func (r *p46FakeRepo) Create(_ context.Context, rec model.Record) (model.Record, error) {
	if r.err != nil {
		return nil, r.err
	}
	r.created = append(r.created, rec)
	return rec, nil
}

type p46FakeScope struct {
	store.Scope
	repo     *p46FakeRepo
	extKind  model.Kind
	extErr   error
	tenantID model.TenantID
}

func (s *p46FakeScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	s.extKind = kind
	if s.extErr != nil {
		return nil, s.extErr
	}
	return s.repo, nil
}

type p46FakeMutator struct {
	scope     *p46FakeScope
	mutateErr error
	tenant    model.TenantID
}

func (m *p46FakeMutator) Mutate(_ context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	m.tenant = tenant
	if m.mutateErr != nil {
		return m.mutateErr
	}
	return fn(m.scope)
}

func TestSubjectAndHoldRecordShapesP46(t *testing.T) {
	subj := Subject("agent", "agent-p46")
	if subj.Scope != complianceschema.HoldScopeSubject || subj.SubjectKind != "agent" || subj.SubjectRef != "agent-p46" {
		t.Fatalf("Subject() = %+v, unexpected fields", subj)
	}
	rec := subj.record()
	if rec[complianceschema.ColLHScopeKind] != complianceschema.HoldScopeSubject {
		t.Fatalf("scope_kind = %v, want %q", rec[complianceschema.ColLHScopeKind], complianceschema.HoldScopeSubject)
	}
	if rec[complianceschema.ColStatus] != complianceschema.HoldStatusActive {
		t.Fatalf("status = %v, want %q", rec[complianceschema.ColStatus], complianceschema.HoldStatusActive)
	}
	if rec[complianceschema.ColSubjectKind] != "agent" || rec[complianceschema.ColSubjectRef] != "agent-p46" {
		t.Fatalf("subject columns = (%v, %v), want (agent, agent-p46)", rec[complianceschema.ColSubjectKind], rec[complianceschema.ColSubjectRef])
	}
	if _, hasClass := rec[complianceschema.ColDataClass]; hasClass {
		t.Fatal("subject hold record should not populate data_class")
	}

	classHold := Hold{Scope: complianceschema.HoldScopeClass, DataClass: "transcript"}
	classRec := classHold.record()
	if classRec[complianceschema.ColDataClass] != "transcript" {
		t.Fatalf("data_class = %v, want transcript", classRec[complianceschema.ColDataClass])
	}
	if _, hasSubj := classRec[complianceschema.ColSubjectKind]; hasSubj {
		t.Fatal("class hold record should not populate subject_kind")
	}

	tenantHold := Hold{Scope: complianceschema.HoldScopeTenant}
	tenantRec := tenantHold.record()
	if tenantRec[complianceschema.ColLHScopeKind] != complianceschema.HoldScopeTenant {
		t.Fatalf("tenant scope_kind = %v, want %q", tenantRec[complianceschema.ColLHScopeKind], complianceschema.HoldScopeTenant)
	}
	if _, hasSubj := tenantRec[complianceschema.ColSubjectKind]; hasSubj {
		t.Fatal("tenant hold record should not populate subject_kind")
	}
	if _, hasClass := tenantRec[complianceschema.ColDataClass]; hasClass {
		t.Fatal("tenant hold record should not populate data_class")
	}
}

func TestPlaceCreatesRecordAndPropagatesErrorsP46(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tenant-p46")
	hold := Subject("session", "sess-46")

	repo := &p46FakeRepo{}
	sc := &p46FakeScope{repo: repo, tenantID: tenant}
	mut := &p46FakeMutator{scope: sc}

	if err := Place(ctx, mut, tenant, hold); err != nil {
		t.Fatalf("Place() unexpected error: %v", err)
	}
	if mut.tenant != tenant {
		t.Fatalf("Mutate tenant = %q, want %q", mut.tenant, tenant)
	}
	if sc.extKind != complianceschema.LegalHoldKind {
		t.Fatalf("Ext kind = %q, want %q", sc.extKind, complianceschema.LegalHoldKind)
	}
	if len(repo.created) != 1 || repo.created[0][complianceschema.ColSubjectRef] != "sess-46" {
		t.Fatalf("created records = %v, want 1 record for sess-46", repo.created)
	}

	wantExtErr := errors.New("ext unavailable")
	sc.extErr = wantExtErr
	if err := Place(ctx, mut, tenant, hold); !errors.Is(err, wantExtErr) {
		t.Fatalf("Place() ext error = %v, want %v", err, wantExtErr)
	}
	sc.extErr = nil

	wantCreateErr := errors.New("create failed")
	repo.err = wantCreateErr
	if err := Place(ctx, mut, tenant, hold); !errors.Is(err, wantCreateErr) {
		t.Fatalf("Place() create error = %v, want %v", err, wantCreateErr)
	}
	repo.err = nil

	wantMutateErr := errors.New("mutate failed")
	mut.mutateErr = wantMutateErr
	if err := Place(ctx, mut, tenant, hold); !errors.Is(err, wantMutateErr) {
		t.Fatalf("Place() mutate error = %v, want %v", err, wantMutateErr)
	}
}

func TestSubjectGateCheckNilRecordsReturnsErrorP46(t *testing.T) {
	var gate SubjectGate
	held, err := gate.Check(context.Background(), model.TenantID("tenant-p46"), "agent", "agent-1")
	if held {
		t.Fatal("expected held = false when Records is nil")
	}
	if err == nil || !strings.Contains(err.Error(), "no stored holds bound") {
		t.Fatalf("Check() error = %v, want 'no stored holds bound'", err)
	}
}

func TestClassGateCheckNilRecordsReturnsErrorP46(t *testing.T) {
	var gate ClassGate
	held, holds, err := gate.Check(context.Background(), model.TenantID("tenant-p46"), "agent", "agent-1", "knowledge")
	if held {
		t.Fatal("expected held = false when Records is nil")
	}
	if holds != nil {
		t.Fatalf("expected nil holds slice, got %v", holds)
	}
	if err == nil || !strings.Contains(err.Error(), "no stored holds bound") {
		t.Fatalf("Check() error = %v, want 'no stored holds bound'", err)
	}
}

func TestPlaceDuringImmediateAnswerAndWaitP46(t *testing.T) {
	tenant := model.TenantID("tenant-p46-during")
	hold := Subject("agent", "agent-99")

	for _, materialVal := range []bool{true, false} {
		repo := &p46FakeRepo{}
		sc := &p46FakeScope{repo: repo, tenantID: tenant}
		mut := &p46FakeMutator{scope: sc}

		p := PlaceDuring(t, mut, tenant, hold, func() bool { return materialVal })
		if !p.Answered {
			t.Fatalf("material=%v: expected Answered = true for unblocked Mutate", materialVal)
		}
		if got := p.Wait(t); got != materialVal {
			t.Fatalf("material=%v: Wait() = %v, want %v", materialVal, got, materialVal)
		}
		if len(repo.created) != 1 {
			t.Fatalf("material=%v: created = %d, want 1", materialVal, len(repo.created))
		}
	}
}
