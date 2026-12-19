// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sync/atomic"

	"github.com/olivaresai/olivares/core/dr/opgate"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type auditReader struct {
	db                  *sql.DB
	dia                 dialect.Dialect
	directoryGuardRoles guardRoles
}

// OpenAuditReader performs catalog reads only. Normal serving admission and
// migrations remain in Open; this handle cannot publish a runtime or a writer.
func OpenAuditReader(ctx context.Context, cfg store.Config) (store.AuditReader, error) {
	reader, err := openOfflineReader(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return reader, nil
}

// OpenAuthReader shares the offline pool's database identity and role checks.
func OpenAuthReader(ctx context.Context, cfg store.Config) (*auditReader, error) { //nolint:revive // unexported-return: internal package; core/engine returns it as its AuthReader interface
	return openOfflineReader(ctx, cfg)
}

type extensionReader struct {
	*auditReader
	store *sqlStore
}

// OpenExtensionReader registers metadata projections in memory only. Optional
// fields absent from the physical table stay absent in every returned record.
func OpenExtensionReader(ctx context.Context, cfg store.Config, projections ...model.EntityDescriptor) (*extensionReader, error) { //nolint:revive // unexported-return: internal package; core/engine returns it as its ExtensionReader interface
	reg := newRegistry()
	for _, d := range currentCoreDescriptors() {
		if err := reg.registerCore(d); err != nil {
			return nil, err
		}
	}
	for _, projection := range projections {
		if err := reg.Register(projection); err != nil {
			return nil, err
		}
	}
	r, err := openOfflineReader(ctx, cfg)
	if err != nil {
		return nil, err
	}
	for _, projection := range projections {
		columns, err := r.dia.TableColumns(ctx, r.db, projection.Table)
		if err != nil {
			_ = r.Close()
			return nil, err
		}
		projection.Fields = slices.DeleteFunc(slices.Clone(projection.Fields), func(f model.FieldSpec) bool {
			return f.Nullable && !columns[f.Name]
		})
		reg.byKind[projection.Kind] = projection
	}
	reg.closed = true
	st := &sqlStore{
		engine: r.dia.Name(), db: r.db, dia: r.dia, clock: model.SystemClock{},
		reg: reg, directoryGuardRoles: r.directoryGuardRoles,
	}
	reader := &extensionReader{r, st}
	if cfg.Engine == store.EnginePostgres && cfg.AdminDSN != "" {
		st.adminDB, err = openAdminPool(ctx, r.dia, cfg)
		if err != nil {
			_ = reader.Close()
			return nil, err
		}
		posture, err := r.dia.ConnRolePosture(ctx, st.adminDB)
		if err != nil {
			_ = reader.Close()
			return nil, err
		}
		st.directoryAdminRole = guardRoleFact{Role: posture.Role, Known: posture.Role != ""}
	}
	return reader, nil
}

func (r *extensionReader) Close() error {
	if r.store.adminDB != nil {
		return errors.Join(r.store.adminDB.Close(), r.auditReader.Close())
	}
	return r.auditReader.Close()
}

func (r *extensionReader) View(ctx context.Context, tenant model.TenantID, read func(store.Scope) error) error {
	return r.store.view(ctx, tenant, read, false)
}

// RolloutState reads a control's durable state, as the store's RolloutState does, through the
// offline pool: no migration, no leadership, no write.
func (r *extensionReader) RolloutState(ctx context.Context, key string) (store.RolloutState, error) {
	return readRolloutState(ctx, r.db, r.dia, key)
}

func (r *extensionReader) ListOrgsVisible(ctx context.Context) ([]model.Org, bool, error) {
	tx, err := r.db.BeginTx(ctx, viewTxOptions(r.dia.Name()))
	if err != nil {
		return nil, false, viewBeginErr(ctx, err)
	}
	defer tx.Rollback() //nolint:errcheck // read-only inventory never commits
	if r.dia.Name() == store.EnginePostgres {
		if err := clearDirectoryTenant(ctx, tx, r.dia); err != nil {
			return nil, false, err
		}
	}
	return (&systemScope{s: r.store, tx: tx}).ListOrgsVisible(ctx)
}

// OpenDRReader reads SQLite snapshots without admitting their module census for
// runtime use. PostgreSQL DR retains its existing role and admission preflights.
func OpenDRReader(ctx context.Context, cfg store.Config) (store.DRReader, error) {
	if cfg.Engine != store.EngineSQLite {
		return nil, fmt.Errorf("sqlstore: offline DR snapshot reader requires SQLite")
	}
	return openOfflineReader(ctx, cfg)
}

// auditReaderAfterBeginTestHook runs just after an audit reader's transaction began, for
// tests that end that transaction the way database/sql does when a caller leaves.
var auditReaderAfterBeginTestHook atomic.Pointer[func(context.Context, *sql.Tx)]

// SetAuditReaderAfterBeginHookForTest installs hook at the point after an audit reader's
// ListOrgs began its transaction, and returns the function that puts the previous hook
// back. hook receives the context and the transaction. It runs for every reader of the
// process, so it recognizes its own call by the context. For tests only; while none is
// installed the cost is one atomic load.
func SetAuditReaderAfterBeginHookForTest(hook func(context.Context, *sql.Tx)) (restore func()) {
	var next *func(context.Context, *sql.Tx)
	if hook != nil {
		next = &hook
	}
	previous := auditReaderAfterBeginTestHook.Swap(next)
	return func() { auditReaderAfterBeginTestHook.Store(previous) }
}

func (r *auditReader) ListOrgs(ctx context.Context) (orgs []model.Org, err error) {
	// A statement of a read whose caller left can meet the transaction database/sql already
	// rolled back: see Mutate.
	defer func() { err = withEndedTxContext(ctx, err) }()
	if r.dia.Name() != store.EngineSQLite {
		return nil, store.ErrEnumerationNotAuthoritative
	}
	tx, err := r.db.BeginTx(ctx, viewTxOptions(r.dia.Name()))
	if err != nil {
		return nil, viewBeginErr(ctx, err)
	}
	defer tx.Rollback() //nolint:errcheck // read-only snapshot never commits
	if hook := auditReaderAfterBeginTestHook.Load(); hook != nil {
		(*hook)(ctx, tx)
	}
	s := &sqlStore{engine: r.dia.Name(), db: r.db, dia: r.dia, clock: model.SystemClock{}}
	return (&systemScope{s: s, tx: tx}).ListOrgs(ctx)
}

func openOfflineReader(ctx context.Context, cfg store.Config) (*auditReader, error) {
	if !cfg.PoolMode.Valid() {
		return nil, fmt.Errorf("sqlstore: %w: got %q", store.ErrInvalidPGPoolMode, cfg.PoolMode)
	}
	dia, ok := dialect.NewForAppRoleWithPoolMode(cfg.Engine, dialect.DefaultAppRole, cfg.PoolMode)
	if !ok {
		return nil, fmt.Errorf("sqlstore: unsupported engine %q", cfg.Engine)
	}
	var db *sql.DB
	var roles guardRoles
	var err error
	if cfg.Engine == store.EngineSQLite {
		target, resolveErr := opgate.ResolveSQLiteTarget(cfg.DSN)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if target.Memory() {
			return nil, fmt.Errorf("%w: offline verification requires an existing ledger", store.ErrNotFound)
		}
		info, statErr := os.Stat(target.CanonicalPath())
		if statErr != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: no ledger at %s", store.ErrNotFound, target.CanonicalPath())
		}
		// Rebuild from the resolved identity so caller pragmas cannot enable writes
		// or replace the existing file. Do not set journal mode or chmod its files.
		u := url.URL{Scheme: "file", Path: target.CanonicalPath()}
		q := url.Values{"mode": {"ro"}, "_pragma": {"query_only(1)", "busy_timeout(5000)", opgate.SQLiteTempStoreMemory}}
		u.RawQuery = q.Encode()
		db, err = sql.Open("sqlite", u.String())
		if err == nil {
			db.SetMaxOpenConns(1)
		}
	} else {
		db, err = openPostgres(cfg)
	}
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*auditReader, error) {
		_ = db.Close()
		return nil, err
	}
	if cfg.Engine == store.EnginePostgres {
		posture, err := dia.ConnRolePosture(ctx, db)
		if err != nil {
			return fail(err)
		}
		if posture.RLSUnsafe() {
			return fail(fmt.Errorf("sqlstore: offline verification requires a NOSUPERUSER NOBYPASSRLS application role"))
		}

		roles.App = guardRoleFact{Role: posture.Role, Known: posture.Role != ""}
		roles.OwnerConfigured = cfg.OwnerDSN != ""
		if roles.OwnerConfigured {
			owner, err := openOwnerPool(ctx, dia, cfg, cfg.OwnerDSN)
			if err != nil {
				return fail(err)
			}
			defer owner.Close() //nolint:errcheck // transient topology reads only
			var appID string
			if err := withPinnedReadOnlyQuerier(ctx, db, dia, func(q dialect.Querier) error {
				var idErr error
				appID, idErr = auditDatabaseIdentity(ctx, q)
				return idErr
			}); err != nil {
				return fail(err)
			}
			ownerID, err := auditDatabaseIdentity(ctx, owner)
			if err != nil {
				return fail(err)
			}
			if appID != ownerID {
				return fail(fmt.Errorf("sqlstore: --owner-dsn must name the application's database and cluster"))
			}
			role, err := dia.ConnRoleIdentity(ctx, owner)
			if err != nil {
				return fail(err)
			}
			roles.Owner = guardRoleFact{Role: role, Known: role != ""}
			// The full relation verifier calibrates CHECK constraints with DDL;
			// offline verification uses only the catalog-based ACL verifier.
			tx, err := db.BeginTx(ctx, viewTxOptions(cfg.Engine))
			if err != nil {
				return fail(err)
			}
			if err := pinTxSearchPath(ctx, tx, dia); err != nil {
				_ = tx.Rollback()
				return fail(err)
			}
			var oid, ownerOID int64
			var actualOwner string
			err = tx.QueryRowContext(ctx, `SELECT c.oid::pg_catalog.int8, c.relowner::pg_catalog.int8, r.rolname
				FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
				JOIN pg_catalog.pg_roles r ON r.oid=c.relowner
				WHERE n.nspname=$1 AND c.relname=$2`, dialect.EngineSchema, dialect.LoginCapabilityObservationTable).Scan(&oid, &ownerOID, &actualOwner)
			if err == nil && actualOwner != role {
				err = fmt.Errorf("sqlstore: login capability owner differs from --owner-dsn")
			}
			if err == nil {
				app := posture.Role
				if app == role {
					app = ""
				}
				err = verifyPostgresLoginCapabilityACL(ctx, tx, oid, ownerOID, app)
			}
			_ = tx.Rollback()
			if err != nil {
				return fail(err)
			}
		}
		if err := withPinnedReadOnlyQuerier(ctx, db, dia, func(q dialect.Querier) error {
			return verifyAppendOnlyACL(ctx, q, dia, []string{auditTable})
		}); err != nil {
			return fail(err)
		}
	}
	return &auditReader{db: db, dia: dia, directoryGuardRoles: roles}, nil
}

