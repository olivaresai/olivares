// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// guardianFixture is a governance module over an in-memory store with one organization, the
// findings it reports captured: the tables guardian rules and actions are stored in, every build's.
type guardianFixture struct {
	t      *testing.T
	m      *Module
	st     store.Store
	host   *capturingHost
	tenant model.TenantID
	clock  *intClock
}

func newGuardianFixture(t *testing.T) *guardianFixture {
	t.Helper()
	ctx := context.Background()
	clk := &intClock{t: intBase}
	m := New(WithClock(clk))
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error { _, e := sys.EnsureSystemTenant(ctx); return e }); err != nil {
		t.Fatal(err)
	}
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		org, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = model.TenantID(org.ID)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	host := &capturingHost{}
	if err := m.Init(ctx, host); err != nil {
		t.Fatal(err)
	}
	return &guardianFixture{t: t, m: m, st: st, host: host, tenant: tenant, clock: clk}
}

func (f *guardianFixture) createRule(name, kinds, minSev, action, mode string) model.ID { //nolint:unused // used by enterprise overlay module-overlay/governance/approval_change_record_guardian_transaction_enterprise_test.go
	f.t.Helper()
	ctx := context.Background()
	var id model.ID
	if err := f.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(guardianRuleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{
			colGRName: name, colGREnabled: true, colGRMatchKinds: kinds, colGRMinSeverity: minSev,
			colGRAction: action, colGRMode: mode, colGRCreatedBy: "user:test",
		})
		if err != nil {
			return err
		}
		id = model.ID(rec.String(model.ColID))
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *guardianFixture) fire(kind string, sev sdkmodel.Severity, subjectKind, subjectRef, detailHash string) { //nolint:unused // used by enterprise overlay module-overlay/governance/approval_change_record_guardian_transaction_enterprise_test.go
	f.t.Helper()
	_ = f.m.onGuardianFinding(context.Background(), event.FromObservation(f.tenant.String(), "olivares.security", sdkmodel.FindingReport{
		Kind: kind, Severity: sev, SubjectKind: subjectKind, SubjectRef: subjectRef,
		Title: "test finding", DetailHash: detailHash, OccurredAt: intBase,
	}))
}

func (f *guardianFixture) actions() []model.Record { //nolint:unused // used by enterprise overlay module-overlay/governance/approval_change_record_guardian_transaction_enterprise_test.go
	f.t.Helper()
	ctx := context.Background()
	var out []model.Record
	if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(guardianActionKind)
		if err != nil {
			return err
		}
		recs, err := listAll(ctx, repo)
		out = recs
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *guardianFixture) stops() []model.Record { //nolint:unused // used by enterprise overlay module-overlay/governance/approval_change_record_guardian_transaction_enterprise_test.go
	f.t.Helper()
	ctx := context.Background()
	var out []model.Record
	if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(killSwitchKind)
		if err != nil {
			return err
		}
		recs, err := listAll(ctx, repo)
		out = recs
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *guardianFixture) findingKinds() map[string]int { //nolint:unused // used by enterprise overlay module-overlay/governance/approval_change_record_guardian_transaction_enterprise_test.go
	f.t.Helper()
	out := map[string]int{}
	f.host.mu.Lock()
	defer f.host.mu.Unlock()
	for _, e := range f.host.events {
		if fr, ok := event.FindingOf(e); ok {
			out[fr.Kind]++
		}
	}
	return out
}
