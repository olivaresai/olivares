// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// A legal hold placed on the whole organization while a session runs in a registered folder,
// on the real store with the compliance tables and their disposition policy, as every edition
// registers them: the session is stopped and its stop is recorded (its run settles as stopped
// and its live row ends, both under the hold), it resumes for a read-only turn while the hold
// lasts, and read-write once the hold is released. Nothing stands in for the store or the hold.
func TestATenantHoldPlacedOnARunningSessionStopsItAndItResumesReadOnly(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		ctx := context.Background()
		gate := &holdtest.SubjectGate{}
		var launched DriverLaunch
		driver := readOnlyLaunchDriver{fakeTurnDriver{session: newFakeTurnSession()}, &launched}
		m, st, tenant, clk := newComplianceRuntimeHarness(t, WithRunner(&fakeRunner{}),
			WithCredentialSource(staticCred()), WithProviderDriver(driver),
			WithConfinement([]string{t.TempDir()}, false), WithHoldGate(gate))
		gate.Records.Store(holdtest.Records(api.NewModuleData(st)))
		m.UseExecutionEnvironmentRef(testEnvRef)
		ws, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{
			RootPath: t.TempDir(), Actor: "user:u1", ActorKind: model.ActorUser,
		})
		if err != nil {
			t.Fatal(err)
		}
		profile := mustCreateProfile(t, m, tenant, CreateProfileInput{
			Driver: driver.Key(), ConfigHome: t.TempDir(), UserHome: t.TempDir(),
			DisplayName: "running at placement", AuthSource: AuthSourceAccountHome,
		})
		run := startReachRun(t, m, tenant, profile, ws.WorkspaceRef, "default")
		if launched.Preset == PresetReadOnly {
			t.Fatal("a folder no hold covers launched read-only")
		}
		liveID := seedManagedLiveRow(t, m, st, tenant, run.RunRef, clk.get())

		holdID := placeTenantHold(t, st, tenant)
		if err := m.EnforceLegalHolds(ctx, tenant); err != nil {
			t.Fatalf("EnforceLegalHolds: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for state := ""; state != stateStopped; {
			rec, err := m.loadRun(ctx, tenant, run.RunRef)
			if err != nil {
				t.Fatal(err)
			}
			if state = rec.String(colState); state != stateStopped && time.Now().After(deadline) {
				t.Fatalf("the session under the organization's hold is %q with launch %q, want stopped: its stop was not recorded",
					state, rec.String(colRuntimeLaunchID))
			}
			time.Sleep(5 * time.Millisecond)
		}
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			live, err := findLiveByID(ctx, sc, liveID)
			if err != nil {
				return err
			}
			if live.String(colLiveEndedAt) == "" {
				t.Fatal("the stopped session's live row did not end")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		if _, err := m.resumeRun(ctx, tenant, run.RunRef, "user:u1", model.ActorUser, ""); err != nil {
			t.Fatalf("resuming the session under the hold: %v", err)
		}
		if launched.Preset != PresetReadOnly {
			t.Fatalf("the session resumed under the hold with preset %q, want %q", launched.Preset, PresetReadOnly)
		}
		stopReachRun(t, m, tenant, run)
		waitFor(t, "the read-only turn to stop", func() bool {
			rec, err := m.loadRun(ctx, tenant, run.RunRef)
			return err == nil && rec.String(colState) == stateStopped
		})

		releaseHold(t, st, tenant, holdID)
		if _, err := m.resumeRun(ctx, tenant, run.RunRef, "user:u1", model.ActorUser, ""); err != nil {
			t.Fatalf("resuming the session after the release: %v", err)
		}
		if launched.Preset == PresetReadOnly {
			t.Fatal("the session resumed read-only after the hold was released")
		}
		stopReachRun(t, m, tenant, run)
	})
}

// newComplianceRuntimeHarness is newRuntimeHarness on a store that also holds the compliance
// tables and their disposition policy, which every edition registers.
func newComplianceRuntimeHarness(t *testing.T, opts ...Option) (*Module, store.Store, model.TenantID, *testClock) {
	t.Helper()
	clk := &testClock{now: baseTime}
	base := []Option{WithClock(clk), WithSessionWorkspaceRoot(t.TempDir()), confinedAsBoot(t)}
	m := New(append(base, opts...)...)
	ctx := context.Background()
	st, err := openSessionsComplianceTemplateStore(ctx, t, storeConfigFor(t), func(reg store.ExtensionRegistry) error {
		if err := complianceschema.Register(reg); err != nil {
			return err
		}
		return m.RegisterSchema(reg)
	})
	if err != nil {
		t.Fatalf("open: %v", err)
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
		t.Fatalf("tenant: %v", err)
	}
	m.UseData(api.NewModuleData(st))
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	bindStoreStanding(m, st)
	stopModuleAtCleanup(t, m)
	return m, st, tenant, clk
}

// seedManagedLiveRow writes the session's managed live row as the bridge does when the tool
// announces its own id, and returns the row's id.
func seedManagedLiveRow(t *testing.T, m *Module, st store.Store, tenant model.TenantID, runRef string, at time.Time) model.ID {
	t.Helper()
	ctx := context.Background()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		t.Fatal(err)
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		t.Fatalf("the running session %s has no live handle", runRef)
	}
	var id model.ID
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		live, err := m.upsertManagedLive(ctx, sc, managedAliasInput{
			profileID: lr.profile.ProfileID, provider: lr.profile.Driver, externalID: "ext-" + runRef,
			sid: rec.String(colRunClaimSID), runRef: runRef, launchID: lr.launchID, claimFence: lr.claim.Fence,
		}, lr.profile.EnvironmentRef, at)
		if err != nil {
			return err
		}
		id = model.ID(live.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("the managed live row: %v", err)
	}
	return id
}

// placeTenantHold stores an active hold on the whole organization, as the compliance module
// does on 201, and returns its id.
func placeTenantHold(t *testing.T, st store.Store, tenant model.TenantID) model.ID {
	t.Helper()
	ctx := context.Background()
	if err := holdtest.Place(ctx, st, tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
		t.Fatalf("placing the hold: %v", err)
	}
	var id model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(complianceschema.LegalHoldKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			t.Fatalf("stored holds = %d, want 1", len(rows))
		}
		id = model.ID(rows[0].String(model.ColID))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// releaseHold releases the hold id with the approved release the compliance module presents.
func releaseHold(t *testing.T, st store.Store, tenant model.TenantID, id model.ID) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(complianceschema.LegalHoldKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		plan := complianceschema.HoldPlanHash(rec)
		rec[complianceschema.ColStatus] = complianceschema.HoldStatusReleased
		_, err = repo.Update(complianceschema.WithHoldRelease(ctx, complianceschema.HoldRelease{
			Tenant: tenant, ID: id, Version: rec.Int(model.ColVersion), Plan: plan,
		}), rec)
		return err
	}); err != nil {
		t.Fatalf("releasing the hold: %v", err)
	}
}
