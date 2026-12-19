// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

func TestPhaseAndBatchHelperPredicatesCoverage(t *testing.T) {
	t.Parallel()
	if Expand.String() != "expand" {
		t.Errorf("Expand.String() = %q, want expand", Expand.String())
	}
	if Contract.String() != "contract" {
		t.Errorf("Contract.String() = %q, want contract", Contract.String())
	}

	// wrapPlanErr
	baseErr := errors.New("boom")
	if got := wrapPlanErr(BatchPlan{}, nil); got != nil {
		t.Errorf("wrapPlanErr(nil) = %v, want nil", got)
	}
	if got := wrapPlanErr(BatchPlan{}, baseErr); !errors.Is(got, baseErr) {
		t.Errorf("wrapPlanErr without wrapper = %v, want %v", got, baseErr)
	}
	wrapped := wrapPlanErr(BatchPlan{
		WrapErr: func(err error) error { return fmt.Errorf("mod: %w", err) },
	}, baseErr)
	if !errors.Is(wrapped, baseErr) || !strings.HasPrefix(wrapped.Error(), "mod: ") {
		t.Errorf("wrapPlanErr with wrapper = %v", wrapped)
	}

	// hasNonTransactional
	if hasNonTransactional([]Migration{{Version: 1}, {Version: 2}}) {
		t.Error("expected hasNonTransactional=false")
	}
	if !hasNonTransactional([]Migration{{Version: 1}, {Version: 2, NonTransactional: true}}) {
		t.Error("expected hasNonTransactional=true")
	}

	// allApplied
	applied := map[int]bool{1: true, 2: true}
	if !allApplied(applied, []Migration{{Version: 1}, {Version: 2}}) {
		t.Error("expected allApplied=true")
	}
	if allApplied(applied, []Migration{{Version: 1}, {Version: 3}}) {
		t.Error("expected allApplied=false when version 3 is missing")
	}

	// quoteSQLIdentifier
	if got := quoteSQLIdentifier(`my"table`); got != `"my""table"` {
		t.Errorf("quoteSQLIdentifier = %q, want %q", got, `"my""table"`)
	}
}

func TestValidateMigrationPlanAndShapeCoverage(t *testing.T) {
	t.Parallel()
	noop := func(context.Context, *sql.Tx) error { return nil }

	for _, tc := range []struct {
		name string
		m    Migration
	}{
		{"non-tx with Before", Migration{Version: 1, Name: "m1", NonTransactional: true, Before: noop}},
		{"non-tx with Exec", Migration{Version: 2, Name: "m2", NonTransactional: true, Exec: noop}},
		{"non-tx with After", Migration{Version: 3, Name: "m3", NonTransactional: true, After: noop}},
	} {
		if err := validateMigrationPlan(tc.m, store.EngineSQLite); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}

	// Non-transactional without callbacks bypasses statement transaction-control check.
	nonTxValid := Migration{
		Version:          4,
		Name:             "idx",
		NonTransactional: true,
		Stmts:            []string{"CREATE INDEX CONCURRENTLY idx_a ON t(a)"},
	}
	if err := validateMigrationPlan(nonTxValid, store.EnginePostgres); err != nil {
		t.Errorf("valid non-transactional migration failed: %v", err)
	}

	// Transactional migration with embedded COMMIT fails.
	badTx := Migration{
		Version: 5,
		Name:    "bad",
		Stmts:   []string{"CREATE TABLE t(id INT); COMMIT;"},
	}
	if err := validateMigrationPlan(badTx, store.EngineSQLite); err == nil {
		t.Error("transactional migration with COMMIT should fail")
	}
}

