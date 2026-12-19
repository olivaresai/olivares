// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package holdtest

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

type fakeHoldStore struct {
	mu        sync.Mutex
	rows      []model.Record
	extErr    error
	createErr error
}

func (s *fakeHoldStore) View(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	return fn(&fakeHoldScope{st: s})
}

func (s *fakeHoldStore) Mutate(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	return fn(&fakeHoldScope{st: s})
}

type fakeHoldScope struct {
	store.Scope
	st *fakeHoldStore
}

func (s *fakeHoldScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	if s.st.extErr != nil {
		return nil, s.st.extErr
	}
	if kind != complianceschema.LegalHoldKind {
		return nil, errors.New("unexpected kind")
	}
	return &fakeHoldRepo{st: s.st}, nil
}

type fakeHoldRepo struct {
	store.GenericRepo
	st *fakeHoldStore
}

func (r *fakeHoldRepo) Create(_ context.Context, rec model.Record) (model.Record, error) {
	r.st.mu.Lock()
	defer r.st.mu.Unlock()
	if r.st.createErr != nil {
		return nil, r.st.createErr
	}
	cp := make(model.Record, len(rec)+1)
	for k, v := range rec {
		cp[k] = v
	}
	if cp.String(model.ColID) == "" {
		cp[model.ColID] = model.NewID().String()
	}
	r.st.rows = append(r.st.rows, cp)
	return cp, nil
}

func (r *fakeHoldRepo) List(_ context.Context, _ model.Query) ([]model.Record, model.Page, error) {
	r.st.mu.Lock()
	defer r.st.mu.Unlock()
	out := make([]model.Record, 0, len(r.st.rows))
	for _, row := range r.st.rows {
		cp := make(model.Record, len(row))
		for k, v := range row {
			cp[k] = v
		}
		out = append(out, cp)
	}
	return out, model.Page{}, nil
}

func TestSubjectAndHoldRecord(t *testing.T) {
	sub := Subject(complianceschema.SubjectKindAgent, "agent-42")
	if sub.Scope != complianceschema.HoldScopeSubject || sub.SubjectKind != complianceschema.SubjectKindAgent || sub.SubjectRef != "agent-42" || sub.DataClass != "" {
		t.Fatalf("Subject() = %+v", sub)
	}

	subRec := sub.record()
	if subRec.String(complianceschema.ColLHScopeKind) != complianceschema.HoldScopeSubject ||
		subRec.String(complianceschema.ColSubjectKind) != complianceschema.SubjectKindAgent ||
		subRec.String(complianceschema.ColSubjectRef) != "agent-42" ||
		subRec.String(complianceschema.ColStatus) != complianceschema.HoldStatusActive {
		t.Fatalf("subject record = %+v", subRec)
	}
	if _, hasClass := subRec[complianceschema.ColDataClass]; hasClass {
		t.Fatalf("subject record unexpectedly set data_class: %+v", subRec)
	}

	classRec := (Hold{Scope: complianceschema.HoldScopeClass, DataClass: complianceschema.ClassAgentMemory}).record()
	if classRec.String(complianceschema.ColDataClass) != complianceschema.ClassAgentMemory {
		t.Fatalf("class record data_class = %q, want %q", classRec.String(complianceschema.ColDataClass), complianceschema.ClassAgentMemory)
	}
	if _, hasSubj := classRec[complianceschema.ColSubjectKind]; hasSubj {
		t.Fatalf("class record unexpectedly set subject_kind: %+v", classRec)
	}

	tenantRec := (Hold{Scope: complianceschema.HoldScopeTenant}).record()
	if tenantRec.String(complianceschema.ColLHScopeKind) != complianceschema.HoldScopeTenant {
		t.Fatalf("tenant record scope = %q", tenantRec.String(complianceschema.ColLHScopeKind))
	}
}

