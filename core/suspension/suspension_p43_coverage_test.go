// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package suspension

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p43OrgReader struct {
	org model.Org
	err error
}

func (r p43OrgReader) Org(context.Context) (model.Org, error) {
	return r.org, r.err
}

type p43BaseStore struct {
	viewCalls     int
	mutateCalls   int
	custodyCalls  int
	exportCalls   int
	systemCalls   int
	authViewCalls int
	authMutCalls  int
	pingCalls     int
	closeCalls    int
	engine        store.Engine
	pingErr       error
	closeErr      error
}

func (s *p43BaseStore) View(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	s.viewCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) Mutate(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	s.mutateCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) Custody(_ context.Context, _ model.TenantID, fn func(store.CustodyScope) error) error {
	s.custodyCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) Export(_ context.Context, _ model.TenantID, fn func(store.ExportScope) error) error {
	s.exportCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) System(_ context.Context, fn func(store.SystemScope) error) error {
	s.systemCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) AuthView(_ context.Context, fn func(store.AuthScope) error) error {
	s.authViewCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) AuthMutate(_ context.Context, fn func(store.AuthScope) error) error {
	s.authMutCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43BaseStore) Leader() store.LeaderElector { return nil }
func (s *p43BaseStore) Engine() store.Engine        { return s.engine }
func (s *p43BaseStore) Ping(context.Context) error  { s.pingCalls++; return s.pingErr }
func (s *p43BaseStore) Close() error                { s.closeCalls++; return s.closeErr }

type p43StatusStore struct {
	*p43BaseStore
	auditStatus store.AuditSpoolStatus
	auditOK     bool
	auditErr    error
	dirStatus   store.DirectoryStatus
	dirOK       bool
	dirErr      error
}

func (s *p43StatusStore) AuditSpoolStatus(context.Context) (store.AuditSpoolStatus, bool, error) {
	return s.auditStatus, s.auditOK, s.auditErr
}

func (s *p43StatusStore) DirectoryStatus(context.Context) (store.DirectoryStatus, bool, error) {
	return s.dirStatus, s.dirOK, s.dirErr
}

type p43BarrierStore struct {
	*p43BaseStore
	barrierCalls int
	lastCheckNil bool
	destroyCalls int
}

func (s *p43BarrierStore) WithDispositionBarrier(
	ctx context.Context,
	_ model.TenantID,
	check func(store.Scope) error,
	destroy func(context.Context) error,
) error {
	s.barrierCalls++
	s.lastCheckNil = check == nil
	if check != nil {
		if err := check(nil); err != nil {
			return err
		}
	}
	if destroy != nil {
		s.destroyCalls++
		return destroy(ctx)
	}
	return nil
}

type p43SelectiveStore struct {
	*p43BaseStore
	coordCalls    int
	evidenceCalls int
}