func TestCallbackSQLTransactionControlLexerCoverage(t *testing.T) {
	t.Parallel()

	// Clean statements with comments, quotes, dollar bodies, and SQLite triggers.
	cleanCases := []struct {
		name   string
		engine store.Engine
		sql    string
	}{
		{
			name:   "sqlite comments and literals",
			engine: store.EngineSQLite,
			sql:    "-- BEGIN\n/* COMMIT */ CREATE TABLE \"BEGIN\" (x TEXT DEFAULT 'ROLLBACK''COMMIT');",
		},
		{
			name:   "sqlite trigger with CASE END",
			engine: store.EngineSQLite,
			sql:    "CREATE TEMP TRIGGER tr AFTER INSERT ON t BEGIN SELECT CASE WHEN 1=1 THEN 1 ELSE 0 END; END; CREATE INDEX i ON t(x);",
		},
		{
			name:   "postgres nested block comments and dollar body",
			engine: store.EnginePostgres,
			sql:    "/* outer /* inner COMMIT */ */ CREATE FUNCTION f() RETURNS void AS $fn$ BEGIN PERFORM 1; END; $fn$ LANGUAGE plpgsql;",
		},
		{
			name:   "postgres escape string literal",
			engine: store.EnginePostgres,
			sql:    `INSERT INTO t(v) VALUES (E'line1\nCOMMIT');`,
		},
		{
			name:   "postgres dollar sign not a delimiter",
			engine: store.EnginePostgres,
			sql:    "SELECT $1, $2 FROM t;",
		},
	}
	for _, tc := range cleanCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl, err := callbackSQLTransactionControl(tc.sql, tc.engine)
			if err != nil || ctrl != "" {
				t.Errorf("callbackSQLTransactionControl = (%q, %v), want (\"\", nil)", ctrl, err)
			}
		})
	}

	// Detected transaction-control commands.
	for _, kw := range []string{"ABORT", "BEGIN", "COMMIT", "END", "PREPARE", "RELEASE", "ROLLBACK", "SAVEPOINT", "START"} {
		ctrl, err := callbackSQLTransactionControl("SELECT 1; "+kw+" TRANSACTION;", store.EnginePostgres)
		if err != nil || ctrl != kw {
			t.Errorf("keyword %s: got (%q, %v), want (%q, nil)", kw, ctrl, err, kw)
		}
	}

	// Lexer error cases: unterminated constructs and ambiguous PostgreSQL backslash.
	errCases := []struct {
		name   string
		engine store.Engine
		sql    string
	}{
		{"sqlite unterminated block comment", store.EngineSQLite, "SELECT 1 /* never closed"},
		{"postgres unterminated nested block comment", store.EnginePostgres, "/* outer /* inner */"},
		{"unterminated single quote", store.EngineSQLite, "SELECT 'unterminated"},
		{"unterminated double quote", store.EngineSQLite, `SELECT "unterminated`},
		{"postgres ambiguous backslash literal", store.EnginePostgres, `SELECT 'a\b'`},
		{"postgres unterminated escape string", store.EnginePostgres, `SELECT E'abc\`},
		{"postgres unterminated dollar quote", store.EnginePostgres, "SELECT $tag$ body without end"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := callbackSQLTransactionControl(tc.sql, tc.engine); err == nil {
				t.Errorf("expected lexer error for %q, got nil", tc.sql)
			}
		})
	}

	// Direct predicate helpers.
	if !sqliteCreateTriggerPrefix([]string{"CREATE", "TRIGGER"}) ||
		!sqliteCreateTriggerPrefix([]string{"CREATE", "TEMPORARY", "TRIGGER"}) ||
		sqliteCreateTriggerPrefix([]string{"CREATE", "TABLE"}) {
		t.Error("sqliteCreateTriggerPrefix mismatch")
	}
	if delim, ok := postgresDollarDelimiter("$$body$$"); !ok || delim != "$$" {
		t.Errorf("postgresDollarDelimiter($$) = (%q, %v)", delim, ok)
	}
	if delim, ok := postgresDollarDelimiter("$fn_1$body"); !ok || delim != "$fn_1$" {
		t.Errorf("postgresDollarDelimiter($fn_1$) = (%q, %v)", delim, ok)
	}
	if _, ok := postgresDollarDelimiter("$1"); ok {
		t.Error("postgresDollarDelimiter($1) should be false")
	}
	if !isSQLSpace('\f') || isSQLSpace('a') || !isSQLWordStart('_') || isSQLWordStart('9') || !isSQLWordPart('$') {
		t.Error("SQL character classification helpers mismatch")
	}
}
