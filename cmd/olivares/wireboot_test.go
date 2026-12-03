// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func wireBackends(t *testing.T) []store.Config {
	t.Helper()
	configs := []store.Config{{Engine: store.EngineSQLite, DSN: ":memory:"}}
	if enginetest.PostgresAvailable(t) {
		dsns := enginetest.IsolatedPostgres(t)
		configs = append(configs, store.Config{Engine: store.EnginePostgres, DSN: dsns.App, OwnerDSN: dsns.Owner, AdminDSN: dsns.Admin})
	} else {
		t.Log("PostgreSQL not exercised without the configured fixture")
	}
	return configs
}

func wireBoot(t *testing.T, cfg store.Config, dir string) (*engine, string, model.TenantID) {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: string(cfg.Engine), DSN: cfg.DSN,
		OwnerDSN: cfg.OwnerDSN, AdminDSN: cfg.AdminDSN, Version: "test", Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	entitled(t) // connectors and knowledge are licensed in the Business build; the license goes in after boot
	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/setup", "", "", map[string]any{
		"token": setup, "email": "wire@example.invalid", "password": "fixture-password-1",
	}); code != http.StatusCreated {
		t.Fatalf("setup = %d", code)
	}
	code, login, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{
		"email": "wire@example.invalid", "password": "fixture-password-1",
	})
	if code != http.StatusOK {
		t.Fatalf("login = %d", code)
	}
	token := login["token"].(string)
	tenant := createOrganizationFixture(t, eng.store, "WIRE", "wire").TenantID
	return eng, token, tenant
}
