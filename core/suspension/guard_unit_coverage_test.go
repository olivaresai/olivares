// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package suspension

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type stubOrgReader struct {
	org model.Org
	err error
}

func (s stubOrgReader) Org(context.Context) (model.Org, error) {
	return s.org, s.err
}

type stubAuditLog struct {
	store.AuditLog
	appendErr error
	drafts    []model.AuditDraft
}

func (s *stubAuditLog) Append(_ context.Context, d model.AuditDraft) (model.AuditEvent, error) {
	s.drafts = append(s.drafts, d)
	if s.appendErr != nil {
		return model.AuditEvent{}, s.appendErr
	}
	return model.AuditEvent{Seq: 1}, nil
}

type stubExportScope struct {
	tenant model.TenantID
	org    model.Org
	orgErr error
	audit  *stubAuditLog
}

func (s stubExportScope) Tenant() model.TenantID                 { return s.tenant }
func (s stubExportScope) Org(context.Context) (model.Org, error) { return s.org, s.orgErr }
func (s stubExportScope) Audit() store.AuditLog                  { return s.audit }
func (s stubExportScope) Ext(model.Kind) (store.GenericRepo, error) {
	return nil, store.ErrUnknownEntity
}

type minimalStubStore struct {
	viewCalls       int
	mutateCalls     int
	custodyCalls    int
	exportCalls     int
	systemCalls     int
	authViewCalls   int
	authMutateCalls int
	pingErr         error
	closeErr        error
	engine          store.Engine
	exportScope     store.ExportScope
}

func (s *minimalStubStore) View(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	s.viewCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *minimalStubStore) Mutate(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	s.mutateCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *minimalStubStore) Custody(_ context.Context, _ model.TenantID, fn func(store.CustodyScope) error) error {
	s.custodyCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *minimalStubStore) Export(_ context.Context, _ model.TenantID, fn func(store.ExportScope) error) error {
	s.exportCalls++
	if fn != nil {
		return fn(s.exportScope)
	}
	return nil
}

func (s *minimalStubStore) System(_ context.Context, fn func(store.SystemScope) error) error {
	s.systemCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *minimalStubStore) AuthView(_ context.Context, fn func(store.AuthScope) error) error {
	s.authViewCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *minimalStubStore) AuthMutate(_ context.Context, fn func(store.AuthScope) error) error {
	s.authMutateCalls++
	if fn != nil {
		return fn(nil)
	}
	return nil
}

func (s *minimalStubStore) Engine() store.Engine        { return s.engine }
func (s *minimalStubStore) Ping(context.Context) error  { return s.pingErr }
func (s *minimalStubStore) Leader() store.LeaderElector { return nil }
func (s *minimalStubStore) Close() error                { return s.closeErr }

type statusCapableStubStore struct {
	*minimalStubStore
	spoolStatus store.AuditSpoolStatus
	spoolOK     bool
	spoolErr    error
	dirStatus   store.DirectoryStatus
	dirOK       bool
	dirErr      error
}

func (s *statusCapableStubStore) AuditSpoolStatus(context.Context) (store.AuditSpoolStatus, bool, error) {
	return s.spoolStatus, s.spoolOK, s.spoolErr
}

func (s *statusCapableStubStore) DirectoryStatus(context.Context) (store.DirectoryStatus, bool, error) {
	return s.dirStatus, s.dirOK, s.dirErr
}

type barrierCapableStubStore struct {
	*minimalStubStore
	barrierCalls int
	checkWasNil  bool
}

func (s *barrierCapableStubStore) WithDispositionBarrier(
	ctx context.Context,
	_ model.TenantID,
	check func(store.Scope) error,
	destroy func(context.Context) error,
) error {
	s.barrierCalls++
	s.checkWasNil = check == nil
	if check != nil {
		if err := check(nil); err != nil {
			return err
		}
	}
	if destroy != nil {
		return destroy(ctx)
	}
	return nil
}

func TestGuardNilInnerReturnsNilCoverage(t *testing.T) {
	t.Parallel()

	if got := Guard(nil, nil); got != nil {
		t.Fatalf("Guard(nil, nil) = %v, want nil", got)
	}
	if got := Guard(nil, slog.New(slog.DiscardHandler)); got != nil {
		t.Fatalf("Guard(nil, logger) = %v, want nil", got)
	}
}

