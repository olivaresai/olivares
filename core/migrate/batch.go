// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/store"
)

// BatchPlan pairs a tracking table with its ordered migrations and optional
// error wrapper when batching across many module tracking namespaces.
type BatchPlan struct {
	TrackingTable string
	Migrations    []Migration
	WrapErr       func(error) error
}

// ApplyBatch applies migs against trackingTable while batching contiguous
// transactional migrations into a single transaction instead of opening one
// transaction per migration. When every migration in migs is already recorded in
// an existing trackingTable, ApplyBatch returns without starting a write transaction.
func ApplyBatch(ctx context.Context, db dialect.Execer, dia dialect.Dialect, trackingTable string, migs []Migration) error {
	if len(migs) == 0 {
		return nil
	}
	for _, m := range migs {
		if err := validateMigrationPlan(m, dia.Name()); err != nil {
			return err
		}
	}

	cols, err := dia.TableColumns(ctx, db, trackingTable)
	if err != nil {
		return fmt.Errorf("migrate: inspect tracking table %s: %w", trackingTable, err)
	}
	trackerExists := len(cols) > 0
	if trackerExists {
		applied, aerr := appliedVersions(ctx, db, dia, trackingTable)
		if aerr != nil {
			return aerr
		}
		if allApplied(applied, migs) {
			return nil
		}
	}

	if !hasNonTransactional(migs) {
		return runInTx(ctx, db, func(tx *sql.Tx) error {
			return ApplyTx(ctx, tx, dia, trackingTable, migs)
		})
	}

	if !trackerExists {
		if err := ensureTracking(ctx, db, dia, trackingTable); err != nil {
			return err
		}
	}
	applied, err := appliedVersions(ctx, db, dia, trackingTable)
	if err != nil {
		return err
	}
	for i := 0; i < len(migs); {
		if migs[i].NonTransactional {
			if !applied[migs[i].Version] {
				if err := applyOneNonTx(ctx, db, dia, trackingTable, migs[i]); err != nil {
					return err
				}
			}
			i++
			continue
		}
		j := i + 1
		for j < len(migs) && !migs[j].NonTransactional {
			j++
		}
		chunk := migs[i:j]
		if !allApplied(applied, chunk) {
			if err := runInTx(ctx, db, func(tx *sql.Tx) error {
				return ApplyTx(ctx, tx, dia, trackingTable, chunk)
			}); err != nil {
				return err
			}
		}
		i = j
	}
	return nil
}

