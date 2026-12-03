// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type guardianRepoFault struct {
	store.GenericRepo
	remaining   int
	err         error
	createErr   error
	updates     int
	onUpdate    func()
	onCreate    func()
	listResults []model.Record
	listCalls   int
	createCalls int
	emptyFirst  bool
}

func (r *guardianRepoFault) Create(ctx context.Context, rec model.Record) (model.Record, error) {
	r.createCalls++
	if r.onCreate != nil {
		r.onCreate()
	}
	if r.createErr != nil {
		return nil, r.createErr
	}
	return r.GenericRepo.Create(ctx, rec)
}

func (r *guardianRepoFault) List(ctx context.Context, q model.Query) ([]model.Record, model.Page, error) {
	if r.emptyFirst && r.listCalls == 0 {
		r.listCalls++
		return nil, model.Page{}, nil
	}
	if len(r.listResults) > 0 {
		i := r.listCalls
		if i >= len(r.listResults) {
			i = len(r.listResults) - 1
		}
		r.listCalls++
		return []model.Record{r.listResults[i]}, model.Page{}, nil
	}
	return r.GenericRepo.List(ctx, q)
}

func (r *guardianRepoFault) Update(ctx context.Context, rec model.Record) (model.Record, error) {
	r.updates++
	if r.onUpdate != nil {
		r.onUpdate()
	}
	if r.remaining != 0 {
		if r.remaining > 0 {
			r.remaining--
		}
		return nil, r.err
	}
	return r.GenericRepo.Update(ctx, rec)
}

type guardianTransitionScope struct {
	store.Scope
	repo      *guardianRepoFault
	audit     *guardianAuditFault
	faultKind model.Kind
	advance   time.Duration //nolint:unused // used by enterprise overlay module-overlay/governance/approval_change_record_guardian_transaction_enterprise_test.go
	extErr    error
}

type guardianAuditFault struct {
	store.AuditLog
	action    string
	remaining int
}

func (a *guardianAuditFault) Append(ctx context.Context, draft model.AuditDraft) (model.AuditEvent, error) {
	if a.remaining > 0 && (draft.Action == a.action || (a.action == "" && draft.Action == "governance.guardian.execute")) {
		a.remaining--
		return model.AuditEvent{}, store.ErrConflict
	}
	return a.AuditLog.Append(ctx, draft)
}

func (s *guardianTransitionScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	if s.extErr != nil {
		return nil, s.extErr
	}
	repo, err := s.Scope.Ext(kind)
	if (s.faultKind == "" && kind == guardianActionKind) || s.faultKind == kind {
		s.repo.GenericRepo = repo
		return s.repo, err
	}
	return repo, err
}

func (s *guardianTransitionScope) Audit() store.AuditLog {
	if s.audit != nil {
		s.audit.AuditLog = s.Scope.Audit()
		return s.audit
	}
	return s.Scope.Audit()
}

func (s *guardianTransitionScope) LockTransaction(ctx context.Context, key string) error {
	return s.Scope.(store.TransactionLocker).LockTransaction(ctx, key)
}

func TestChangeRecordDecisionConflictRetryRefreshesTheState(t *testing.T) {
	f := newGuardianFixture(t)
	var approvalID model.ID
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		if _, err := sc.Policies().Create(context.Background(), model.Policy{
			Name: "decision change record", Kind: "approval", Enabled: true,
			Spec: map[string]any{
				"required_approvals": 1,
				"match":              map[string]any{"action": "gitpublish.push"},
				"change_record":      map[string]any{"system": "servicenow", "key": "CHG0030001"},
			},
		}); err != nil {
			return err
		}
		dto, err := f.m.openApprovalRecord(context.Background(), sc, model.ActorSystem, model.ActorSystem, "", createApprovalRequest{
			Action: "gitpublish.push", SubjectKind: "gitpublish.target", SubjectRef: "prod", Reason: "conflict refresh",
		}, 0, model.NewTimestamp(intBase))
		approvalID = model.ID(dto.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	state, first := "Scheduled", true
	f.m.UseChangeRecordReader(func(context.Context, model.TenantID, string, string, string) (ChangeRecord, error) {
		current := state
		if first {
			first = false
			state = "Canceled"
		}
		return ChangeRecord{State: current}, nil
	})
	fault := &guardianRepoFault{remaining: 1, err: store.ErrConflict}
	data := cedarEpochModuleData{st: f.st, mutateWrap: func(sc store.Scope) store.Scope {
		return &guardianTransitionScope{Scope: sc, repo: fault, faultKind: approvalKind}
	}}
	f.m.UseData(data)
	mc := api.ModuleContext{
		Tenant: f.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()},
		Data: api.NewScopedData(f.st, f.tenant),
	}
	_, err := f.m.decideApproval(context.Background(), approvalTenantData{data: data, tenant: f.tenant}, mc, approvalID, ApprovalDecisionRequest{Decision: "approve"}, true, false)
	if err == nil || !strings.Contains(err.Error(), "Canceled") {
		t.Fatalf("decision after a Scheduled-to-Canceled conflict = %v, want the current refusal", err)
	}
	if fault.remaining != 0 {
		t.Fatal("the decision conflict was not injected")
	}
}

