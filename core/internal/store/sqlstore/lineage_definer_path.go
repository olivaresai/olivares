// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/store"
)

// A SECURITY DEFINER routine runs with its owner's privileges, and PostgreSQL resolves the
// relations and types its body names through pg_temp first unless the search path names pg_temp
// explicitly. With `search_path = pg_catalog` alone, a role that may execute
// the routine and keeps TEMP plants pg_temp.text (a domain whose CHECK calls its own function) and
// the routine's `::text` casts run that function as the owner. Measured on every lineage routine,
// lock and trigger function before this edition.
//
// The lineage guards therefore have a third edition, installed by version 3 of the lineage guard
// tracker: every lineage SECURITY DEFINER function is replaced in place with
// `search_path = pg_catalog, pg_temp` (pg_temp last, so it is searched for nothing a body names
// before pg_catalog) and with every type its body names schema-qualified. Editions 1 and 2 stay as
// they were written: they are what earlier versions installed and what this upgrade replaces.
const (
	lineageDefinerPathGuardVersion = 3
	lineageDefinerPathGuardName    = "definer_search_path"

	// What pg_proc.proconfig reads, as text, for each edition's SET clause.
	legacyDefinerConfig   = "{search_path=pg_catalog}"
	hardenedDefinerConfig = `{"search_path=pg_catalog, pg_temp"}`
)

var (
	unqualifiedTypeCast = regexp.MustCompile(`::(text|oid)\b`)
	unqualifiedTextDecl = regexp.MustCompile(`\b([a-z_]+) text;`)
	legacyDefinerSet    = regexp.MustCompile(`SET search_path ?= ?pg_catalog AS `)
)

// hardenDefinerBody schema-qualifies the types a lineage body names: the `::text` and `::oid`
// casts and the `text` variables of its DECLARE section.
func hardenDefinerBody(body string) string {
	body = unqualifiedTypeCast.ReplaceAllString(body, "::pg_catalog.$1")
	return unqualifiedTextDecl.ReplaceAllString(body, "$1 pg_catalog.text;")
}

// hardenLineageObject is the edition 3 form of a PostgreSQL lineage function. Triggers, tables
// and SQLite objects are returned unchanged.
func hardenLineageObject(dia dialect.Dialect, object lineageSQLObject) lineageSQLObject {
	if dia.Name() != store.EnginePostgres || object.body == "" {
		return object
	}
	body := hardenDefinerBody(object.body)
	statement := strings.Replace(object.statement, object.body, body, 1)
	statement = legacyDefinerSet.ReplaceAllString(statement, "SET search_path = pg_catalog, pg_temp AS ")
	object.body, object.statement, object.config = body, statement, hardenedDefinerConfig
	return object
}

// lineageDefinerPathGuardObjects is edition 3: edition 2 with every function hardened.
func lineageDefinerPathGuardObjects(dia dialect.Dialect) []lineageSQLObject {
	objects := lineageWorkspaceTreeGuardObjects(dia)
	out := make([]lineageSQLObject, len(objects))
	for i, object := range objects {
		out[i] = hardenLineageObject(dia, object)
	}
	return out
}

// lineageGuardVersionRecorded reports whether the tracker records `version` under `name`. A
// missing tracker is not recorded; a row that is not the canonical record is refused.
func lineageGuardVersionRecorded(ctx context.Context, tx *sql.Tx, dia dialect.Dialect, version int, name string) (bool, error) {
	columns, err := dia.TableColumns(ctx, tx, lineageGuardsTracker)
	if err != nil || len(columns) == 0 {
		return false, err
	}
	var recorded, phase string
	var reverted sql.NullString
	err = tx.QueryRowContext(ctx, dia.Rebind("SELECT name, phase, reverted_at FROM "+directoryWriterRelation(dia, lineageGuardsTracker)+" WHERE version = ?"),
		version).Scan(&recorded, &phase, &reverted)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	case recorded != name || phase != migrate.Expand.String() || reverted.Valid:
		return false, lineageUnavailable("noncanonical lineage guard tracking record", nil)
	}
	return true, nil
}

