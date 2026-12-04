// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// newSessionsStore provisions a REAL sessions.Module over an in-memory store (the
// budgetgate_test.go idiom): the adapters under test are the PRODUCTION ones, the
// data flows through the module's actual read path.
func newSessionsStore(t *testing.T) (*sessions.Module, store.Store, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	ss := sessions.New()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, ss.RegisterSchema)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, e := sys.EnsureSystemTenant(ctx); e != nil {
			return e
		}
		org, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = org.TenantID
		return e
	}); err != nil {
		t.Fatalf("provision tenant: %v", err)
	}
	ss.UseData(api.NewModuleData(st))
	return ss, st, tenant
}

// seedTimeline inserts sessions.timeline rows directly (the module's writers are bus
// handlers, covered by the module's own tests; here we drive the production READ
// path through the adapter deterministically).
func seedTimeline(t *testing.T, st store.Store, tenant model.TenantID, ref string, rows []model.Record) { //nolint:unused // used by cmd/olivares/sandbox_enterprise_test.go (//go:build enterprise)
	t.Helper()
	base := time.Date(2026, 6, 3, 12, 0, 0, 0, time.UTC)
	if err := st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.timeline")
		if err != nil {
			return err
		}
		for i, rec := range rows {
			rec["session_ref"] = ref
			rec["at"] = model.NewTimestamp(base.Add(time.Duration(i) * time.Second)).String()
			if _, err := repo.Create(context.Background(), rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed timeline: %v", err)
	}
}