func auditDatabaseIdentity(ctx context.Context, db dialect.Querier) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT system_identifier::text || ':' ||
		(SELECT oid::text FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
		FROM pg_catalog.pg_control_system()`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", sql.ErrNoRows
	}
	var identity string
	if err := rows.Scan(&identity); err != nil {
		return "", err
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return identity, nil
}

func (r *auditReader) Close() error { return r.db.Close() }

func (r *auditReader) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	s := &sqlStore{engine: r.dia.Name(), db: r.db, dia: r.dia, clock: model.SystemClock{}}
	return s.authView(ctx, fn, false)
}

func (r *auditReader) ViewAudit(ctx context.Context, tenant model.TenantID, fn func(store.AuditLog) error) (err error) {
	// A statement of an audit read whose caller left can meet the transaction database/sql
	// already rolled back: see Mutate.
	defer func() { err = withEndedTxContext(ctx, err) }()
	if tenant.IsZero() {
		return store.ErrNoTenant
	}
	tx, err := r.db.BeginTx(ctx, viewTxOptions(r.dia.Name()))
	if err != nil {
		return viewBeginErr(ctx, err)
	}
	defer tx.Rollback() //nolint:errcheck // read snapshot never commits
	if r.dia.Name() == store.EnginePostgres {
		if err := r.dia.BindTenant(ctx, tx, tenant); err != nil {
			return viewBeginErr(ctx, err)
		}
	}
	// SQLite audit reads have explicit tenant predicates and need no scope-table write.
	return fn(&auditLog{tx: tx, tenant: tenant, dia: r.dia, readOnly: true, clock: model.SystemClock{}})
}