// reconcileLineageDefinerPath moves every lineage function from edition 2 to edition 3 once. It
// refuses a database whose edition 2 function is absent or altered, replaces each in place (the
// owner, the ACL and the triggers that call it are kept), and verifies the whole inventory.
func reconcileLineageDefinerPath(ctx context.Context, db dialect.Execer, dia dialect.Dialect, hardened bool, roles guardRoles) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	recorded, err := lineageGuardVersionRecorded(ctx, tx, dia, lineageDefinerPathGuardVersion, lineageDefinerPathGuardName)
	if err != nil || recorded {
		return err // a recorded edition 3 was verified by reconcileLineageGuardsForWorkspaceTree
	}
	if tree, err := lineageWorkspaceTreeGuardsRecorded(ctx, tx, dia); err != nil {
		return err
	} else if !tree {
		return lineageUnavailable("edition 3 needs the edition 2 guards", nil)
	}
	if err := migrate.ApplyTx(ctx, tx, dia, lineageGuardsTracker, []migrate.Migration{{
		Version: lineageDefinerPathGuardVersion, Name: lineageDefinerPathGuardName,
		Exec: func(ctx context.Context, tx *sql.Tx) error { return replaceLineageDefiners(ctx, tx, dia, roles) },
	}}); err != nil {
		return err
	}
	objects := lineageDefinerPathGuardObjects(dia)
	for _, object := range objects {
		present, err := verifyLineageGuard(ctx, tx, dia, object)
		if err != nil || !present {
			return lineageUnavailable("missing or altered guard "+object.name, err)
		}
	}
	if err := verifyLineageSourcesFor(ctx, tx, dia, objects); err != nil {
		return err
	}
	if dia.Name() == store.EnginePostgres {
		if err := reconcileLineageACL(ctx, tx, dia, hardened, roles); err != nil {
			return err
		}
		if err := verifyPostgresUserAuthorityLock(ctx, tx, roles); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// replaceLineageDefiners swaps each edition 2 function for its edition 3 form with CREATE OR
// REPLACE, which keeps its owner, its EXECUTE grants and every trigger bound to it, and gives the
// User authority lock the same search path. SQLite has no definer functions: its edition 3 is its
// edition 2.
func replaceLineageDefiners(ctx context.Context, tx *sql.Tx, dia dialect.Dialect, roles guardRoles) error {
	if dia.Name() != store.EnginePostgres {
		return nil
	}
	for _, object := range lineageWorkspaceTreeGuardObjects(dia) {
		if object.body == "" {
			continue
		}
		present, err := verifyLineageGuard(ctx, tx, dia, object)
		if err != nil || !present {
			return lineageUnavailable("missing or altered edition 2 function "+object.name, err)
		}
		next := hardenLineageObject(dia, object)
		if _, err := tx.ExecContext(ctx, strings.Replace(next.statement, "CREATE FUNCTION ", "CREATE OR REPLACE FUNCTION ", 1)); err != nil {
			return lineageUnavailable("install "+next.name, err)
		}
		if present, err := verifyLineageGuard(ctx, tx, dia, next); err != nil || !present {
			return lineageUnavailable("new function did not verify "+next.name, err)
		}
	}
	// The lock is verified at its earlier form first (edition 3 is not recorded yet in this
	// transaction): drift is refused, never overwritten.
	if err := verifyPostgresUserAuthorityLock(ctx, tx, roles); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, alterUserAuthorityLockPath)
	return err
}

// definerPathRecorded reports, on PostgreSQL, whether the lineage guard tracker records edition 3.
func definerPathRecorded(ctx context.Context, q rowQuerier) (bool, error) {
	var recorded bool
	err := q.QueryRowContext(ctx, `SELECT pg_catalog.to_regclass('public.`+lineageGuardsTracker+`') IS NOT NULL`).Scan(&recorded)
	if err != nil || !recorded {
		return false, err
	}
	err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM public.`+lineageGuardsTracker+`
 WHERE version = $1 AND name = $2 AND reverted_at IS NULL)`, lineageDefinerPathGuardVersion, lineageDefinerPathGuardName).Scan(&recorded)
	return recorded, err
}

// authorityFunctionConfigs is the proconfig, as text, an authority function may carry:
//   - the User authority lock (owned by the schema owner) moves to pg_temp last with edition 3,
//     in the same transaction as the lineage functions;
//   - the directory inventory is owned by its own NOLOGIN role and installed by a DBA, so the
//     store cannot alter it: its install command upgrades it (installDirectoryInventoryTx), and
//     until a DBA runs it the exact earlier form, whose body and signature name only qualified
//     types and relations, is still accepted;
//   - the retention handler is SECURITY INVOKER and keeps its search path.
func authorityFunctionConfigs(ctx context.Context, q rowQuerier, name string, inventory, retention bool) ([]string, error) {
	switch {
	case retention:
		return []string{legacyDefinerConfig}, nil
	case inventory:
		return []string{hardenedDefinerConfig, legacyDefinerConfig}, nil
	}
	recorded, err := definerPathRecorded(ctx, q)
	if err != nil {
		return nil, directoryUnavailable("read the definer search path edition", err)
	}
	if recorded {
		return []string{hardenedDefinerConfig}, nil
	}
	return []string{legacyDefinerConfig}, nil
}

// alterUserAuthorityLockPath gives the User authority lock its edition 3 search path. Its body
// names only qualified types and relations, so only the SET clause changes; the function keeps
// its owner and its EXECUTE grants.
const alterUserAuthorityLockPath = "ALTER FUNCTION public.olivares_lock_core_user_authority(text) SET search_path = pg_catalog, pg_temp"