func (s *p43SelectiveStore) MutateCoordination(
	_ context.Context,
	_ model.TenantID,
	_ store.TransactionLockPlan,
	fn func(store.CoordinationMutationScope) error,
) error {
	s.coordCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *p43SelectiveStore) MutateEvidenceOperation(
	_ context.Context,
	_ model.TenantID,
	_ store.EvidenceOperationPlan,
	fn func(store.EvidenceOperationMutationScope) error,
) error {
	s.evidenceCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func p43DiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestGuardNilInnerReturnsNilP43(t *testing.T) {
	t.Parallel()
	if got := Guard(nil, nil); got != nil {
		t.Fatalf("Guard(nil, nil) = %T, want nil", got)
	}
	if got := Guard(nil, p43DiscardLogger()); got != nil {
		t.Fatalf("Guard(nil, logger) = %T, want nil", got)
	}
}

func TestPassThroughTenantsBypassCheckP43(t *testing.T) {
	t.Parallel()
	base := &p43BaseStore{}
	g := &guardStore{inner: base, log: p43DiscardLogger()}

	if !g.passThrough("") {
		t.Fatal("expected zero tenant ID to pass through")
	}
	if !g.passThrough(model.SystemTenantID) {
		t.Fatal("expected system tenant ID to pass through")
	}
	if g.passThrough(model.TenantID("tenant-p43")) {
		t.Fatal("expected regular tenant ID not to pass through")
	}

	ctx := context.Background()
	for _, tid := range []model.TenantID{"", model.SystemTenantID} {
		var ranView, ranMutate, ranExport bool
		if err := g.View(ctx, tid, func(store.Scope) error { ranView = true; return nil }); err != nil || !ranView {
			t.Fatalf("View(%q) ran=%t err=%v", tid, ranView, err)
		}
		if err := g.Mutate(ctx, tid, func(store.Scope) error { ranMutate = true; return nil }); err != nil || !ranMutate {
			t.Fatalf("Mutate(%q) ran=%t err=%v", tid, ranMutate, err)
		}
		if err := g.Export(ctx, tid, func(store.ExportScope) error { ranExport = true; return nil }); err != nil || !ranExport {
			t.Fatalf("Export(%q) ran=%t err=%v", tid, ranExport, err)
		}
	}
	if base.viewCalls != 2 || base.mutateCalls != 2 || base.exportCalls != 2 {
		t.Fatalf("unexpected call counts: view=%d mutate=%d export=%d", base.viewCalls, base.mutateCalls, base.exportCalls)
	}
}

func TestCheckStatusOutcomesAndErrorsP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tenant := model.TenantID("tenant-check-p43")
	boom := errors.New("backend failure")

	for _, log := range []*slog.Logger{nil, p43DiscardLogger()} {
		g := &guardStore{log: log}

		if err := g.check(ctx, tenant, p43OrgReader{org: model.Org{Status: model.StatusActive}}); err != nil {
			t.Fatalf("active org returned err: %v", err)
		}

		err := g.check(ctx, tenant, p43OrgReader{org: model.Org{Status: model.StatusSuspended}})
		if !errors.Is(err, store.ErrTenantSuspended) {
			t.Fatalf("suspended org err = %v, want ErrTenantSuspended", err)
		}

		err = g.check(ctx, tenant, p43OrgReader{org: model.Org{Status: model.LifecycleStatus("corrupt")}})
		if !errors.Is(err, store.ErrTenantNotInService) {
			t.Fatalf("corrupt status err = %v, want ErrTenantNotInService", err)
		}
		if !strings.Contains(err.Error(), "corrupt") {
			t.Fatalf("corrupt status err missing status detail: %v", err)
		}

		err = g.check(ctx, tenant, p43OrgReader{err: store.ErrNotFound})
		if !errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrTenantSuspended) {
			t.Fatalf("missing org err = %v, want ErrNotFound without ErrTenantSuspended", err)
		}

		err = g.check(ctx, tenant, p43OrgReader{err: boom})
		if !errors.Is(err, boom) {
			t.Fatalf("arbitrary err = %v, want %v", err, boom)
		}
	}
}