func TestPlaceSuccessAndErrors(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	st := &fakeHoldStore{}

	if err := Place(context.Background(), st, tenant, Subject(complianceschema.SubjectKindUser, "u1")); err != nil {
		t.Fatalf("Place() error = %v", err)
	}
	if len(st.rows) != 1 || st.rows[0].String(complianceschema.ColSubjectRef) != "u1" {
		t.Fatalf("stored rows = %+v", st.rows)
	}

	extErr := errors.New("ext unavailable")
	st.extErr = extErr
	if err := Place(context.Background(), st, tenant, Subject(complianceschema.SubjectKindUser, "u2")); !errors.Is(err, extErr) {
		t.Fatalf("Place() ext error = %v, want %v", err, extErr)
	}

	createErr := errors.New("create failed")
	st.extErr = nil
	st.createErr = createErr
	if err := Place(context.Background(), st, tenant, Subject(complianceschema.SubjectKindUser, "u3")); !errors.Is(err, createErr) {
		t.Fatalf("Place() create error = %v, want %v", err, createErr)
	}
}

func TestPlaceDuringImmediateAnswerAndWait(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	st := &fakeHoldStore{}

	p1 := PlaceDuring(t, st, tenant, Subject(complianceschema.SubjectKindSession, "s1"), func() bool { return true })
	if !p1.Answered {
		t.Fatal("PlaceDuring() Answered = false, want true")
	}
	if !p1.Wait(t) {
		t.Fatal("Placement.Wait() = false, want true")
	}

	p2 := PlaceDuring(t, st, tenant, Subject(complianceschema.SubjectKindSession, "s2"), func() bool { return false })
	if !p2.Answered {
		t.Fatal("PlaceDuring() Answered = false, want true")
	}
	if p2.Wait(t) {
		t.Fatal("Placement.Wait() = true, want false")
	}
}

func TestSubjectGateAndClassGateUnboundReturnError(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	var sg SubjectGate
	if held, err := sg.Check(context.Background(), tenant, complianceschema.SubjectKindAgent, "a1"); err == nil || held {
		t.Fatalf("unbound SubjectGate.Check() = (%v, %v), want (false, err)", held, err)
	}
	var cg ClassGate
	if held, refs, err := cg.Check(context.Background(), tenant, complianceschema.SubjectKindAgent, "a1", complianceschema.ClassAgentMemory); err == nil || held || refs != nil {
		t.Fatalf("unbound ClassGate.Check() = (%v, %v, %v), want (false, nil, err)", held, refs, err)
	}
}

func TestSubjectGateAndClassGateBoundWithRecords(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	st := &fakeHoldStore{}
	if err := Place(context.Background(), st, tenant, Subject(complianceschema.SubjectKindAgent, "agent-1")); err != nil {
		t.Fatalf("Place(subject) error = %v", err)
	}
	if err := Place(context.Background(), st, tenant, Hold{
		Scope:     complianceschema.HoldScopeClass,
		DataClass: complianceschema.ClassAgentMemory,
	}); err != nil {
		t.Fatalf("Place(class) error = %v", err)
	}

	recs := Records(st)
	var sg SubjectGate
	sg.Records.Store(recs)
	held, err := sg.Check(context.Background(), tenant, complianceschema.SubjectKindAgent, "agent-1")
	if err != nil || !held {
		t.Fatalf("SubjectGate.Check(held) = (%v, %v), want (true, nil)", held, err)
	}
	held, err = sg.Check(context.Background(), tenant, complianceschema.SubjectKindAgent, "agent-other")
	if err != nil || held {
		t.Fatalf("SubjectGate.Check(unheld) = (%v, %v), want (false, nil)", held, err)
	}

	var cg ClassGate
	cg.Records.Store(recs)
	held, refs, err := cg.Check(context.Background(), tenant, complianceschema.SubjectKindAgent, "agent-other", complianceschema.ClassAgentMemory)
	if err != nil || !held || len(refs) != 1 {
		t.Fatalf("ClassGate.Check(class) = (%v, %+v, %v), want (true, 1 ref, nil)", held, refs, err)
	}
	if refs[0].ScopeKind != complianceschema.HoldScopeClass || refs[0].MatterRef != "matter-hold-window" || refs[0].ID == "" {
		t.Fatalf("unexpected HoldRef: %+v", refs[0])
	}
	held, refs, err = cg.Check(context.Background(), tenant, complianceschema.SubjectKindAgent, "agent-other", complianceschema.ClassVoiceSession)
	if err != nil || held || len(refs) != 0 {
		t.Fatalf("ClassGate.Check(unheld) = (%v, %+v, %v), want (false, nil, nil)", held, refs, err)
	}
}
