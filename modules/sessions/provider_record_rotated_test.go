// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// rotationJourney registers a key, renames it, tests it and rotates it, and checks
// the record's rotation time at each step: set when the key is stored, untouched by
// writes that keep the key, moved by a rotation.
func rotationJourney(t *testing.T, m *Module, tenant model.TenantID, clk *testClock) {
	t.Helper()
	ctx := context.Background()
	created := clk.get()
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Rotated"))
	if want := model.NewTimestamp(created).String(); rec.RotatedAt != want {
		t.Fatalf("a new key's rotation time = %q, want its creation %q", rec.RotatedAt, want)
	}

	clk.advance(time.Hour)
	name := "Rotated, renamed"
	renamed, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{DisplayName: &name, Actor: testActor()})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.RotatedAt != rec.RotatedAt {
		t.Fatalf("a rename moved the rotation time from %q to %q", rec.RotatedAt, renamed.RotatedAt)
	}
	if _, err := m.TestProviderRecord(ctx, tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}

	clk.advance(time.Hour)
	rotatedAt := clk.get()
	key := "sk-ant-api03-ROTATED-222222-QRST"
	after, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{APIKey: &key, Actor: testActor()})
	if err != nil {
		t.Fatal(err)
	}
	if want := model.NewTimestamp(rotatedAt).String(); after.RotatedAt != want {
		t.Fatalf("after a rotation the rotation time = %q, want %q", after.RotatedAt, want)
	}
	read, err := m.GetProviderRecord(ctx, tenant, rec.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if read.RotatedAt != after.RotatedAt {
		t.Fatalf("the stored rotation time reads back as %q, want %q", read.RotatedAt, after.RotatedAt)
	}
}

func TestProviderRecord_RotatedAtFollowsTheKey(t *testing.T) {
	t.Parallel()
	vault := newFakeVault()
	probe := &fakeProbe{result: ProviderProbeResult{Models: []string{"claude-opus-5"}, Detail: "1 models listed"}}
	m, _, tenant, clk := newRuntimeHarness(t, WithProviderSecretVault(vault), WithProviderProbe(probe))
	m.UseExecutionEnvironmentRef(testEnvRef)
	rotationJourney(t, m, tenant, clk)
}

// The same journey on PostgreSQL: the column is added by the descriptor's additive
// reconcile, and a timestamp written as the engine writes every other one is accepted.
func TestProviderRecord_RotatedAtFollowsTheKeyOnPostgres(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skipf("set %s to run the PostgreSQL leg", enginetest.EnvSuperuserDSN)
	}
	clk := &testClock{now: baseTime}
	vault := newFakeVault()
	probe := &fakeProbe{result: ProviderProbeResult{Models: []string{"claude-opus-5"}, Detail: "1 models listed"}}
	m := New(WithClock(clk), WithSessionWorkspaceRoot(t.TempDir()), WithProviderSecretVault(vault), WithProviderProbe(probe))
	ctx := context.Background()
	pg := enginetest.IsolatedPostgres(t)
	st, err := engine.Open(ctx, store.Config{Engine: store.EnginePostgres, DSN: pg.App, Debug: true}, m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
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
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	m.UseExecutionEnvironmentRef(testEnvRef)
	bindStoreStanding(m, st)
	stopModuleAtCleanup(t, m)
	rotationJourney(t, m, tenant, clk)
}

// A row stored before the rotation time was recorded has none. When its key and endpoint
// were never replaced (credential version 1), the key is the one it was created with, so
// its creation time is its rotation time. Otherwise the time is not known and not invented.
func TestProviderRecord_RotatedAtOfARowWrittenBeforeTheColumn(t *testing.T) {
	created := model.NewTimestamp(baseTime).String()
	row := func(credentialVersion int64) model.Record {
		return model.Record{
			model.ColID: string(model.NewID()), colPRRef: "prv_old", colPRKind: ProviderKindAnthropic,
			colPRKeyHint: "MNOP", colPRState: ProviderRecordActive,
			model.ColCreatedAt: created, colPRCredentialVersion: credentialVersion,
		}
	}
	if got := providerRecordFromRecord(row(1)).RotatedAt; got != created {
		t.Fatalf("an unreplaced key's rotation time = %q, want its creation %q", got, created)
	}
	for _, v := range []int64{0, 3} {
		if got := providerRecordFromRecord(row(v)).RotatedAt; got != "" {
			t.Fatalf("credential version %d: rotation time %q, want none (not known)", v, got)
		}
	}
	keyless := row(1)
	delete(keyless, colPRKeyHint)
	if got := providerRecordFromRecord(keyless).RotatedAt; got != "" {
		t.Fatalf("a record with no key reports a rotation time %q", got)
	}
}

// The provider key read carries the rotation time as rotated_at.
func TestProviderRecordReadCarriesRotatedAt(t *testing.T) {
	t.Parallel()
	m, _, tenant, _, _ := providerHarness(t)
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Read"))
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/providers", nil)
	// An administrator of keys reads the organization key (requireRecordAccess).
	admin := func(context.Context, auth.Request) bool { return true }
	m.handleListProviderRecords(w, r, api.ModuleContext{Tenant: tenant, Admission: admin})
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 || body.Items[0]["rotated_at"] != rec.RotatedAt || rec.RotatedAt == "" {
		t.Fatalf("list items %v; want rotated_at %q", body.Items, rec.RotatedAt)
	}
}