func TestGuardDelegationAndOptionalStatusersP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pingErr := errors.New("ping fail")
	closeErr := errors.New("close fail")
	base := &p43BaseStore{
		engine:   store.EngineSQLite,
		pingErr:  pingErr,
		closeErr: closeErr,
	}
	wrapped := Guard(base, p43DiscardLogger())

	if wrapped.Engine() != store.EngineSQLite {
		t.Fatalf("Engine() = %v, want sqlite", wrapped.Engine())
	}
	if wrapped.Leader() != nil {
		t.Fatalf("Leader() = %v, want nil", wrapped.Leader())
	}
	if err := wrapped.Custody(ctx, model.TenantID("t1"), func(store.CustodyScope) error { return nil }); err != nil {
		t.Fatalf("Custody: %v", err)
	}
	if err := wrapped.System(ctx, func(store.SystemScope) error { return nil }); err != nil {
		t.Fatalf("System: %v", err)
	}
	if err := wrapped.AuthView(ctx, func(store.AuthScope) error { return nil }); err != nil {
		t.Fatalf("AuthView: %v", err)
	}
	if err := wrapped.AuthMutate(ctx, func(store.AuthScope) error { return nil }); err != nil {
		t.Fatalf("AuthMutate: %v", err)
	}
	if !errors.Is(wrapped.Ping(ctx), pingErr) {
		t.Fatalf("Ping did not forward error")
	}
	if !errors.Is(wrapped.Close(), closeErr) {
		t.Fatalf("Close did not forward error")
	}
	if base.custodyCalls != 1 || base.systemCalls != 1 || base.authViewCalls != 1 || base.authMutCalls != 1 || base.pingCalls != 1 || base.closeCalls != 1 {
		t.Fatalf("unexpected delegation counts: %+v", base)
	}

	if _, ok, err := wrapped.(store.AuditSpoolStatuser).AuditSpoolStatus(ctx); ok || err != nil {
		t.Fatalf("bare AuditSpoolStatus = (ok=%t, err=%v), want (false, nil)", ok, err)
	}
	if _, ok, err := wrapped.(store.DirectoryStatuser).DirectoryStatus(ctx); ok || err != nil {
		t.Fatalf("bare DirectoryStatus = (ok=%t, err=%v), want (false, nil)", ok, err)
	}

	stStore := &p43StatusStore{
		p43BaseStore: &p43BaseStore{},
		auditOK:      true,
		dirStatus:    store.DirectoryStatus{ExpectedGeneration: 7},
		dirOK:        true,
	}
	wrappedStatus := Guard(stStore, nil)
	if _, ok, err := wrappedStatus.(store.AuditSpoolStatuser).AuditSpoolStatus(ctx); !ok || err != nil {
		t.Fatalf("forwarded AuditSpoolStatus = (ok=%t, err=%v), want (true, nil)", ok, err)
	}
	ds, ok, err := wrappedStatus.(store.DirectoryStatuser).DirectoryStatus(ctx)
	if !ok || err != nil || ds.ExpectedGeneration != 7 {
		t.Fatalf("forwarded DirectoryStatus = (%+v, %t, %v)", ds, ok, err)
	}
}

func TestGuardDispositionBarrierAndSelectivePassThroughP43(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bInner := &p43BarrierStore{p43BaseStore: &p43BaseStore{}}
	bWrapped := Guard(bInner, p43DiscardLogger())
	barrier, ok := bWrapped.(store.DispositionBarrier)
	if !ok {
		t.Fatal("expected Guard to preserve DispositionBarrier")
	}
	if err := barrier.WithDispositionBarrier(ctx, model.TenantID("t-nil-check"), nil, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("WithDispositionBarrier(nil check): %v", err)
	}
	if !bInner.lastCheckNil || bInner.barrierCalls != 1 || bInner.destroyCalls != 1 {
		t.Fatalf("unexpected barrier state: %+v", bInner)
	}
	if err := barrier.WithDispositionBarrier(ctx, model.SystemTenantID, func(store.Scope) error { return nil }, nil); err != nil {
		t.Fatalf("WithDispositionBarrier(system passThrough): %v", err)
	}
	if bInner.barrierCalls != 2 {
		t.Fatalf("expected 2 barrier calls, got %d", bInner.barrierCalls)
	}

	sInner := &p43SelectiveStore{p43BaseStore: &p43BaseStore{}}
	sWrapped := Guard(sInner, p43DiscardLogger())
	sel, ok := sWrapped.(store.SelectiveMutator)
	if !ok {
		t.Fatal("expected Guard to preserve SelectiveMutator")
	}
	if err := sel.MutateCoordination(ctx, model.SystemTenantID, store.TransactionLockPlan{}, func(store.CoordinationMutationScope) error { return nil }); err != nil {
		t.Fatalf("MutateCoordination(system): %v", err)
	}
	if err := sel.MutateEvidenceOperation(ctx, "", store.EvidenceOperationPlan{}, func(store.EvidenceOperationMutationScope) error { return nil }); err != nil {
		t.Fatalf("MutateEvidenceOperation(zero): %v", err)
	}
	if sInner.coordCalls != 1 || sInner.evidenceCalls != 1 {
		t.Fatalf("unexpected selective call counts: coord=%d evidence=%d", sInner.coordCalls, sInner.evidenceCalls)
	}
}
