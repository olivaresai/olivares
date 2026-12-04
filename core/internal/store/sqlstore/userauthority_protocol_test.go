// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func f2aInstallInventoryForConfig(t *testing.T, cfg store.Config, super string) {
	t.Helper()
	ctx := context.Background()
	db, err := openPGPinnedToEngineSchema(cfg.DSN, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var database, app, owner string
	if err := db.QueryRowContext(ctx, "SELECT current_database(),current_user").Scan(&database, &app); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT r.rolname FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace JOIN pg_catalog.pg_roles r ON r.oid=c.relowner WHERE n.nspname='public' AND c.relname='orgs'").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	result, err := ProvisionPostgres(ctx, super, store.PgProvisionSpec{Database: database, App: store.PgRole{Name: app}, Owner: store.PgRole{Name: owner}, InstallDirectoryInventory: true}, true)
	if err != nil || !result.DirectoryInventoryInstalled {
		t.Fatalf("install inventory: %v", err)
	}
}

func F2AUserAuthorityVersionForTest(t *testing.T, raw store.Store, id model.ID) int64 {
	t.Helper()
	ctx := context.Background()
	var version int64
	if err := raw.AuthView(ctx, func(as store.AuthScope) error {
		a := as.(*authScope)
		h, found, err := readUserAuthorityRow(ctx, a.ts.tx, a.ts.s.dia, id)
		if err == nil && found {
			version = h.Version
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return version
}

func f2aEpochForTest(t *testing.T, raw store.Store, tenant model.TenantID) int64 {
	t.Helper()
	ctx := context.Background()
	var version int64
	if err := raw.View(ctx, tenant, func(sc store.Scope) error {
		h, err := sc.(store.DirectorySnapshotReader).ReadDirectoryEpoch(ctx)
		version = h.Version
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return version
}

func TestUserAuthorityProtocolPresentationRefusesRawWrites(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			s, _, users, _ := f2aFreshTarget(t, engine)
			for _, protocol := range []string{"", coverageProtocolLegacy, "unknown-v1"} {
				err := s.AuthMutate(ctx, func(as store.AuthScope) error {
					a := as.(*authScope)
					if err := a.ts.directoryWriter.prepare(ctx, func() ([]model.TenantID, error) { return nil, nil }); err != nil {
						return err
					}
					if engine == store.EnginePostgres {
						var got string
						if err := a.ts.tx.QueryRowContext(ctx, "SELECT pg_catalog.set_config('app.directory_coverage_protocol',$1,true)", protocol).Scan(&got); err != nil {
							return err
						}
					} else {
						if _, err := a.ts.tx.ExecContext(ctx, "UPDATE main.directory_writer_marker SET coverage_protocol=?", protocol); err != nil {
							return err
						}
					}
					_, err := a.ts.tx.ExecContext(ctx, s.dia.Rebind("UPDATE "+directoryWriterRelation(s.dia, userDescriptor.Table)+" SET display_name='untracked-protocol' WHERE id=?"), users[0].ID.String())
					return err
				})
				if err == nil {
					t.Fatalf("raw protocol %q wrote target User", protocol)
				}
			}
			if h := F2AUserAuthorityVersionForTest(t, s, users[0].ID); h != 1 {
				t.Fatalf("raw refusal changed H=%d", h)
			}
		})
	}
}