// ApplyPlansBatch applies plans while batching missing tracking-table creation
// into one transaction and contiguous transactional plans into one transaction
// per contiguous run. Missing tracking tables are committed before pending
// migrations execute so a rolled-back migration leaves an empty tracker.
func ApplyPlansBatch(
	ctx context.Context,
	db dialect.Execer,
	dia dialect.Dialect,
	plans []BatchPlan,
	preTrackerDDLs ...string,
) error {
	if len(plans) == 0 {
		return nil
	}
	for _, p := range plans {
		if len(p.Migrations) == 0 {
			continue
		}
		for _, m := range p.Migrations {
			if err := validateMigrationPlan(m, dia.Name()); err != nil {
				return wrapPlanErr(p, err)
			}
		}
	}

	existing, err := listExistingTrackingTables(ctx, db, dia)
	if err != nil {
		return fmt.Errorf("migrate: list tracking tables: %w", err)
	}

	var missingTrackers []string
	var pending []BatchPlan
	for _, p := range plans {
		if len(p.Migrations) == 0 {
			continue
		}
		exists := existing[p.TrackingTable]
		if !exists && !strings.HasPrefix(p.TrackingTable, "schema_migrations") {
			cols, cerr := dia.TableColumns(ctx, db, p.TrackingTable)
			if cerr != nil {
				return wrapPlanErr(p, fmt.Errorf("inspect tracking table %s: %w", p.TrackingTable, cerr))
			}
			exists = len(cols) > 0
		}
		if !exists {
			missingTrackers = append(missingTrackers, p.TrackingTable)
			pending = append(pending, p)
			continue
		}
		applied, aerr := appliedVersions(ctx, db, dia, p.TrackingTable)
		if aerr != nil {
			return wrapPlanErr(p, aerr)
		}
		if !allApplied(applied, p.Migrations) {
			pending = append(pending, p)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	if len(missingTrackers) > 0 || len(preTrackerDDLs) > 0 {
		if err := runInTx(ctx, db, func(tx *sql.Tx) error {
			for _, ddl := range preTrackerDDLs {
				if _, err := tx.ExecContext(ctx, ddl); err != nil {
					return err
				}
			}
			for _, table := range missingTrackers {
				if _, err := tx.ExecContext(ctx, TrackingTableDDL(dia, table)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("migrate: ensure batch tracking tables: %w", err)
		}
	}

	for i := 0; i < len(pending); {
		if hasNonTransactional(pending[i].Migrations) {
			if err := ApplyBatch(ctx, db, dia, pending[i].TrackingTable, pending[i].Migrations); err != nil {
				return wrapPlanErr(pending[i], err)
			}
			i++
			continue
		}
		j := i + 1
		for j < len(pending) && !hasNonTransactional(pending[j].Migrations) {
			j++
		}
		if err := applyTransactionalPlansChunk(ctx, db, dia, pending[i:j]); err != nil {
			return err
		}
		i = j
	}
	return nil
}

// applyTransactionalPlansChunk runs contiguous transactional plans inside as few
// transactions as possible while preserving per-step commit boundaries before any
// subsequent hook-verified migration (e.g. a trigger transition with Before/After)
// in the same plan, so rolling back step k>0 does not erase step k-1.
func applyTransactionalPlansChunk(
	ctx context.Context,
	db dialect.Execer,
	dia dialect.Dialect,
	chunk []BatchPlan,
) error {
	// Split each plan into sub-segments whenever k > 0 has Before or After hooks.
	type batchStep struct {
		plan         BatchPlan
		migs         []Migration
		isolatedStep bool
	}
	var steps []batchStep
	for _, p := range chunk {
		start := 0
		for k, m := range p.Migrations {
			if k > start && (m.Before != nil || m.After != nil) {
				steps = append(steps, batchStep{
					plan:         p,
					migs:         p.Migrations[start:k],
					isolatedStep: start > 0,
				})
				start = k
			}
		}
		steps = append(steps, batchStep{
			plan:         p,
			migs:         p.Migrations[start:],
			isolatedStep: start > 0,
		})
	}

	for i := 0; i < len(steps); {
		start := i
		if steps[i].isolatedStep {
			i++
		} else {
			for i < len(steps) && !steps[i].isolatedStep {
				i++
			}
		}
		txSteps := steps[start:i]
		if err := runInTx(ctx, db, func(tx *sql.Tx) error {
			for _, st := range txSteps {
				if err := ApplyTx(ctx, tx, dia, st.plan.TrackingTable, st.migs); err != nil {
					return wrapPlanErr(st.plan, err)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func wrapPlanErr(p BatchPlan, err error) error {
	if err == nil || p.WrapErr == nil {
		return err
	}
	return p.WrapErr(err)
}

func hasNonTransactional(migs []Migration) bool {
	for _, m := range migs {
		if m.NonTransactional {
			return true
		}
	}
	return false
}

func listExistingTrackingTables(ctx context.Context, db dialect.Querier, dia dialect.Dialect) (map[string]bool, error) {
	var q string
	switch dia.Name() {
	case store.EngineSQLite:
		q = "SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'schema_migrations%'"
	case store.EnginePostgres:
		q = "SELECT tablename FROM pg_tables WHERE schemaname = pg_catalog.current_schema() AND tablename LIKE 'schema_migrations%'"
	default:
		return nil, fmt.Errorf("migrate: unsupported engine %q", dia.Name())
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

func allApplied(applied map[int]bool, migs []Migration) bool {
	for _, m := range migs {
		if !applied[m.Version] {
			return false
		}
	}
	return true
}

func runInTx(ctx context.Context, db dialect.Execer, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
