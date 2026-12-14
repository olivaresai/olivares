// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// requireAttested fails t unless the tenant's chain carries a valid signed checkpoint.
func requireAttested(t *testing.T, eng *engine, tenant model.TenantID, when string) {
	t.Helper()
	ctx := context.Background()
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		cr, err := audit.VerifyCheckpoints(ctx, sc.Audit(), eng.signer.PublicKey())
		if err != nil {
			return err
		}
		if !cr.OK || cr.Checkpoints < 1 || cr.LatestAttestedSeq < 1 {
			t.Fatalf("%s: checkpoints = %+v, want OK with at least one checkpoint", when, cr)
		}
		return nil
	}); err != nil {
		t.Fatalf("%s: verify checkpoints: %v", when, err)
	}
}

// TestCheckpointerAnchorSetupAttestsFreshSetupImmediatelyPostgres is the PostgreSQL leg
// of TestCheckpointerAnchorSetupAttestsFreshSetupImmediately: POST /v1/setup attests the
// new organization at once, with the admin pool (the packaged configuration) and without
// it (setup anchors the new tenant directly while the estate cannot be enumerated).
func TestCheckpointerAnchorSetupAttestsFreshSetupImmediatelyPostgres(t *testing.T) {
	for _, tc := range []struct {
		name  string
		admin bool
	}{{"with the admin pool", true}, {"app role only", false}} {
		t.Run(tc.name, func(t *testing.T) {
			pg := enginetest.IsolatedPostgres(t)
			ctx := context.Background()
			cfg := bootConfig{DataDir: t.TempDir(), Engine: "postgres", DSN: pg.App, Version: "test", Logger: slog.Default()}
			if tc.admin {
				cfg.AdminDSN = pg.Admin
			}
			eng, err := boot(ctx, cfg)
			if err != nil {
				t.Fatalf("boot: %v", err)
			}
			defer func() { _ = eng.Close() }()
			tok, _, err := eng.setupTok.Ensure()
			if err != nil {
				t.Fatalf("setup token: %v", err)
			}
			cp := startCheckpointer(eng.signer, eng.store, time.Hour, eng.log, eng.metrics)
			defer func() { cp.cancelTick(); close(cp.stopCh); <-cp.doneCh }()
			eng.api.SetAfterSetupTenant(cp.anchorSetup)

			code, created, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/setup", "", "", map[string]any{
				"token":        tok,
				"email":        "emma.carter@larkspur.example",
				"password":     "fixture-setup-password-1!",
				"organization": "Larkspur",
			})
			if code != http.StatusCreated {
				t.Fatalf("POST /v1/setup = %d %s", code, raw)
			}
			org, _ := created["organization"].(map[string]any)
			tenantID, _ := org["tenant_id"].(string)
			if tenantID == "" {
				t.Fatalf("setup response missing organization.tenant_id: %s", raw)
			}
			// No tick, no stop: the state of a server used for minutes after setup.
			requireAttested(t, eng, model.TenantID(tenantID), "right after /v1/setup")
		})
	}
}

// TestCheckpointerTriggerAnchorsWithoutWaitingForIntervalPostgres is the PostgreSQL leg
// of the startup trigger: an existing chain, such as one written by an earlier release
// that never checkpointed it, is attested when the engine starts, not an hour later.
func TestCheckpointerTriggerAnchorsWithoutWaitingForIntervalPostgres(t *testing.T) {
	pg := enginetest.IsolatedPostgres(t)
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{
		DataDir: t.TempDir(), Engine: "postgres", DSN: pg.App, AdminDSN: pg.Admin, Version: "test", Logger: slog.Default(),
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		org, cerr := sys.CreateOrg(ctx, model.Org{Name: "cpstart", Slug: "cpstart", Status: model.StatusActive})
		tenant = org.TenantID
		return cerr
	}); err != nil {
		t.Fatalf("create org: %v", err)
	}
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		for i := 0; i < 3; i++ {
			if _, aerr := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: "user:emma", ActorKind: model.ActorUser, Action: "test.activity", TargetKind: "core.session",
			}); aerr != nil {
				return aerr
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("append events: %v", err)
	}

	cp := startCheckpointer(eng.signer, eng.store, time.Hour, eng.log, eng.metrics)
	defer func() { cp.cancelTick(); close(cp.stopCh); <-cp.doneCh }()
	cp.trigger()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && cp.lastSuccess.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if cp.lastSuccess.Load() == 0 {
		t.Fatal("trigger() did not write a checkpoint for every tenant within 10s")
	}
	requireAttested(t, eng, tenant, "after the startup trigger")
	requireAttested(t, eng, model.SystemTenantID, "after the startup trigger (system chain)")
}
