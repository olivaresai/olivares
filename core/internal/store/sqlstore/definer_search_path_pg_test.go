// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// THE CALLER'S pg_temp NEVER RUNS INSIDE A SECURITY DEFINER ROUTINE.
//
// PostgreSQL searches pg_temp first for relations and types unless the search path names it,
// and it does so inside a SECURITY DEFINER routine too. A role that may execute the routine and
// keeps TEMP on the database plants pg_temp.text (and pg_temp.oid), a domain whose CHECK calls the
// caller's own function: a body that names `text` or casts `::text` then runs that function with
// the routine owner's privileges. The witness below raises with the role it runs as; no routine
// may reach it. Each case logs in as the app role on a connection of its own, so no compiled
// routine or cached plan from an earlier call stands between the plant and the call.
const pgTempWitness = "olivares pg_temp witness ran as"

var pgTempPlant = []string{
	`CREATE FUNCTION pg_temp.olivares_witness(v anyelement) RETURNS boolean LANGUAGE plpgsql AS $w$
BEGIN RAISE EXCEPTION '` + pgTempWitness + ` %', current_user; END $w$`,
	`CREATE DOMAIN pg_temp.text AS pg_catalog.text CHECK (pg_temp.olivares_witness(VALUE))`,
	`CREATE DOMAIN pg_temp.oid AS pg_catalog.oid CHECK (pg_temp.olivares_witness(VALUE))`,
}

func TestDefinerRoutinesNeverRunTheCallersPgTempPostgres(t *testing.T) {
	ctx := context.Background()
	pg := isolatedPGSplit(t)
	st, err := Open(ctx, store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, MaxConns: 8}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ss := st.(*sqlStore)
	tenant := provisionTenant(t, st, "pg-temp")
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, e := sc.Sessions().Create(ctx, model.Session{ExternalID: "pg-temp"})
		return e
	}); err != nil {
		t.Fatal(err)
	}

	// attack runs `prepare` (before the plant), plants pg_temp, then `call`, all as the app role in
	// one transaction on a fresh connection, and returns what `call` answered.
	attack := func(t *testing.T, prepare []string, call string) error {
		t.Helper()
		db, err := sql.Open("pgx", pg.App)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := ss.dia.BindTenant(ctx, tx, tenant); err != nil {
			t.Fatal(err)
		}
		// Real participation in the lineage gate, so each routine passes its own guards and
		// reaches the statements that name a type.
		if _, err := tx.ExecContext(ctx, "SELECT pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended($1,0))", lineageGateKey); err != nil {
			t.Fatal(err)
		}
		for _, q := range prepare {
			if _, err := tx.ExecContext(ctx, q, tenant.String()); err != nil {
				t.Fatalf("prepare %q: %v", q, err)
			}
		}
		for _, q := range pgTempPlant {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				t.Fatalf("the app role cannot plant in pg_temp (%q): %v", q, err)
			}
		}
		if strings.Contains(call, "$1") {
			_, err = tx.ExecContext(ctx, call, tenant.String())
		} else {
			_, err = tx.ExecContext(ctx, call)
		}
		return err
	}
	refuseWitness := func(t *testing.T, err error) {
		t.Helper()
		if err != nil && strings.Contains(err.Error(), pgTempWitness) {
			t.Fatalf("the caller's pg_temp function ran inside the definer routine: %v", err)
		}
	}

	begin := "SELECT public.olivares_lineage_begin($1)"
	cases := []struct {
		name    string
		prepare []string
		call    string
	}{
		{"olivares_lineage_begin", nil, begin},
		{"olivares_lineage_finish", []string{begin}, "SELECT public.olivares_lineage_finish()"},
		{"olivares_lineage_seed", nil, "SELECT public.olivares_lineage_seed($1)"},
		{"olivares_lineage_drop", nil, "SELECT public.olivares_lineage_drop($1)"},
		{"olivares_lineage_complete", nil, "SELECT public.olivares_lineage_complete()"},
		{"lineage trigger on sessions", []string{begin}, "UPDATE public.sessions SET external_id = external_id WHERE tenant_id = $1"},
	}
	for _, r := range lineageRelations {
		fn := "olivares_lock_" + r.descriptor().Table
		cases = append(cases, struct {
			name    string
			prepare []string
			call    string
		}{fn, []string{begin}, "SELECT public." + fn + "($1)"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refuseWitness(t, attack(t, c.prepare, c.call))
		})
	}
}
