// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/olivaresai/olivares/core/dr/opgate"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/store"
)

// NeedsMigration inspects an existing store strictly read-only and reports whether
// opening it with this binary and schema registration would run any core, auxiliary,
// rollout-control, module descriptor, module file, or guard-edition migration.
//
// It never creates the database file, opens no write transaction, changes no SQLite
// journal mode, and applies no DDL. Any error, unreadable catalog, unrecognized or
// ahead schema version, or incomplete guard rollout fails closed (returns true) so
// callers never skip a pre-migration snapshot when uncertain.
func NeedsMigration(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error) (bool, error) {
	dia, ok := dialect.New(cfg.Engine)
	if !ok {
		return true, fmt.Errorf("sqlstore: unsupported engine %q", cfg.Engine)
	}

	reg := newRegistry()
	for _, d := range currentCoreDescriptors() {
		if err := reg.registerCore(d); err != nil {
			return true, fmt.Errorf("sqlstore: core registry: %w", err)
		}
	}
	if err := reg.registerCoreUserAuthorityInvariants(); err != nil {
		return true, fmt.Errorf("sqlstore: User authority retention: %w", err)
	}
	if err := reg.declareAuthPartitionReaders(); err != nil {
		return true, fmt.Errorf("sqlstore: auth partition readers: %w", err)
	}
	if register != nil {
		if err := register(reg); err != nil {
			return true, fmt.Errorf("sqlstore: module registration: %w", err)
		}
	}
	reg.closed = true

	moduleMigrations, err := prepareModuleFileMigrations(dia, cfg.Engine, reg)
	if err != nil {
		return true, fmt.Errorf("sqlstore: prepare module file migrations: %w", err)
	}

	readCfg := cfg
	switch cfg.Engine {
	case store.EngineSQLite:
		target, err := opgate.ResolveSQLiteTarget(cfg.DSN)
		if err != nil {
			return true, err
		}
		if target.Memory() {
			return true, nil
		}
		if _, err := os.Stat(target.CanonicalPath()); errors.Is(err, os.ErrNotExist) {
			return true, nil
		} else if err != nil {
			return true, fmt.Errorf("sqlstore: inspect sqlite store: %w", err)
		}
		readCfg.DSN = target.DriverDSN()
	case store.EnginePostgres:
		// In a split-role PostgreSQL deployment, the owner role owns and reads
		// the migration trackers and guard control-plane tables; the runtime app
		// role may lack privileges on some control-plane catalogs.
		if ownerDSN := strings.TrimSpace(cfg.OwnerDSN); ownerDSN != "" {
			readCfg.DSN = ownerDSN
		}
	default:
		return true, fmt.Errorf("sqlstore: unsupported engine %q", cfg.Engine)
	}

	db, err := openForRead(readCfg)
	if err != nil {
		return true, err
	}
	defer db.Close() //nolint:errcheck // transient read-only pool

	var q guardEditionQuerier = db
	if cfg.Engine == store.EnginePostgres {
		// Enforce server-side READ ONLY on PostgreSQL so no query here can ever mutate.
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return true, err
		}
		defer tx.Rollback() //nolint:errcheck // read-only probe transaction
		q = tx
	}

	// 1. Core migrations: every compiled version must be actively tracked, with no
	// unrecognized or ahead version.
	compiledCore := compiledCoreMigrationVersions(dia)
	coreOK, err := trackingTableMatchesCore(ctx, q, dia, compiledCore, int64(coreSupportedMigrationVersion))
	if err != nil || !coreOK {
		return true, err
	}

	// 2. Auxiliary boot schema tracking tables.
	auxTrackers := []struct {
		table    string
		versions []int
	}{
		{"schema_migrations_rollout", []int{1}},
		{"schema_migrations_rollout_guards", []int{1, 2}},
		{"schema_migrations_directory_guards", []int{1}},
		{"schema_migrations_os_account_guards", []int{1}},
		{"schema_migrations_lineage_guards", []int{1, 2, 3}},
	}
	if cfg.Engine == store.EnginePostgres {
		auxTrackers = append(auxTrackers,
			struct {
				table    string
				versions []int
			}{"schema_migrations_appendonly_scope", []int{1}},
			struct {
				table    string
				versions []int
			}{"schema_migrations_leader", []int{1}},
			struct {
				table    string
				versions []int
			}{"schema_migrations_audit_blind_guards", []int{1}},
		)
	} else {
		for _, desc := range reg.moduleDescriptors() {
			if desc.Table == dialect.RecordingFrameTable {
				auxTrackers = append(auxTrackers, struct {
					table    string
					versions []int
				}{recordingFrameGuardTracker, []int{recordingFrameGuardVersion}})
				break
			}
		}
	}
	for _, aux := range auxTrackers {
		ok, err := trackingTableHasVersions(ctx, q, dia, aux.table, aux.versions, false)
		if err != nil || !ok {
			return true, err
		}
	}

	// 3. Rollout controls: every declared control must already be classified.
	for _, ctrl := range reg.rolloutControls() {
		var present int
		sel := dia.Rebind("SELECT 1 FROM " + dialect.ControlRolloutStateTable + " WHERE control_key = ?")
		if err := q.QueryRowContext(ctx, sel, ctrl.Key).Scan(&present); errors.Is(err, sql.ErrNoRows) {
			return true, nil
		} else if err != nil {
			return true, err
		}
	}

	// 4. Module entity descriptors: tracker v1, table, every declared field, and every declared index.
	for _, desc := range reg.moduleDescriptors() {
		ok, err := trackingTableHasVersions(ctx, q, dia, "schema_migrations_tbl_"+desc.Table, []int{1}, false)
		if err != nil || !ok {
			return true, err
		}
		haveCols, err := dia.TableColumns(ctx, q, desc.Table)
		if err != nil {
			return true, err
		}
		if len(haveCols) == 0 {
			return true, nil
		}
		for _, f := range desc.Fields {
			if !haveCols[f.Name] {
				return true, nil
			}
		}
		wantIdx := make([]string, 0, len(desc.Indexes))
		for _, f := range desc.Fields {
			if f.Indexed {
				wantIdx = append(wantIdx, desc.Table+"_"+f.Name+"_idx")
			}
		}
		for _, ix := range desc.Indexes {
			wantIdx = append(wantIdx, ix.Name)
		}
		if len(wantIdx) > 0 {
			haveIdx, err := tableIndexNames(ctx, q, dia, desc.Table)
			if err != nil {
				return true, err
			}
			for _, idx := range wantIdx {
				if !indexNamePresent(haveIdx, idx, cfg.Engine) {
					return true, nil
				}
			}
		}
	}

	// 5. Module file migrations: every version actively tracked, none ahead.
	for _, plan := range moduleMigrations {
		want := make([]int, len(plan.migrations))
		for i, m := range plan.migrations {
			want[i] = m.Version
		}
		ok, err := trackingTableHasVersions(ctx, q, dia, plan.trackingTable, want, true)
		if err != nil || !ok {
			return true, err
		}
	}

	// 6. Guard edition and commercial admission history: must already stand on this
	// binary's completed edition (not a predecessor that requires a guard transition)
	// and, on PostgreSQL, have its current rollout gate closed in ready/verified state.
	_, manifest, _, err := bootGuardCensus(ctx, q, dia, reg.appendOnlyTables())
	if err != nil {
		return true, err
	}
	hist, err := guardAdmissionVerifyHistory(ctx, q, dia, manifest)
	if err != nil {
		// An unrecognized or predecessor-only guard history (for example, opening a
		// Community store with a Business binary) means a transition or refusal runs.
		return true, nil
	}
	currentEdition := hist.Kind == guardEditionHistoryCurrentV9Completed ||
		hist.Kind == guardEditionHistoryDirectV9Completed ||
		(hist.Kind == guardEditionHistoryTransitioned && hist.CompletedV9)
	if !currentEdition {
		return true, nil
	}
	if cfg.Engine == store.EnginePostgres {
		if hist.GateState != guardEditionGateCurrent ||
			hist.Gate.Phase != gatePhaseReady ||
			hist.Gate.Condition != gateConditionVerified {
			return true, nil
		}
	}

	return false, nil
}

