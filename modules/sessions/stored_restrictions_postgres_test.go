// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The stored restrictions and their lifts on PostgreSQL, the application role apart from the
// owner, as a server runs them: what each writes is read back through the row-level security
// of the tenant it belongs to (the deployment's under the system tenant), and every lift is in
// the audit log there.
func TestStoredRestrictionsAndTheirLiftsOnSplitOwnerPostgres(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: the stored restrictions on PostgreSQL NOT exercised", enginetest.EnvSuperuserDSN)
	}
	postgres := func(t *testing.T) store.Config {
		pg := enginetest.IsolatedPostgresSplitOwner(t)
		return store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, Debug: true}
	}
	t.Run("organization control", func(t *testing.T) { administratorLiftsAStoredControl(t, postgres(t)) })
	t.Run("deployment control", func(t *testing.T) { superadminLiftsADeploymentControl(t, postgres(t)) })
	t.Run("folders", func(t *testing.T) { liftsAStoredFolderRestriction(t, postgres(t)) })
	t.Run("providers", func(t *testing.T) { providerAssignmentHoldsAndLifts(t, postgres(t)) })
}

// providerAssignmentHoldsAndLifts: under Business the fact is stored; with the license gone it
// keeps the organization's providers granted; an administrator's lift opens them, audited, and
// the edition's return stores the fact again.
func providerAssignmentHoldsAndLifts(t *testing.T, cfg store.Config) {
	t.Helper()
	ctx := context.Background()
	m := New()
	st, err := engine.Open(ctx, cfg, m.RegisterSchema)
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "larkspur", Slug: "larkspur", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	business := true
	m.rt.ProvidersGranted = func() bool { return business }

	if !m.providersGranted(ctx, tenant) {
		t.Fatal("under Business the providers are not granted")
	}
	if state, err := m.providerAssignmentState(ctx, tenant); err != nil || state != providersAssigned {
		t.Fatalf("the stored fact under Business = %v, %v; want assigned", state, err)
	}
	business = false
	if !m.providersGranted(ctx, tenant) {
		t.Fatal("with the license gone the stored assignment stopped holding")
	}
	admin := auth.Principal{UserID: model.NewID(), Email: "marta@larkspur.test"}
	lifted, err := m.LiftProviderAssignment(ctx, tenant, admin, map[string]any{"opened_to": 1})
	if err != nil || !lifted {
		t.Fatalf("the lift = %t, %v; want lifted", lifted, err)
	}
	if m.providersGranted(ctx, tenant) {
		t.Fatal("after the lift the providers are still granted")
	}
	if actors := auditedBy(t, st, tenant, "sessions.providers.lifted"); len(actors) != 1 || actors[0] != "user:"+admin.UserID.String() {
		t.Fatalf("the lift's audit actors = %v, want the administrator once", actors)
	}
	business = true
	if !m.providersGranted(ctx, tenant) {
		t.Fatal("the edition's return did not grant the providers")
	}
	business = false
	if !m.providersGranted(ctx, tenant) {
		t.Fatal("after the edition stored the fact again, the license going opened the providers")
	}
}