func TestGuardPassThroughTenantsCoverage(t *testing.T) {
	t.Parallel()

	g := &guardStore{}
	if !g.passThrough(model.TenantID("")) {
		t.Error("passThrough(zero) = false, want true")
	}
	if !g.passThrough(model.SystemTenantID) {
		t.Error("passThrough(SystemTenantID) = false, want true")
	}
	if g.passThrough(model.NewTenantID()) {
		t.Error("passThrough(regular tenant) = true, want false")
	}
}

func TestGuardCheckStatusesAndErrorsCoverage(t *testing.T) {
	t.Parallel()

	tenant := model.NewTenantID()
	dbErr := errors.New("connection lost")
	discardLog := slog.New(slog.DiscardHandler)

	cases := []struct {
		name    string
		log     *slog.Logger
		reader  stubOrgReader
		wantErr error
	}{
		{
			name:   "active tenant allowed",
			log:    discardLog,
			reader: stubOrgReader{org: model.Org{Status: model.StatusActive}},
		},
		{
			name:    "suspended tenant denied with logger",
			log:     discardLog,
			reader:  stubOrgReader{org: model.Org{Status: model.StatusSuspended}},
			wantErr: store.ErrTenantSuspended,
		},
		{
			name:    "suspended tenant denied without logger",
			log:     nil,
			reader:  stubOrgReader{org: model.Org{Status: model.StatusSuspended}},
			wantErr: store.ErrTenantSuspended,
		},
		{
			name:    "unknown status denied as not in service",
			log:     discardLog,
			reader:  stubOrgReader{org: model.Org{Status: model.LifecycleStatus("inconsistent")}},
			wantErr: store.ErrTenantNotInService,
		},
		{
			name:    "missing org denied with ErrNotFound and logger",
			log:     discardLog,
			reader:  stubOrgReader{err: store.ErrNotFound},
			wantErr: store.ErrNotFound,
		},
		{
			name:    "missing org denied with ErrNotFound without logger",
			log:     nil,
			reader:  stubOrgReader{err: store.ErrNotFound},
			wantErr: store.ErrNotFound,
		},
		{
			name:    "unexpected store error propagated",
			log:     discardLog,
			reader:  stubOrgReader{err: dbErr},
			wantErr: dbErr,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &guardStore{log: tc.log}
			err := g.check(context.Background(), tenant, tc.reader)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("check() unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("check() err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestGuardOptionalStatusCapabilitiesCoverage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Inner without optional status capabilities returns supported=false, err=nil.
	plain := Guard(&minimalStubStore{}, nil).(*guardStore)
	if _, ok, err := plain.AuditSpoolStatus(ctx); ok || err != nil {
		t.Fatalf("plain AuditSpoolStatus() = (_, %v, %v), want (_, false, nil)", ok, err)
	}
	if _, ok, err := plain.DirectoryStatus(ctx); ok || err != nil {
		t.Fatalf("plain DirectoryStatus() = (_, %v, %v), want (_, false, nil)", ok, err)
	}

	// Inner with optional status capabilities forwards results verbatim.
	wantSpool := store.AuditSpoolStatus{UsedBytes: 42, Engaged: true, PendingDrops: 3}
	wantDir := store.DirectoryStatus{Enabled: true, ExpectedGeneration: 7} //nolint:staticcheck // verifying verbatim forwarding of deprecated field
	capable := &statusCapableStubStore{
		minimalStubStore: &minimalStubStore{},
		spoolStatus:      wantSpool,
		spoolOK:          true,
		dirStatus:        wantDir,
		dirOK:            true,
	}
	wrapped := Guard(capable, nil).(*guardStore)

	gotSpool, ok, err := wrapped.AuditSpoolStatus(ctx)
	if err != nil || !ok || gotSpool != wantSpool {
		t.Fatalf("wrapped AuditSpoolStatus() = (%+v, %v, %v), want (%+v, true, nil)", gotSpool, ok, err, wantSpool)
	}
	gotDir, ok, err := wrapped.DirectoryStatus(ctx)
	if err != nil || !ok || gotDir != wantDir {
		t.Fatalf("wrapped DirectoryStatus() = (%+v, %v, %v), want (%+v, true, nil)", gotDir, ok, err, wantDir)
	}
}

func TestGuardDelegationAndPassThroughPathsCoverage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	pingErr := errors.New("ping boom")
	closeErr := errors.New("close boom")
	inner := &minimalStubStore{
		engine:   store.EngineSQLite,
		pingErr:  pingErr,
		closeErr: closeErr,
	}
	g := Guard(inner, slog.New(slog.DiscardHandler))

	if g.Engine() != store.EngineSQLite {
		t.Errorf("Engine() = %q, want %q", g.Engine(), store.EngineSQLite)
	}
	if !errors.Is(g.Ping(ctx), pingErr) {
		t.Errorf("Ping() = %v, want %v", g.Ping(ctx), pingErr)
	}
	if !errors.Is(g.Close(), closeErr) {
		t.Errorf("Close() = %v, want %v", g.Close(), closeErr)
	}
	if g.Leader() != nil {
		t.Errorf("Leader() = %v, want nil", g.Leader())
	}

	if err := g.System(ctx, func(store.SystemScope) error { return nil }); err != nil {
		t.Fatalf("System(): %v", err)
	}
	if err := g.AuthView(ctx, func(store.AuthScope) error { return nil }); err != nil {
		t.Fatalf("AuthView(): %v", err)
	}
	if err := g.AuthMutate(ctx, func(store.AuthScope) error { return nil }); err != nil {
		t.Fatalf("AuthMutate(): %v", err)
	}
	if err := g.Custody(ctx, model.NewTenantID(), func(store.CustodyScope) error { return nil }); err != nil {
		t.Fatalf("Custody(): %v", err)
	}
	// Pass-through tenants bypass org lookup on View, Mutate, Export.
	if err := g.View(ctx, model.SystemTenantID, func(store.Scope) error { return nil }); err != nil {
		t.Fatalf("View(system): %v", err)
	}
	if err := g.Mutate(ctx, model.SystemTenantID, func(store.Scope) error { return nil }); err != nil {
		t.Fatalf("Mutate(system): %v", err)
	}
	if err := g.Export(ctx, model.SystemTenantID, func(store.ExportScope) error { return nil }); err != nil {
		t.Fatalf("Export(system): %v", err)
	}

	if inner.systemCalls != 1 || inner.authViewCalls != 1 || inner.authMutateCalls != 1 ||
		inner.custodyCalls != 1 || inner.viewCalls != 1 || inner.mutateCalls != 1 || inner.exportCalls != 1 {
		t.Fatalf("unexpected delegation counts: %+v", inner)
	}

	// Barrier wrapper with check == nil and passThrough tenant.
	bInner := &barrierCapableStubStore{minimalStubStore: &minimalStubStore{}}
	bg := Guard(bInner, nil).(store.DispositionBarrier)
	destroyCalled := false
	if err := bg.WithDispositionBarrier(ctx, model.NewTenantID(), nil, func(context.Context) error {
		destroyCalled = true
		return nil
	}); err != nil {
		t.Fatalf("WithDispositionBarrier(nil check): %v", err)
	}
	if !bInner.checkWasNil || !destroyCalled {
		t.Fatalf("WithDispositionBarrier(nil check): checkWasNil=%v destroyCalled=%v", bInner.checkWasNil, destroyCalled)
	}
	if err := bg.WithDispositionBarrier(ctx, model.SystemTenantID, func(store.Scope) error { return nil }, nil); err != nil {
		t.Fatalf("WithDispositionBarrier(system tenant): %v", err)
	}
	if bInner.barrierCalls != 2 {
		t.Fatalf("barrierCalls = %d, want 2", bInner.barrierCalls)
	}
}

func TestGuardExportFailClosedOnAuditErrorCoverage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tenant := model.NewTenantID()
	auditErr := errors.New("audit spool full")
	auditLog := &stubAuditLog{appendErr: auditErr}
	inner := &minimalStubStore{
		exportScope: stubExportScope{
			tenant: tenant,
			org:    model.Org{BaseFields: model.BaseFields{ID: model.NewID()}, Status: model.StatusSuspended},
			audit:  auditLog,
		},
	}

	g := Guard(inner, slog.New(slog.DiscardHandler))
	exportCallbackRan := false
	err := g.Export(ctx, tenant, func(store.ExportScope) error {
		exportCallbackRan = true
		return nil
	})
	if !errors.Is(err, auditErr) {
		t.Fatalf("Export() err = %v, want wrapped %v", err, auditErr)
	}
	if !strings.Contains(err.Error(), "could not be recorded") {
		t.Errorf("Export() err = %q, want fail-closed recording message", err.Error())
	}
	if exportCallbackRan {
		t.Fatal("Export callback ran even though audit append failed")
	}
	if len(auditLog.drafts) != 1 || auditLog.drafts[0].Action != ActionExportDuringWithdrawal {
		t.Fatalf("audit drafts = %+v, want 1 draft with action %q", auditLog.drafts, ActionExportDuringWithdrawal)
	}
}