func trackingTableMatchesCore(
	ctx context.Context,
	q dialect.Querier,
	dia dialect.Dialect,
	compiled map[int64]struct{},
	maxSupported int64,
) (bool, error) {
	cols, err := dia.TableColumns(ctx, q, coreTrackingTable)
	if err != nil {
		return false, err
	}
	if len(cols) == 0 {
		return false, nil
	}
	recs, err := readTrackingTable(ctx, q, dia, coreTrackingTable)
	if err != nil {
		return false, err
	}
	active := make(map[int64]bool, len(recs))
	for _, r := range recs {
		v := int64(r.Version)
		if v > maxSupported {
			return false, nil
		}
		if _, known := compiled[v]; !known {
			return false, nil
		}
		if !r.Reverted {
			active[v] = true
		}
	}
	for v := range compiled {
		if !active[v] {
			return false, nil
		}
	}
	return true, nil
}

func trackingTableHasVersions(
	ctx context.Context,
	q dialect.Querier,
	dia dialect.Dialect,
	table string,
	want []int,
	rejectAhead bool,
) (bool, error) {
	if !trackingTableRE.MatchString(table) {
		return false, fmt.Errorf("sqlstore: invalid tracking table name %q", table)
	}
	cols, err := dia.TableColumns(ctx, q, table)
	if err != nil {
		return false, err
	}
	if len(cols) == 0 {
		return false, nil
	}
	recs, err := readTrackingTable(ctx, q, dia, table)
	if err != nil {
		return false, err
	}
	maxWant := 0
	for _, v := range want {
		if v > maxWant {
			maxWant = v
		}
	}
	active := make(map[int]bool, len(recs))
	for _, r := range recs {
		if rejectAhead && r.Version > maxWant {
			return false, nil
		}
		if !r.Reverted {
			active[r.Version] = true
		}
	}
	for _, v := range want {
		if !active[v] {
			return false, nil
		}
	}
	return true, nil
}

func tableIndexNames(ctx context.Context, q dialect.Querier, dia dialect.Dialect, table string) (map[string]bool, error) {
	var query string
	switch dia.Name() {
	case store.EngineSQLite:
		query = "SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = ?"
	case store.EnginePostgres:
		query = "SELECT indexname FROM pg_indexes WHERE schemaname = pg_catalog.current_schema() AND tablename = $1"
	default:
		return nil, fmt.Errorf("sqlstore: unsupported engine %q", dia.Name())
	}
	rows, err := q.QueryContext(ctx, query, table)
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

func indexNamePresent(have map[string]bool, want string, engine store.Engine) bool {
	if have[want] {
		return true
	}
	if engine == store.EnginePostgres {
		lower := strings.ToLower(want)
		if have[lower] {
			return true
		}
		if len(lower) > 63 && have[lower[:63]] {
			return true
		}
	}
	return false
}
