// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package migrate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/store"
)

func TestPhaseAndTrackingHelpersP20(t *testing.T) {
	t.Parallel()

	if Expand.String() != "expand" {
		t.Fatalf("Expand.String() = %q, want expand", Expand.String())
	}
	if Contract.String() != "contract" {
		t.Fatalf("Contract.String() = %q, want contract", Contract.String())
	}
	if Phase(99).String() != "expand" {
		t.Fatalf("Phase(99).String() = %q, want expand", Phase(99).String())
	}

	if got := quoteSQLIdentifier(`my"tbl`); got != `"my""tbl"` {
		t.Fatalf("quoteSQLIdentifier = %q", got)
	}

	sqliteDia, ok := dialect.New(store.EngineSQLite)
	if !ok {
		t.Fatal("dialect.New(sqlite) failed")
	}
	pgDia, ok := dialect.New(store.EnginePostgres)
	if !ok {
		t.Fatal("dialect.New(postgres) failed")
	}

	if got := trackingTableRef(sqliteDia, "schema_migrations"); got != `"main"."schema_migrations"` {
		t.Fatalf("trackingTableRef(sqlite) = %q", got)
	}
	if got := trackingTableRef(pgDia, "schema_migrations"); !strings.HasSuffix(got, `."schema_migrations"`) || !strings.Contains(got, dialect.EngineSchema) {
		t.Fatalf("trackingTableRef(postgres) = %q", got)
	}
	if ddl := TrackingTableDDL(sqliteDia, "schema_migrations_p20"); !strings.Contains(ddl, `"main"."schema_migrations_p20"`) || !strings.Contains(ddl, "reverted_at TEXT") {
		t.Fatalf("TrackingTableDDL(sqlite) = %q", ddl)
	}
	if ins := trackingInsert(pgDia, "schema_migrations_p20"); !strings.Contains(ins, "$1") || !strings.Contains(ins, "$4") {
		t.Fatalf("trackingInsert(postgres) = %q, want rebound placeholders", ins)
	}
}

func TestValidateMigrationPlanAndShapeP20(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, *sql.Tx) error { return nil }

	for name, m := range map[string]Migration{
		"nontx with Before": {Version: 1, Name: "b", NonTransactional: true, Before: noop},
		"nontx with Exec":   {Version: 1, Name: "e", NonTransactional: true, Exec: noop},
		"nontx with After":  {Version: 1, Name: "a", NonTransactional: true, After: noop},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := validateMigrationPlan(m, store.EnginePostgres); err == nil {
				t.Fatalf("validateMigrationPlan(%s) succeeded, want error", name)
			}
		})
	}

	// NonTransactional without callbacks skips transactional statement framing
	okNonTx := Migration{
		Version:          2,
		Name:             "concurrent_idx",
		NonTransactional: true,
		Stmts:            []string{"CREATE INDEX CONCURRENTLY idx_x ON t(c)"},
	}
	if err := validateMigrationPlan(okNonTx, store.EnginePostgres); err != nil {
		t.Fatalf("validateMigrationPlan(valid nontx) = %v, want nil", err)
	}

	// Transactional with COMMIT refused
	badTx := Migration{
		Version: 3,
		Name:    "bad_commit",
		Stmts:   []string{"CREATE TABLE x (id INT); COMMIT;"},
	}
	if err := validateMigrationPlan(badTx, store.EngineSQLite); err == nil || !strings.Contains(err.Error(), "COMMIT") {
		t.Fatalf("validateMigrationPlan(commit) = %v, want COMMIT error", err)
	}
}

