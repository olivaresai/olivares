// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// On PostgreSQL, the engine as it boots at Olivares AI Engineer: a tenant's secret used in
// a session leaves one entry in the organization's record, its last use names the person
// and the session after the engine restarts, and `olivares audit verify` passes on that
// record.
func TestSecretUseSurvivesARestartOnPostgres(t *testing.T) {
	// The record of use is Olivares AI Engineer and Business (EDITIONS.md X5).
	previous := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return license.EditionEngineer }
	t.Cleanup(func() { thisEdition.grantEdition = previous })
	pg := enginetest.IsolatedPostgres(t)
	ctx := context.Background()
	dir := t.TempDir()
	cfg := bootConfig{DataDir: dir, Engine: "postgres", DSN: pg.App, AdminDSN: pg.Admin,
		Version: "secret-use-pg", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), NoIngest: true}
	eng, err := boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		org, cerr := sys.CreateOrg(ctx, model.Org{Name: "secret-use", Slug: "secret-use", Status: model.StatusActive})
		tenant = org.TenantID
		return cerr
	}); err != nil {
		t.Fatal(err)
	}
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	const value = "pg-use-fixture-Zk38wq"
	if _, err := eng.secretStore.Put(ctx, admin, tenant, "env/deploy", value, ""); err != nil {
		t.Fatal(err)
	}
	person := model.NewID()
	use := auth.SecretUse{Kind: auth.SecretUseSession, Person: person, Session: "run-pg-1"}
	for i := 0; i < 2; i++ {
		if got, err := eng.secretStore.ResolveFor(ctx, tenant, "env/deploy", use); err != nil || string(got) != value {
			t.Fatalf("use: %v", err)
		}
	}
	before, _, err := eng.secretStore.Get(ctx, tenant, "env/deploy")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	eng, err = boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot again: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	after, _, err := eng.secretStore.Get(ctx, tenant, "env/deploy")
	if err != nil {
		t.Fatal(err)
	}
	if after.LastUsedAt.IsZero() || !after.LastUsedAt.Time().Equal(before.LastUsedAt.Time()) ||
		after.LastUsedByPerson != person || after.LastUsedInSession != "run-pg-1" {
		t.Fatalf("last use after a restart = %+v, before %+v", after, before)
	}
	n := 0
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if strings.Contains(meta, value) {
				t.Error("the record holds the value")
			}
			if e.Action == "secret.use" && strings.Contains(meta, "env/deploy") && strings.Contains(meta, "run-pg-1") {
				n++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("two uses in one session wrote %d entries, want one", n)
	}
	cmd := newAuditCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"verify", "--tenant", tenant.String(), "--data-dir", dir, "--engine", "postgres", "--dsn", pg.App})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("audit verify on PostgreSQL: %v", err)
	}
}
