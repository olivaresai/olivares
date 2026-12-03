// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/store"
)

// regressDefinerPath rewinds a closed database to what the lineage edition 2 left: every lineage
// function and the User authority lock with `search_path = pg_catalog` and unqualified types, and
// version 3 of the lineage guard tracker not recorded. keepTracker leaves that record in place,
// which no honest upgrade produces; drift also alters one edition 2 function.
func regressDefinerPath(t *testing.T, cfg store.Config, keepTracker, drift bool) {
	t.Helper()
	dia, ok := dialect.New(cfg.Engine)
	if !ok {
		t.Fatalf("no dialect for %s", cfg.Engine)
	}
	driver, dsn := "sqlite", cfg.DSN
	if cfg.Engine == store.EnginePostgres {
		driver, dsn = "pgx", cfg.OwnerDSN
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(statement string) {
		t.Helper()
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if cfg.Engine == store.EnginePostgres {
		drifted := false
		for _, object := range lineageWorkspaceTreeGuardObjects(dia) {
			if object.body == "" {
				continue
			}
			statement := strings.Replace(object.statement, "CREATE FUNCTION ", "CREATE OR REPLACE FUNCTION ", 1)
			if drift && !drifted {
				statement, drifted = strings.Replace(statement, object.body, object.body+"\n-- drift", 1), true
			}
			exec(statement)
		}
		exec("ALTER FUNCTION public.olivares_lock_core_user_authority(text) SET search_path = pg_catalog")
	}
	if !keepTracker {
		exec("DELETE FROM " + directoryWriterRelation(dia, lineageGuardsTracker) + " WHERE version = 3")
	}
}

// definerConfigs reads, on PostgreSQL, the proconfig of every SECURITY DEFINER function in public.
func definerConfigs(t *testing.T, cfg store.Config) map[string]string {
	t.Helper()
	db, err := sql.Open("pgx", cfg.OwnerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT p.proname, COALESCE(p.proconfig::text, '') FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'public' AND p.prosecdef`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, config string
		if err := rows.Scan(&name, &config); err != nil {
			t.Fatal(err)
		}
		out[name] = config
	}
	return out
}

// TestDefinerPathUpgradesFromEdition2 boots a database the lineage edition 2 left:
// the boot moves every lineage definer and the User authority lock to pg_temp last, records
// edition 3, and the next boot verifies it, installing nothing.
func TestDefinerPathUpgradesFromEdition2(t *testing.T) {
	workspaceTreeEngines(t, func(t *testing.T, st store.Store, cfg store.Config) {
		provisionTenant(t, st, "acme")
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		regressDefinerPath(t, cfg, false, false)
		if cfg.Engine == store.EnginePostgres {
			provisioned := map[string]bool{}
			for _, name := range ProvisionedRoutines() {
				provisioned[name] = true // born at pg_temp last (core v37): no edition 2 to rewind to
			}
			for name, config := range definerConfigs(t, cfg) {
				if provisioned[name] {
					continue
				}
				if config != legacyDefinerConfig {
					t.Fatalf("regression left %s at %s", name, config)
				}
			}
		}
		reopened, err := Open(context.Background(), cfg, nil)
		if err != nil {
			t.Fatalf("boot over edition 2 definers: %v", err)
		}
		_ = reopened.Close()
		if cfg.Engine == store.EnginePostgres {
			configs := definerConfigs(t, cfg)
			if len(configs) == 0 {
				t.Fatal("no SECURITY DEFINER function found")
			}
			for name, config := range configs {
				if config != hardenedDefinerConfig {
					t.Errorf("%s search path after the upgrade = %s, want %s", name, config, hardenedDefinerConfig)
				}
			}
		}
		again, err := Open(context.Background(), cfg, nil)
		if err != nil {
			t.Fatalf("second boot over edition 3: %v", err)
		}
		_ = again.Close()
	})
}

// TestDefinerPathRefusesAnInconsistentEdition pins that the tracker decides the edition: a
// drifted edition 2 function is not overwritten, and edition 2 functions under an edition 3
// record do not boot.
func TestDefinerPathRefusesAnInconsistentEditionPostgres(t *testing.T) {
	for _, tc := range []struct {
		name               string
		keepTracker, drift bool
	}{
		{"edition 2 function altered", false, true},
		{"edition 2 functions under an edition 3 record", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pg := isolatedPGSplit(t)
			cfg := store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, MaxConns: 4}
			st, err := Open(context.Background(), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			regressDefinerPath(t, cfg, tc.keepTracker, tc.drift)
			reopened, err := Open(context.Background(), cfg, nil)
			if err == nil {
				_ = reopened.Close()
				t.Fatal("boot accepted definer functions that do not match the recorded edition")
			}
			if !errors.Is(err, store.ErrLineageUnavailable) && !errors.Is(err, store.ErrDirectoryUnavailable) {
				t.Errorf("boot error %v, want a lineage or directory refusal", err)
			}
		})
	}
}

// TestDefinerRoutinesGrantExecuteOnlyToTheirCallersPostgres reads, from the catalog, the full
// EXECUTE grantee list of every SECURITY DEFINER function in public: PUBLIC
// holds none, the owner holds its own, and the app role holds EXECUTE only on the routines it calls
// (the exposed lineage routines, the User authority lock, the directory inventory and the
// recording frame release, which the purge role owns); every
// other role, the trigger functions' callers included, holds none. Every one pins pg_temp last.
func TestDefinerRoutinesGrantExecuteOnlyToTheirCallersPostgres(t *testing.T) {
	ctx := context.Background()
	pg := isolatedPGSplit(t)
	st, err := Open(ctx, store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, MaxConns: 4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	app := openCustodyPGPool(t, pg.App)
	owner := openCustodyPGPool(t, pg.Owner)
	super := openCustodyPGPool(t, pg.Superuser)
	roles := guardRoles{App: guardRoleFact{Known: true, Role: currentCustodyRole(t, app)}, Owner: guardRoleFact{Known: true, Role: currentCustodyRole(t, owner)}, OwnerConfigured: true}
	tx, err := super.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := installDirectoryInventoryTx(ctx, tx, roles); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	appCalls := map[string]bool{"olivares_lock_core_user_authority": true, directoryInventoryFunction: true}
	expected := map[string]bool{"olivares_lock_core_user_authority": true, directoryInventoryFunction: true}
	for _, name := range ProvisionedRoutines() {
		expected[name], appCalls[name] = true, true // the recording frame release: the app role runs it
	}
	dia, _ := dialect.New(store.EnginePostgres)
	for _, object := range lineageDefinerPathGuardObjects(dia) {
		if object.body != "" {
			expected[object.name] = true
			appCalls[object.name] = object.exposed
		}
	}
	rows, err := super.QueryContext(ctx, `SELECT p.proname, COALESCE(p.proconfig::text, ''),
 pg_catalog.pg_get_userbyid(p.proowner),
 COALESCE((SELECT pg_catalog.array_agg(g.name ORDER BY g.name COLLATE "C") FROM (
   SELECT CASE WHEN x.grantee = 0 THEN 'PUBLIC' ELSE pg_catalog.pg_get_userbyid(x.grantee)::text END AS name FROM pg_catalog.aclexplode(COALESCE(p.proacl, pg_catalog.acldefault('f', p.proowner))) x
           WHERE x.privilege_type = 'EXECUTE') g), '{}')::text,
 (SELECT COALESCE(pg_catalog.array_agg(r.rolname ORDER BY r.rolname), '{}') FROM pg_catalog.pg_roles r
   WHERE NOT r.rolsuper AND r.oid <> p.proowner AND pg_catalog.has_function_privilege(r.oid, p.oid, 'EXECUTE'))::text
FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = 'public' AND p.prosecdef`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var name, config, fnOwner, grantees, effective string
		if err := rows.Scan(&name, &config, &fnOwner, &grantees, &effective); err != nil {
			t.Fatal(err)
		}
		seen[name] = true
		if !expected[name] {
			t.Errorf("unexpected SECURITY DEFINER function public.%s", name)
			continue
		}
		if config != hardenedDefinerConfig {
			t.Errorf("%s search path %s, want %s", name, config, hardenedDefinerConfig)
		}
		want := []string{fnOwner}
		if appCalls[name] {
			want = append(want, roles.App.Role)
		}
		sort.Strings(want)
		if grantees != "{"+strings.Join(want, ",")+"}" {
			t.Errorf("%s EXECUTE grantees %s, want %v", name, grantees, want)
		}
		wantEffective := "{}"
		if appCalls[name] {
			wantEffective = "{" + roles.App.Role + "}"
		}
		if effective != wantEffective {
			t.Errorf("%s non-owner roles that may EXECUTE %s, want %s", name, effective, wantEffective)
		}
	}
	for name := range expected {
		if !seen[name] {
			t.Errorf("SECURITY DEFINER function public.%s is absent", name)
		}
	}
}