func TestCallbackSQLTransactionControlP20(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		engine      store.Engine
		sql         string
		wantControl string
		wantErr     bool
	}{
		{
			name:   "sqlite normal ddl",
			engine: store.EngineSQLite,
			sql:    "CREATE TABLE t (id INTEGER PRIMARY KEY); INSERT INTO t VALUES (1);",
		},
		{
			name:        "sqlite rollback detected",
			engine:      store.EngineSQLite,
			sql:         "CREATE TABLE t (id INT); ROLLBACK;",
			wantControl: "ROLLBACK",
		},
		{
			name:        "sqlite savepoint detected",
			engine:      store.EngineSQLite,
			sql:         "SAVEPOINT sp1;",
			wantControl: "SAVEPOINT",
		},
		{
			name:   "sqlite trigger with case and nested end allowed",
			engine: store.EngineSQLite,
			sql:    "CREATE TRIGGER tr AFTER INSERT ON t BEGIN SELECT CASE WHEN 1=1 THEN 1 END; END;",
		},
		{
			name:   "sqlite temp trigger allowed",
			engine: store.EngineSQLite,
			sql:    "CREATE TEMP TRIGGER tr AFTER INSERT ON t BEGIN SELECT 1; END;",
		},
		{
			name:        "sqlite commit after trigger end detected",
			engine:      store.EngineSQLite,
			sql:         "CREATE TEMPORARY TRIGGER tr AFTER INSERT ON t BEGIN SELECT 1; END; COMMIT;",
			wantControl: "COMMIT",
		},
		{
			name:   "line and block comments ignored",
			engine: store.EngineSQLite,
			sql:    "-- BEGIN;\n/* ROLLBACK; */ SELECT 'COMMIT'; SELECT \"SAVEPOINT\";",
		},
		{
			name:    "sqlite unterminated block comment",
			engine:  store.EngineSQLite,
			sql:     "SELECT 1 /* never closed",
			wantErr: true,
		},
		{
			name:    "sqlite unterminated single quote",
			engine:  store.EngineSQLite,
			sql:     "SELECT 'unterminated",
			wantErr: true,
		},
		{
			name:    "sqlite unterminated double quote",
			engine:  store.EngineSQLite,
			sql:     `SELECT "unterminated`,
			wantErr: true,
		},
		{
			name:   "postgres nested block comments",
			engine: store.EnginePostgres,
			sql:    "/* outer /* inner COMMIT; */ still comment */ SELECT 1;",
		},
		{
			name:    "postgres unterminated nested block comment",
			engine:  store.EnginePostgres,
			sql:     "/* outer /* inner */ still open",
			wantErr: true,
		},
		{
			name:   "postgres dollar quoted function body",
			engine: store.EnginePostgres,
			sql:    "CREATE FUNCTION f() RETURNS void AS $fn$ BEGIN PERFORM 1; END; $fn$ LANGUAGE plpgsql;",
		},
		{
			name:    "postgres unterminated dollar quote",
			engine:  store.EnginePostgres,
			sql:     "SELECT $tag$ never closed",
			wantErr: true,
		},
		{
			name:   "postgres E escape string",
			engine: store.EnginePostgres,
			sql:    `SELECT E'it\'s ok; COMMIT;';`,
		},
		{
			name:    "postgres ambiguous backslash in plain single quote",
			engine:  store.EnginePostgres,
			sql:     `SELECT 'abc\def';`,
			wantErr: true,
		},
		{
			name:        "postgres start transaction detected",
			engine:      store.EnginePostgres,
			sql:         "START TRANSACTION;",
			wantControl: "START",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := callbackSQLTransactionControl(tc.sql, tc.engine)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("callbackSQLTransactionControl(%q) err = nil, want error", tc.sql)
				}
				return
			}
			if err != nil {
				t.Fatalf("callbackSQLTransactionControl(%q) unexpected err = %v", tc.sql, err)
			}
			if got != tc.wantControl {
				t.Fatalf("callbackSQLTransactionControl(%q) = %q, want %q", tc.sql, got, tc.wantControl)
			}
		})
	}
}

func TestDollarDelimiterAndBatchHelpersP20(t *testing.T) {
	t.Parallel()

	if d, ok := postgresDollarDelimiter("$$body$$"); !ok || d != "$$" {
		t.Fatalf("postgresDollarDelimiter($$) = (%q, %v)", d, ok)
	}
	if d, ok := postgresDollarDelimiter("$fn_1$body$fn_1$"); !ok || d != "$fn_1$" {
		t.Fatalf("postgresDollarDelimiter($fn_1$) = (%q, %v)", d, ok)
	}
	if _, ok := postgresDollarDelimiter("$1"); ok {
		t.Fatal("postgresDollarDelimiter($1) should be false")
	}
	if _, ok := postgresDollarDelimiter("$unclosed"); ok {
		t.Fatal("postgresDollarDelimiter($unclosed) should be false")
	}

	if !sqliteCreateTriggerPrefix([]string{"CREATE", "TRIGGER"}) ||
		!sqliteCreateTriggerPrefix([]string{"CREATE", "TEMP", "TRIGGER"}) ||
		!sqliteCreateTriggerPrefix([]string{"CREATE", "TEMPORARY", "TRIGGER"}) ||
		sqliteCreateTriggerPrefix([]string{"CREATE", "TABLE"}) {
		t.Fatal("sqliteCreateTriggerPrefix failed")
	}

	sentinel := errors.New("boom")
	planNoWrap := BatchPlan{TrackingTable: "schema_migrations"}
	if got := wrapPlanErr(planNoWrap, sentinel); !errors.Is(got, sentinel) {
		t.Fatalf("wrapPlanErr(no wrap) = %v", got)
	}
	if got := wrapPlanErr(BatchPlan{WrapErr: func(e error) error { return errors.New("wrapped") }}, nil); got != nil {
		t.Fatalf("wrapPlanErr(nil) = %v, want nil", got)
	}
	wrapped := wrapPlanErr(BatchPlan{WrapErr: func(e error) error { return errors.New("wrapped: " + e.Error()) }}, sentinel)
	if wrapped == nil || !strings.Contains(wrapped.Error(), "wrapped: boom") {
		t.Fatalf("wrapPlanErr(wrapped) = %v", wrapped)
	}

	migs := []Migration{{Version: 1}, {Version: 2, NonTransactional: true}}
	if !hasNonTransactional(migs) {
		t.Fatal("hasNonTransactional should be true")
	}
	if hasNonTransactional([]Migration{{Version: 1}}) {
		t.Fatal("hasNonTransactional should be false")
	}
	if !allApplied(map[int]bool{1: true, 2: true}, migs) {
		t.Fatal("allApplied should be true when all versions present")
	}
	if allApplied(map[int]bool{1: true}, migs) {
		t.Fatal("allApplied should be false when version 2 missing")
	}
}