func TestChangeRecordCoversRechecksObservationWindow(t *testing.T) {
	spec := changeRecordSpec{System: "servicenow", Key: "CHG0030001"}
	seen := &changeRecordObservation{spec: spec, state: "Scheduled", end: intBase.Add(time.Minute)}
	if !changeRecordCovers(&spec, seen, model.NewTimestamp(intBase)) {
		t.Fatal("a valid observation is not covered")
	}
	if changeRecordCovers(&spec, seen, model.NewTimestamp(intBase.Add(2*time.Minute))) {
		t.Fatal("an observation whose window closed is still covered")
	}
}

func TestChangeRecordDecisionReanchorsTimeOnTransactionEntry(t *testing.T) {
	f := newGuardianFixture(t)
	var approvalID model.ID
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		if _, err := sc.Policies().Create(context.Background(), model.Policy{
			Name: "decision entry clock", Kind: "approval", Enabled: true,
			Spec: map[string]any{
				"required_approvals": 1,
				"match":              map[string]any{"action": "gitpublish.push"},
				"change_record":      map[string]any{"system": "servicenow", "key": "CHG0030001"},
			},
		}); err != nil {
			return err
		}
		dto, err := f.m.openApprovalRecord(context.Background(), sc, model.ActorSystem, model.ActorSystem, "", createApprovalRequest{
			Action: "gitpublish.push", SubjectKind: "gitpublish.target", SubjectRef: "prod", Reason: "entry clock",
		}, 0, model.NewTimestamp(intBase))
		approvalID = model.ID(dto.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.m.UseChangeRecordReader(func(context.Context, model.TenantID, string, string, string) (ChangeRecord, error) {
		return ChangeRecord{State: "Scheduled", End: intBase.Add(time.Hour)}, nil
	})
	calls := 0
	data := cedarEpochModuleData{st: f.st, mutateWrap: func(sc store.Scope) store.Scope {
		calls++
		if calls == 2 {
			f.clock.mu.Lock()
			f.clock.t = f.clock.t.Add(2 * time.Hour)
			f.clock.mu.Unlock()
		}
		return sc
	}}
	f.m.UseData(data)
	mc := api.ModuleContext{
		Tenant: f.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()},
		Data: api.NewScopedData(f.st, f.tenant),
	}
	_, err := f.m.decideApproval(context.Background(), approvalTenantData{data: data, tenant: f.tenant}, mc, approvalID, ApprovalDecisionRequest{Decision: "approve"}, true, false)
	if err == nil || !strings.Contains(err.Error(), "window") || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("decision after the transaction-entry window closed = %v, want a closed-window refusal", err)
	}
}

func TestChangeRecordDecisionRefreshesAClosedWindow(t *testing.T) {
	f := newGuardianFixture(t)
	var approvalID model.ID
	if err := f.st.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		if _, err := sc.Policies().Create(context.Background(), model.Policy{
			Name: "decision change window", Kind: "approval", Enabled: true,
			Spec: map[string]any{
				"required_approvals": 1,
				"match":              map[string]any{"action": "gitpublish.push"},
				"change_record":      map[string]any{"system": "servicenow", "key": "CHG0030001"},
			},
		}); err != nil {
			return err
		}
		dto, err := f.m.openApprovalRecord(context.Background(), sc, model.ActorSystem, model.ActorSystem, "", createApprovalRequest{
			Action: "gitpublish.push", SubjectKind: "gitpublish.target", SubjectRef: "prod", Reason: "closed window",
		}, 0, model.NewTimestamp(intBase))
		approvalID = model.ID(dto.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.m.UseChangeRecordReader(func(context.Context, model.TenantID, string, string, string) (ChangeRecord, error) {
		return ChangeRecord{State: "Scheduled", End: intBase.Add(3 * time.Minute)}, nil
	})
	fault := &guardianRepoFault{remaining: 1, err: store.ErrConflict, onUpdate: func() {
		f.clock.mu.Lock()
		f.clock.t = f.clock.t.Add(3 * time.Minute)
		f.clock.mu.Unlock()
	}}
	data := cedarEpochModuleData{st: f.st, mutateWrap: func(sc store.Scope) store.Scope {
		return &guardianTransitionScope{Scope: sc, repo: fault, faultKind: approvalKind}
	}}
	f.m.UseData(data)
	mc := api.ModuleContext{
		Tenant: f.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()},
		Data: api.NewScopedData(f.st, f.tenant),
	}
	_, err := f.m.decideApproval(context.Background(), approvalTenantData{data: data, tenant: f.tenant}, mc, approvalID, ApprovalDecisionRequest{Decision: "approve"}, true, false)
	if err == nil || !strings.Contains(err.Error(), "window") || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("decision after the change window closed = %v, want a closed-window refusal", err)
	}
	var approval model.Record
	if err := f.st.View(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		approval, err = repo.Get(context.Background(), approvalID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if approval.String(colStatus) != statusPending {
		t.Fatalf("approval after the closed-window refusal = %q, want pending", approval.String(colStatus))
	}
	decisions := 0
	if err := f.st.View(context.Background(), f.tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(context.Background(), 1, func(e model.AuditEvent) error {
			if e.Action == "governance.approval.decision" {
				decisions++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if decisions != 0 {
		t.Fatalf("decision ledger entries = %d, want none", decisions)
	}
}
