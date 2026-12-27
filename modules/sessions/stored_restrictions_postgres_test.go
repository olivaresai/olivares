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

// providerAssignmentHoldsAndLifts: on split-owner PostgreSQL, a legacy 1.0.x provider
// assignment row is lifted and audited under tenant RLS, never rewritten, and the first-start
// upgrade audit records open shared organization keys once under tenant RLS.
func providerAssignmentHoldsAndLifts(t *testing.T, cfg store.Config) {
	t.Helper()
	ctx := context.Background()
	m := New(WithProviderSecretVault(newFakeVault()))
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
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{tenant}, nil }

	// Seed a legacy 1.0.x row, lift it, verify audit and non-rewrite.
	if err := m.writeProviderAssignment(ctx, tenant, "edition"); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if state, err := m.providerAssignmentState(ctx, tenant); err != nil || state != providersAssigned {
		t.Fatalf("the stored legacy fact = %v, %v; want assigned", state, err)
	}
	admin := auth.Principal{UserID: model.NewID(), Email: "marta@larkspur.test"}
	lifted, err := m.LiftProviderAssignment(ctx, tenant, admin, map[string]any{"legacy_row": true, "opened_to": 0})
	if err != nil || !lifted {
		t.Fatalf("the lift = %t, %v; want lifted", lifted, err)
	}
	if state, err := m.providerAssignmentState(ctx, tenant); err != nil || state != providersLifted {
		t.Fatalf("after lift state = %v, %v; want lifted", state, err)
	}
	if actors := auditedBy(t, st, tenant, "sessions.providers.lifted"); len(actors) != 1 || actors[0] != "user:"+admin.UserID.String() {
		t.Fatalf("the lift's audit actors = %v, want the administrator once", actors)
	}
	if again, err := m.LiftProviderAssignment(ctx, tenant, admin, map[string]any{}); err != nil || again {
		t.Fatalf("second lift = %t, %v; want false, nil", again, err)
	}

	// The first start on this version retires the row an earlier release left and names the
	// open shared key once (PostgreSQL runs it under row-level security).
	if err := m.writeProviderAssignment(ctx, tenant, "edition"); err != nil {
		t.Fatal(err)
	}
	yes := true
	rec, err := m.CreateProviderRecord(ctx, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Shared PG Key", APIKey: "sk-ant-fixture-pg-00000000", Shared: &yes,
	})
	if err != nil {
		t.Fatalf("create shared key: %v", err)
	}
	m.rt.OrganizationKeys = func() error { return nil }
	m.adoptPerKeySharingOnStart(ctx)
	m.adoptPerKeySharingOnStart(ctx)
	if actors := auditedBy(t, st, tenant, actionSharedProvidersOpenOnStart); len(actors) != 1 {
		t.Fatalf("open shared key %s audited %d times, want once", rec.Ref, len(actors))
	}
	if state, err := m.providerAssignmentState(ctx, tenant); err != nil || state != providersLifted {
		t.Fatalf("the row after the start = %v, %v; want retired", state, err)
	}
}
