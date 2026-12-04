// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// recordingframerelease.go is the store half of the recording retention purge: core v37,
// the SQLite frame guard's tracked migration, the purge role's per-boot grants, and the one
// release path. The rule itself, and the objects, are in dialect/recordingframerelease.go.
//
// THE RELEASE PATH IS THE ONLY WAY A FRAME LEAVES THE DATABASE. On PostgreSQL the
// application pool calls the release routine, which runs as the NOLOGIN purge role: the
// application role has no DELETE on the frames and no INSERT on the release relation. On
// SQLite, which has no roles, the release row and the delete are one transaction and the
// frame trigger enforces the same rule. The store capability, its holds and the API are a
// later change; this file is the database mechanism they will call.

const (
	coreRecordingFrameReleaseVersion = 37
	coreRecordingFrameReleaseName    = "recording_frame_release"

	recordingFrameGuardTracker = "schema_migrations_recording_frame_guard"
	recordingFrameGuardVersion = 1
	recordingFrameGuardName    = "recording_frame_release_guard"
)

var (
	// errRecordingPurgeRoleMissing is the refusal of a PostgreSQL deployment without the
	// purge role and its release routine: a single-role deployment, or one whose
	// `olivares db init` predates the purge.
	errRecordingPurgeRoleMissing = errors.New("the purge needs the purge role: run `olivares db init` as the database owner")
	// errRecordingPurgeFenceStale is the refusal while the previous guard fence is
	// installed.
	errRecordingPurgeFenceStale = errors.New("the recording purge is off while the previous guard event fence is installed: " + recordingPurgeFenceStep)
	// errRecordingPurgeFenceDivergent is the refusal while the fence handler is neither
	// the current nor the previous one.
	errRecordingPurgeFenceDivergent = errors.New("the recording purge is off: the guard event fence handler is not one this build declares")
	// errRecordingFramesAlreadyReleased is a second release of one session: the exported
	// sentinel, which a retention sweep reads as a lost race.
	errRecordingFramesAlreadyReleased = store.ErrRecordingFramesAlreadyReleased
	// errRecordingReleaseRefused is every other refusal of a release: a malformed argument,
	// a session that does not exist, is not sealed, is sealed with another chain tip, or
	// whose seal event is not in the ledger.
	errRecordingReleaseRefused = errors.New("recording frame release refused")
)

var recordingSealDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// coreRecordingFrameReleaseMigration is core v37: the release relation with its tenant and
// append-only guards on both engines and, on PostgreSQL, the recording frame guard function
// the frame trigger is rebound to. In a split topology the application role is denied every
// write on the release relation in the same transaction: the default privileges the owner's
// tables are born with include INSERT, and only the release routine writes a release.
//
// It CONVERGES, as every core migration from v20 on does: a store whose v37 record is
// missing while its objects exist (a restored tracker, a predecessor reconstructed from a
// current store) re-runs it. Each object is created only when absent; one that exists is
// verified to be the one v37 creates and refused otherwise, so nothing pre-created under
// these names is adopted.
func coreRecordingFrameReleaseMigration(dia dialect.Dialect, roles ...guardRoles) migrate.Migration {
	var revoke string
	if dia.Name() == store.EnginePostgres && len(roles) == 1 && guardMetadataTopologyOf(roles[0]) == guardTopologySplit {
		revoke = recordingFrameReleaseAppRevokeStmt(roles[0].App.bindable())
	}
	return migrate.Migration{
		Version: coreRecordingFrameReleaseVersion,
		Name:    coreRecordingFrameReleaseName,
		Phase:   migrate.Expand,
		Exec: func(ctx context.Context, tx *sql.Tx) error {
			return convergeRecordingFrameRelease(ctx, tx, dia, revoke)
		},
	}
}

// recordingFrameReleaseColumns is every column core v37 gives the release relation.
var recordingFrameReleaseColumns = []string{
	"tenant_id", "session_id", "seal_digest", "seal_seq", "frame_high_water", "frames", "actor", "reason", "released_at",
}

func convergeRecordingFrameRelease(ctx context.Context, tx *sql.Tx, dia dialect.Dialect, revoke string) error {
	stmts := dia.RecordingFrameReleaseStmts()
	relation, fn := stmts, ""
	if dia.Name() == store.EnginePostgres {
		// The frame guard function is the last statement; it converges on its own.
		relation, fn = stmts[:len(stmts)-1], stmts[len(stmts)-1]
		if fn != dialect.RecordingFrameGuardDDL {
			return fmt.Errorf("sqlstore: core v%d: the rendered statements do not end with the frame guard function", coreRecordingFrameReleaseVersion)
		}
	}
	columns, err := dia.TableColumns(ctx, tx, dialect.RecordingFrameReleaseTable)
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		for _, stmt := range relation {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
	} else if err := verifyRecordingFrameReleaseRelation(ctx, tx, dia, columns, relation); err != nil {
		return err
	}
	if dia.Name() != store.EnginePostgres {
		return nil
	}
	_, present, err := projectGuardFunction(ctx, tx, dialect.EngineSchema, dialect.RecordingFrameGuardFn)
	if err != nil {
		return err
	}
	if !present {
		if _, err := tx.ExecContext(ctx, fn); err != nil {
			return err
		}
	}
	if revoke != "" {
		if _, err := tx.ExecContext(ctx, revoke); err != nil {
			return err
		}
	}
	return verifyRecordingFrameGuardFunction(ctx, tx)
}

// verifyRecordingFrameReleaseRelation refuses an existing release relation that is not the
// one core v37 creates. On SQLite every object v37 creates keeps its CREATE text verbatim,
// so each must be there exactly. On PostgreSQL the relation must have exactly v37's columns
// and primary key, belong to the role running the migration (the owner), and carry its
// forced row-level security, its tenant policy and its append-only trigger.
func verifyRecordingFrameReleaseRelation(ctx context.Context, tx *sql.Tx, dia dialect.Dialect, columns map[string]bool, relation []string) error {
	refuse := func(why string) error {
		return fmt.Errorf("sqlstore: core v%d: the table %s exists and is not the release relation this build creates: %s. Nothing has been altered. "+
			"If another application created a table of that name, rename it (ALTER TABLE %s RENAME TO <another name>, as its owner) and start the server again. "+
			"If it is this server's release relation and was changed outside the server, restore the database from the DR bundle taken before the change "+
			"(docs/DR-RUNBOOK.md) and start the server again: its rows are the record of each recording purge and cannot be rebuilt",
			coreRecordingFrameReleaseVersion, dialect.RecordingFrameReleaseTable, why, dialect.RecordingFrameReleaseTable)
	}
	if len(columns) != len(recordingFrameReleaseColumns) {
		return refuse(fmt.Sprintf("it has %d columns, not %d", len(columns), len(recordingFrameReleaseColumns)))
	}
	for _, c := range recordingFrameReleaseColumns {
		if !columns[c] {
			return refuse("it has no column " + c)
		}
	}
	if dia.Name() != store.EnginePostgres {
		for _, stmt := range relation {
			var n int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM main.sqlite_master WHERE sql = ?", stmt).Scan(&n); err != nil {
				return err
			}
			if n != 1 {
				first, _, _ := strings.Cut(stmt, "\n")
				return refuse("its object «" + first + "» is absent or changed")
			}
		}
		return nil
	}
	var owned bool
	err := tx.QueryRowContext(ctx, `SELECT pg_catalog.pg_get_userbyid(c.relowner) = CURRENT_USER
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $2 AND c.relname = $1 AND c.relkind = 'r'`,
		dialect.RecordingFrameReleaseTable, dialect.EngineSchema).Scan(&owned)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return refuse("it is not an ordinary table")
	case err != nil:
		return err
	case !owned:
		return refuse("it does not belong to the role running the migration")
	}
	// As exact as SQLite's verbatim texts: the relation v37 creates is built here as a
	// reference in pg_temp, in a savepoint that is always rolled back, and the live relation
	// must project to the same catalog shape: columns with their types, constraints, indexes,
	// triggers with their state, policies with their roles and expressions, and RLS.
	want, err := calibrateRecordingFrameRelease(ctx, tx, relation)
	if err != nil {
		return fmt.Errorf("sqlstore: core v%d: %s reference calibration: %w", coreRecordingFrameReleaseVersion, dialect.RecordingFrameReleaseTable, err)
	}
	got, err := readRecordingFrameReleaseShape(ctx, tx, dialect.EngineSchema)
	if err != nil {
		return refuse(err.Error())
	}
	for i := range want {
		if want[i] != got[i] {
			return refuse(fmt.Sprintf("its %s differ from what this build creates", recordingFrameReleaseShapeParts[i]))
		}
	}
	return nil
}

// recordingFrameReleaseShapeParts names each projection readRecordingFrameReleaseShape returns.
var recordingFrameReleaseShapeParts = []string{"storage and row-level security", "columns", "constraints", "indexes", "triggers", "policies"}

var recordingFrameReleaseReferenceTarget = regexp.MustCompile(`\b(TABLE ONLY |TABLE |ON )` + dialect.RecordingFrameReleaseTable + `\b`)

// calibrateRecordingFrameRelease builds v37's relation in pg_temp from the same statements
// and returns its projection with the temporary schema read as the engine's.
func calibrateRecordingFrameRelease(ctx context.Context, tx *sql.Tx, relation []string) (out []string, err error) {
	var temporary bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_catalog.has_database_privilege(pg_catalog.current_database(), 'TEMP')`).Scan(&temporary); err != nil {
		return nil, err
	}
	if !temporary {
		return nil, errors.New("the reference needs the TEMP privilege on the database")
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT recording_frame_release_calibration"); err != nil {
		return nil, err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, rollbackErr := tx.ExecContext(cleanupCtx, "ROLLBACK TO SAVEPOINT recording_frame_release_calibration")
		_, releaseErr := tx.ExecContext(cleanupCtx, "RELEASE SAVEPOINT recording_frame_release_calibration")
		err = errors.Join(err, rollbackErr, releaseErr)
	}()
	for _, original := range relation {
		statement := original
		if strings.HasPrefix(statement, "CREATE TABLE "+dialect.RecordingFrameReleaseTable+" ") {
			statement = "CREATE TEMP TABLE pg_temp." + strings.TrimPrefix(statement, "CREATE TABLE ")
		} else {
			statement = recordingFrameReleaseReferenceTarget.ReplaceAllString(statement, "${1}pg_temp."+dialect.RecordingFrameReleaseTable)
		}
		if statement == original {
			return nil, fmt.Errorf("the reference statement does not target the pg_temp relation")
		}
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	var temporarySchema string
	if err := tx.QueryRowContext(ctx, `SELECT nspname FROM pg_catalog.pg_namespace WHERE oid = pg_catalog.pg_my_temp_schema()`).Scan(&temporarySchema); err != nil {
		return nil, err
	}
	out, err = readRecordingFrameReleaseShape(ctx, tx, temporarySchema)
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], temporarySchema+".", dialect.EngineSchema+".")
		out[i] = strings.ReplaceAll(out[i], "pg_temp.", dialect.EngineSchema+".")
	}
	return out, err
}

// readRecordingFrameReleaseShape projects the release relation in schema: storage and RLS,
// columns, constraints, indexes, triggers and policies, each as one canonical JSON text.
func readRecordingFrameReleaseShape(ctx context.Context, tx *sql.Tx, schema string) ([]string, error) {
	var oid int64
	var storage string
	if err := tx.QueryRowContext(ctx, `SELECT c.oid::pg_catalog.int8, pg_catalog.json_build_object(
  'kind', c.relkind, 'partition', c.relispartition, 'rls', c.relrowsecurity, 'force_rls', c.relforcerowsecurity,
  'options', COALESCE(c.reloptions::pg_catalog.text, ''),
  'rules', EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite w WHERE w.ev_class = c.oid),
  'inherits', EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid = c.oid OR i.inhparent = c.oid))::pg_catalog.text
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2`, schema, dialect.RecordingFrameReleaseTable).Scan(&oid, &storage); err != nil {
		return nil, fmt.Errorf("its relation cannot be read: %w", err)
	}
	out := []string{storage}
	for _, query := range []string{
		`SELECT COALESCE(pg_catalog.json_agg(x ORDER BY x.attnum)::pg_catalog.text, '[]') FROM (
 SELECT a.attnum, a.attname, pg_catalog.format_type(a.atttypid, a.atttypmod) AS typ,
 a.attnotnull, a.attisdropped, a.attidentity, a.attgenerated, COALESCE(pg_catalog.pg_get_expr(d.adbin, d.adrelid), '') AS default_expr,
 COALESCE(cn.nspname, '') AS collation_schema, COALESCE(co.collname, '') AS collation_name
 FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
 LEFT JOIN pg_catalog.pg_collation co ON co.oid = a.attcollation
 LEFT JOIN pg_catalog.pg_namespace cn ON cn.oid = co.collnamespace
 WHERE a.attrelid = $1::pg_catalog.oid AND a.attnum > 0) x`,
		`SELECT COALESCE(pg_catalog.json_agg(x ORDER BY x.key)::pg_catalog.text, '[]') FROM (
 SELECT CASE WHEN c.contype = 'n' THEN 'NOT NULL:' ||
 (SELECT pg_catalog.string_agg(a.attname::pg_catalog.text, ',' ORDER BY k.ord) FROM pg_catalog.unnest(c.conkey) WITH ORDINALITY k(attnum, ord)
 JOIN pg_catalog.pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum) ELSE c.conname::pg_catalog.text END AS key,
 c.contype, c.convalidated, c.condeferrable, c.condeferred, c.connoinherit, pg_catalog.pg_get_constraintdef(c.oid) AS definition
 FROM pg_catalog.pg_constraint c WHERE c.conrelid = $1::pg_catalog.oid) x`,
		`SELECT COALESCE(pg_catalog.json_agg(x ORDER BY x.name)::pg_catalog.text, '[]') FROM (
 SELECT c.relname AS name, i.indisvalid, i.indisready, i.indislive, i.indisprimary, i.indisunique,
 pg_catalog.pg_get_indexdef(i.indexrelid) AS definition
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid WHERE i.indrelid = $1::pg_catalog.oid) x`,
		`SELECT COALESCE(pg_catalog.json_agg(x ORDER BY x.name)::pg_catalog.text, '[]') FROM (
 SELECT t.tgname AS name, t.tgenabled, t.tgisinternal, pn.nspname AS function_schema, p.proname AS function_name,
 pg_catalog.pg_get_triggerdef(t.oid) AS definition
 FROM pg_catalog.pg_trigger t JOIN pg_catalog.pg_proc p ON p.oid = t.tgfoid
 JOIN pg_catalog.pg_namespace pn ON pn.oid = p.pronamespace WHERE t.tgrelid = $1::pg_catalog.oid) x`,
		`SELECT COALESCE(pg_catalog.json_agg(x ORDER BY x.name)::pg_catalog.text, '[]') FROM (
 SELECT p.polname AS name, p.polcmd, p.polpermissive,
 (SELECT pg_catalog.array_agg(CASE WHEN r = 0 THEN 'PUBLIC' ELSE pg_catalog.pg_get_userbyid(r)::pg_catalog.text END ORDER BY 1)
    FROM pg_catalog.unnest(p.polroles) r) AS roles,
 COALESCE(pg_catalog.pg_get_expr(p.polqual, p.polrelid), '') AS using_expr,
 COALESCE(pg_catalog.pg_get_expr(p.polwithcheck, p.polrelid), '') AS check_expr
 FROM pg_catalog.pg_policy p WHERE p.polrelid = $1::pg_catalog.oid) x`,
	} {
		var projection string
		if err := tx.QueryRowContext(ctx, query, oid).Scan(&projection); err != nil {
			return nil, err
		}
		out = append(out, projection)
	}
	return out, nil
}

// recordingFrameReleaseAppRevokeStmt takes every write on the release relation from the
// application role, guarded on the role existing as the append-only revoke is.
func recordingFrameReleaseAppRevokeStmt(app string) string {
	return "REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON public." + dialect.RecordingFrameReleaseTable + " FROM " + quoteIdent(app)
}

// verifyRecordingFrameGuardFunction refuses a frame guard function that is not the declared
// one, before anything binds a trigger to it.
func verifyRecordingFrameGuardFunction(ctx context.Context, q rowQuerier) error {
	got, present, err := projectGuardFunction(ctx, q, dialect.EngineSchema, dialect.RecordingFrameGuardFn)
	if err != nil {
		return err
	}
	if !present {
		return fmt.Errorf("sqlstore: core v%d: %s.%s() is absent", coreRecordingFrameReleaseVersion,
			dialect.EngineSchema, dialect.RecordingFrameGuardFn)
	}
	if diff := guardFunctionDiff(recordingFrameGuardDefinition().Function, got); len(diff) != 0 {
		return fmt.Errorf("sqlstore: core v%d: the function %s.%s() exists and is not the recording frame guard this build declares: %v. Nothing has been altered. "+
			"If another application created a function of that name, rename it (ALTER FUNCTION %s.%s() RENAME TO <another name>, as its owner) and start the server again. "+
			"If it is this server's frame guard and was changed outside the server, restore the database from the DR bundle taken before the change "+
			"(docs/DR-RUNBOOK.md) and start the server again",
			coreRecordingFrameReleaseVersion, dialect.EngineSchema, dialect.RecordingFrameGuardFn, diff, dialect.EngineSchema, dialect.RecordingFrameGuardFn)
	}
	return nil
}

// reconcileSQLiteRecordingFrameGuard moves the SQLite frame delete trigger to the
// released-delete rule once, through its own tracked migration: the descriptor's trigger
// must be exactly the one the descriptor DDL creates, it is dropped and recreated, and the
// stored text is verified, in the migration's one transaction with its tracking row. Once
// recorded, every boot verifies the stored text and refuses drift. A build without the
// recording relations (core alone) has nothing to move and records nothing.
func reconcileSQLiteRecordingFrameGuard(ctx context.Context, db dialect.Execer, dia dialect.Dialect) error {
	if dia.Name() != store.EngineSQLite {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	frameColumns, err := dia.TableColumns(ctx, tx, dialect.RecordingFrameTable)
	if err != nil {
		return err
	}
	if len(frameColumns) == 0 {
		return nil
	}
	recorded, err := recordingFrameGuardRecorded(ctx, tx, dia)
	if err != nil {
		return err
	}
	if !recorded {
		if err := migrate.ApplyTx(ctx, tx, dia, recordingFrameGuardTracker, []migrate.Migration{{
			Version: recordingFrameGuardVersion, Name: recordingFrameGuardName,
			Exec: func(ctx context.Context, tx *sql.Tx) error {
				if err := verifySQLiteFrameDeleteTrigger(ctx, tx, dialect.SQLiteRecordingFrameNoDeleteLegacy()); err != nil {
					return fmt.Errorf("sqlstore: the recording frame delete guard is not the one the descriptor creates: %w", err)
				}
				if _, err := tx.ExecContext(ctx, "DROP TRIGGER main."+dialect.RecordingFrameTable+"_no_delete"); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, dialect.SQLiteRecordingFrameNoDelete()); err != nil {
					return err
				}
				return verifySQLiteFrameDeleteTrigger(ctx, tx, dialect.SQLiteRecordingFrameNoDelete())
			},
		}}); err != nil {
			return err
		}
	}
	if err := verifySQLiteFrameDeleteTrigger(ctx, tx, dialect.SQLiteRecordingFrameNoDelete()); err != nil {
		return fmt.Errorf("sqlstore: the recording frame delete guard changed after its migration: %w", err)
	}
	return tx.Commit()
}

// recordingFrameGuardRecorded reports whether the tracker records the frame guard
// migration, refusing a record that is not the canonical one.
func recordingFrameGuardRecorded(ctx context.Context, tx *sql.Tx, dia dialect.Dialect) (bool, error) {
	columns, err := dia.TableColumns(ctx, tx, recordingFrameGuardTracker)
	if err != nil || len(columns) == 0 {
		return false, err
	}
	var name, phase string
	var reverted sql.NullString
	err = tx.QueryRowContext(ctx, dia.Rebind("SELECT name, phase, reverted_at FROM "+recordingFrameGuardTracker+" WHERE version = ?"),
		recordingFrameGuardVersion).Scan(&name, &phase, &reverted)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	case name != recordingFrameGuardName || phase != migrate.Expand.String() || reverted.Valid:
		return false, fmt.Errorf("sqlstore: the recording frame guard tracking record is not the canonical one")
	}
	return true, nil
}

func verifySQLiteFrameDeleteTrigger(ctx context.Context, tx *sql.Tx, want string) error {
	var actual string
	err := tx.QueryRowContext(ctx, "SELECT sql FROM main.sqlite_master WHERE type='trigger' AND name=? AND tbl_name=?",
		dialect.RecordingFrameTable+"_no_delete", dialect.RecordingFrameTable).Scan(&actual)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("the trigger %s_no_delete is absent", dialect.RecordingFrameTable)
	}
	if err != nil {
		return err
	}
	if actual != want {
		return fmt.Errorf("the trigger %s_no_delete reads %q", dialect.RecordingFrameTable, actual)
	}
	return nil
}

// reconcileRecordingPurgePostgres re-asserts, on every boot, the two halves of the purge's
// privilege posture that the creation DDL cannot keep: the application role holds no write
// on the release relation (a re-run of `db init` grants DML on every table), and the purge
// role, where `olivares db init` provisioned it, holds exactly the table privileges the
// release routine needs. It runs on the owner pool, which owns the tables and may grant on
// them; it never creates the role or the routine, which are the database owner's step.
func reconcileRecordingPurgePostgres(ctx context.Context, mdb dialect.Execer, dia dialect.Dialect, roles guardRoles) error {
	if dia.Name() != store.EnginePostgres {
		return nil
	}
	tx, err := mdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if guardMetadataTopologyOf(roles) == guardTopologySplit {
		if _, err := tx.ExecContext(ctx, recordingFrameReleaseAppRevokeStmt(roles.App.bindable())); err != nil {
			return fmt.Errorf("sqlstore: revoke the application role's writes on %s: %w", dialect.RecordingFrameReleaseTable, err)
		}
	}
	// The purge role is cluster-wide; it is granted in THIS database only where db init
	// handed it this database's release routine.
	var purge, frames, sessions bool
	if err := tx.QueryRowContext(ctx, `SELECT
  EXISTS (SELECT 1 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
           JOIN pg_catalog.pg_roles o ON o.oid = p.proowner
          WHERE n.nspname = 'public' AND p.proname = $2 AND o.rolname = $1),
  pg_catalog.to_regclass('public.`+dialect.RecordingFrameTable+`') IS NOT NULL,
  pg_catalog.to_regclass('public.`+dialect.RecordingSessionTable+`') IS NOT NULL`,
		dialect.RecordingPurgeRole, dialect.RecordingFrameReleaseFn).Scan(&purge, &frames, &sessions); err != nil {
		return err
	}
	if purge && frames && sessions {
		for _, stmt := range dialect.RecordingPurgeTableGrants() {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("sqlstore: grant the recording purge role: %w", err)
			}
		}
	}
	return tx.Commit()
}

// releaseRecordingFrames releases one sealed recording session's frames: it records the
// append-only release row (actor, reason, the seal digest, the frame high-water mark, the
// number of frames, a server time) and deletes the frames at or below the high-water mark,
// in one transaction bound to the tenant. It returns how many frames it deleted.
//
// The checks that decide are the database's: on PostgreSQL the release routine and the
// frame guard, on SQLite the frame trigger. The checks here name a refusal before the
// database is asked, and on PostgreSQL also refuse a deployment whose purge role, routine or
// fence is not the one this build declares.
func (s *sqlStore) releaseRecordingFrames(ctx context.Context, tenant model.TenantID, session model.ID, digest, actor, reason string) (int64, error) {
	if tenant.IsZero() {
		return 0, store.ErrNoTenant
	}
	var released int64
	err := s.Mutate(ctx, tenant, func(sc store.Scope) error {
		releaser, ok := sc.(store.RecordingFrameReleaser)
		if !ok {
			return fmt.Errorf("sqlstore: recording release: scope %T releases no frames", sc)
		}
		var err error
		released, err = releaser.ReleaseRecordingFrames(ctx, store.RecordingRelease{
			Session: session, SealDigest: digest, Actor: actor, ActorKind: model.ActorUser, Reason: reason,
		})
		return err
	})
	if err != nil {
		if errors.Is(err, errRecordingFramesAlreadyReleased) || isUniqueViolation(err) {
			return 0, errRecordingFramesAlreadyReleased
		}
		return 0, err
	}
	return released, nil
}

// RecordingSessionPurgeAction is the ledger action of a release: one entry per released
// recording, its payload hash the seal digest, so the ledger keeps what the frames proved.
const RecordingSessionPurgeAction = "recording.session.purge"

// ReleaseRecordingFrames is store.RecordingFrameReleaser on a tenant scope, in the scope's
// one transaction: the release is refused while a legal hold covers the recording (the
// disposition authority decides, as for a deletion of the session), the database releases
// the frames (the routine on PostgreSQL, the guarded delete on SQLite), and one ledger entry
// records it with the seal digest. A refusal at any step leaves nothing changed.
func (sc *tenantScope) ReleaseRecordingFrames(ctx context.Context, release store.RecordingRelease) (int64, error) {
	if sc.readOnly {
		return 0, store.ErrReadOnly
	}
	if err := validateRecordingRelease(release.Session, release.SealDigest, release.Actor, release.Reason); err != nil {
		return 0, err
	}
	if release.ActorKind != model.ActorUser && release.ActorKind != model.ActorSystem {
		return 0, fmt.Errorf("%w: the actor kind %q is neither %s nor %s", errRecordingReleaseRefused, release.ActorKind, model.ActorUser, model.ActorSystem)
	}
	s := sc.s
	if s.dia.Name() == store.EnginePostgres {
		if err := verifyRecordingPurgeAvailable(ctx, sc.tx); err != nil {
			return 0, err
		}
	}
	sessions, err := sc.Ext(dialect.RecordingSessionKind)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errRecordingReleaseRefused, err)
	}
	preflight, ok := sessions.(store.DispositionPreflight)
	if !ok {
		return 0, fmt.Errorf("sqlstore: recording release: the session repository %T judges no disposition", sessions)
	}
	if err := preflight.CheckDelete(ctx, release.Session); err != nil {
		return 0, err
	}
	var released int64
	if s.dia.Name() == store.EnginePostgres {
		released, err = releaseRecordingFramesPostgres(ctx, sc.tx, sc.tenant, release.Session, release.SealDigest, release.Actor, release.Reason)
	} else {
		released, err = releaseRecordingFramesSQLite(ctx, sc.tx, s.dia, sc.tenant, release.Session, release.SealDigest, release.Actor, release.Reason, s.clock.Now())
	}
	if err != nil {
		return 0, err
	}
	seal, err := hex.DecodeString(release.SealDigest)
	if err != nil {
		return 0, fmt.Errorf("%w: the seal digest is not hexadecimal", errRecordingReleaseRefused)
	}
	if _, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: release.Actor, ActorKind: release.ActorKind, Action: RecordingSessionPurgeAction,
		TargetKind: dialect.RecordingSessionKind, TargetID: release.Session, PayloadHash: seal,
		Meta: map[string]any{"reason": release.Reason, "frames": released},
	}); err != nil {
		return 0, err
	}
	return released, nil
}

// ReleasableRecordings is store.RecordingReleaseCandidates on a tenant scope: the sealed
// recordings sealed before the cutoff whose frames have no release row yet, in id order after
// `after`. It reads on the application role, which keeps SELECT on the release relation.
func (sc *tenantScope) ReleasableRecordings(ctx context.Context, sealedBefore model.Timestamp, after model.ID, limit int) ([]store.ReleasableRecording, error) {
	if limit < 1 || limit > store.MaxReleasableRecordings {
		return nil, fmt.Errorf("%w: the limit %d is not between 1 and %d", errRecordingReleaseRefused, limit, store.MaxReleasableRecordings)
	}
	query := `SELECT s.id, COALESCE(s.tip_hash, ''), s.sealed_at, COALESCE(s.subject_user, ''), COALESCE(s.cred, '')
  FROM ` + dialect.RecordingSessionTable + ` s
 WHERE s.tenant_id = ? AND s.status = 'sealed' AND s.seal_seq > 0
   AND s.sealed_at IS NOT NULL AND s.sealed_at < ? AND s.id > ?
   AND NOT EXISTS (SELECT 1 FROM ` + dialect.RecordingFrameReleaseTable + ` r
                    WHERE r.tenant_id = s.tenant_id AND r.session_id = s.id)
 ORDER BY s.id
 LIMIT ?`
	rows, err := sc.tx.QueryContext(ctx, sc.s.dia.Rebind(query), sc.tenant.String(), sealedBefore.String(), after.String(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ReleasableRecording
	for rows.Next() {
		var r store.ReleasableRecording
		var id string
		if err := rows.Scan(&id, &r.SealDigest, &r.SealedAt, &r.SubjectUser, &r.Cred); err != nil {
			return nil, err
		}
		r.Session = model.ID(id)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RecordingReleaseOf is store.RecordingReleaseReader on a tenant scope: the release row of
// one recording, read on the application role, which keeps SELECT on the release relation.
func (sc *tenantScope) RecordingReleaseOf(ctx context.Context, session model.ID) (store.RecordingReleaseRecord, bool, error) {
	var rec store.RecordingReleaseRecord
	if session.IsZero() {
		return rec, false, nil
	}
	err := sc.tx.QueryRowContext(ctx, sc.s.dia.Rebind(`SELECT seal_digest, frames, actor, reason, released_at
  FROM `+dialect.RecordingFrameReleaseTable+`
 WHERE tenant_id = ? AND session_id = ?`), sc.tenant.String(), session.String()).
		Scan(&rec.SealDigest, &rec.Frames, &rec.Actor, &rec.Reason, &rec.ReleasedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return store.RecordingReleaseRecord{}, false, nil
	}
	if err != nil {
		return store.RecordingReleaseRecord{}, false, err
	}
	return rec, true, nil
}

func validateRecordingRelease(session model.ID, digest, actor, reason string) error {
	switch {
	case session.IsZero() || len(session.String()) > 128:
		return fmt.Errorf("%w: the session id is not valid", errRecordingReleaseRefused)
	case !recordingSealDigestPattern.MatchString(digest):
		return fmt.Errorf("%w: the seal digest is not 64 lowercase hexadecimal digits", errRecordingReleaseRefused)
	case actor == "" || utf8.RuneCountInString(actor) > 256 || !utf8.ValidString(actor):
		return fmt.Errorf("%w: the actor is not valid", errRecordingReleaseRefused)
	case !slices.Contains(dialect.RecordingFrameReleaseReasons(), reason):
		return fmt.Errorf("%w: the reason %q is neither retention nor request", errRecordingReleaseRefused, reason)
	}
	return nil
}

// recordingPurgeAdminOnly is the one membership of the purge role admitted: ADMIN OPTION with
// neither INHERIT nor SET, held by a role the session's own role cannot reach. Such a row
// conveys no privilege by itself, but ADMIN lets its holder grant the role to itself and SET
// ROLE to it, so a holder the application role is (or reaches through any membership, an
// ADMIN-only or inert one included: MEMBER follows every edge on 16) is refused. PostgreSQL 16
// records exactly that row for the CREATEROLE role that created the purge role (managed
// PostgreSQL's db init); 15 has no such row and no such columns, which read as absent and
// therefore as a refused membership. "The session's own role" is the application role at boot and
// before every release (verifyRecordingPurgeAvailable), and the migrating owner before the first
// boot (verifyReservedRecordingPurge): neither may hold a way into the purge role.
const recordingPurgeAdminOnly = `m.admin_option
  AND NOT COALESCE((pg_catalog.to_jsonb(m)->>'inherit_option')::pg_catalog.bool, true)
  AND NOT COALESCE((pg_catalog.to_jsonb(m)->>'set_option')::pg_catalog.bool, true)
  AND NOT pg_catalog.pg_has_role(CURRENT_USER, m.member, 'MEMBER')`

// verifyRecordingPurgeAvailable refuses, by name, a PostgreSQL deployment the release
// routine cannot run in as this build declares it: no purge role, a purge role that can log
// in, holds an attribute or has members, no routine, a routine that is not the declared one,
// is not owned by the purge role, is executable by anyone but its owner and the application
// role (every grantee in the routine's ACL, PUBLIC included) or not by the application role,
// a purge role without the table privileges the routine needs, and the previous or a
// divergent guard fence. It runs on the application pool, so "the application role" is the
// session's own role.
func verifyRecordingPurgeAvailable(ctx context.Context, q rowQuerier) error {
	var (
		roleExists, roleClosed, routine, routineExact, configExact, singleRole bool
		owner, args, result                                                    string
		otherExec, appExec, privileges                                         bool
	)
	err := q.QueryRowContext(ctx, `WITH r AS (
  SELECT oid, rolcanlogin, rolsuper, rolbypassrls, rolcreaterole, rolcreatedb, rolreplication, rolinherit
    FROM pg_catalog.pg_roles WHERE rolname = $1
), all_f AS (
  SELECT p.oid, p.prosrc, p.prosecdef, p.provolatile, p.proowner, p.proconfig, p.proacl, l.lanname
    FROM pg_catalog.pg_proc p
    JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
    JOIN pg_catalog.pg_language l ON l.oid = p.prolang
   WHERE n.nspname = 'public' AND p.proname = $2
), f AS (
  SELECT * FROM all_f ORDER BY oid LIMIT 1
)
SELECT EXISTS (SELECT 1 FROM r),
       COALESCE((SELECT NOT rolcanlogin AND NOT rolsuper AND NOT rolbypassrls AND NOT rolcreaterole
                        AND NOT rolcreatedb AND NOT rolreplication AND NOT rolinherit
                        AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member = r.oid OR (m.roleid = r.oid AND NOT (`+recordingPurgeAdminOnly+`)))
                   FROM r), false),
       (SELECT count(*) FROM all_f) = 1,
       COALESCE((SELECT f.prosrc = $3 AND f.prosecdef AND f.provolatile = 'v' AND f.lanname = 'plpgsql' FROM f), false),
       COALESCE((SELECT pg_catalog.pg_get_userbyid(f.proowner) FROM f), ''),
       COALESCE((SELECT f.proconfig = ARRAY[$4]::pg_catalog.text[] FROM f), false),
       COALESCE((SELECT pg_catalog.pg_get_function_identity_arguments(f.oid) FROM f), ''),
       COALESCE((SELECT pg_catalog.pg_get_function_result(f.oid) FROM f), ''),
       COALESCE((SELECT EXISTS (
                  SELECT 1 FROM pg_catalog.aclexplode(COALESCE(f.proacl, pg_catalog.acldefault('f', f.proowner))) a
                   WHERE a.privilege_type = 'EXECUTE'
                     AND a.grantee <> f.proowner
                     AND a.grantee <> (SELECT u.oid FROM pg_catalog.pg_roles u WHERE u.rolname = CURRENT_USER))
                 FROM f), true),
       COALESCE((SELECT pg_catalog.has_function_privilege(f.oid, 'EXECUTE') FROM f), false),
       COALESCE((SELECT pg_catalog.has_table_privilege(r.oid, pg_catalog.to_regclass('public.recording_frame'), 'DELETE')
                    AND pg_catalog.has_table_privilege(r.oid, pg_catalog.to_regclass('public.recording_frame_release'), 'INSERT')
                    AND NOT pg_catalog.has_table_privilege(r.oid, pg_catalog.to_regclass('public.recording_frame'), 'UPDATE, TRUNCATE')
                    AND NOT pg_catalog.has_table_privilege(r.oid, pg_catalog.to_regclass('public.recording_frame_release'), 'UPDATE, DELETE, TRUNCATE')
                    AND NOT pg_catalog.has_table_privilege(r.oid, pg_catalog.to_regclass('public.recording_session'), 'INSERT, UPDATE, DELETE, TRUNCATE')
                    AND NOT pg_catalog.has_table_privilege(r.oid, pg_catalog.to_regclass('public.audit_events'), 'INSERT, UPDATE, DELETE, TRUNCATE')
                  FROM r), false),
       COALESCE((SELECT pg_catalog.pg_get_userbyid(c.relowner) = CURRENT_USER FROM pg_catalog.pg_class c
                  WHERE c.oid = pg_catalog.to_regclass('public.recording_frame')), false)`,
		dialect.RecordingPurgeRole, dialect.RecordingFrameReleaseFn, dialect.RecordingFrameReleaseBody, dialect.RecordingFrameReleaseConfig,
	).Scan(&roleExists, &roleClosed, &routine, &routineExact, &owner, &configExact, &args, &result, &otherExec, &appExec, &privileges, &singleRole)
	if err != nil {
		return fmt.Errorf("sqlstore: recording purge: read the purge role and its routine: %w", err)
	}
	switch {
	case singleRole:
		// The application role owns the tables: no role boundary keeps a release honest, and
		// no purge role is provisioned beside it. Named with the step db init names.
		return fmt.Errorf("%w: %s; %s", errRecordingPurgeRoleMissing, recordingPurgeSingleRole, recordingPurgeProvisionPath)
	case !roleExists || !routine:
		return fmt.Errorf("%w: the purge role or its release routine is absent (db init says which privilege it lacked); %s",
			errRecordingPurgeRoleMissing, recordingPurgeProvisionPath)
	case !roleClosed:
		return fmt.Errorf("%w (the purge role %s can log in, holds an attribute, is a member of a role, or has a member that can use its privileges)", errRecordingPurgeRoleMissing, dialect.RecordingPurgeRole)
	case !routineExact || !configExact || args != "p_tenant text, p_session text, p_digest text, p_actor text, p_reason text" || result != "bigint":
		return fmt.Errorf("%w (the routine %s is not the one this build declares)", errRecordingPurgeRoleMissing, dialect.RecordingFrameReleaseFn)
	case owner != dialect.RecordingPurgeRole:
		return fmt.Errorf("%w (the routine %s is owned by %q)", errRecordingPurgeRoleMissing, dialect.RecordingFrameReleaseFn, owner)
	case otherExec || !appExec:
		return fmt.Errorf("%w (the routine %s must be executable by the application role and by nobody else)", errRecordingPurgeRoleMissing, dialect.RecordingFrameReleaseFn)
	case !privileges:
		return fmt.Errorf("%w (the purge role %s does not hold exactly the table privileges the routine needs)", errRecordingPurgeRoleMissing, dialect.RecordingPurgeRole)
	}
	return verifyRecordingPurgeFence(ctx, q)
}

// verifyReservedRecordingPurge admits the release routine `olivares db init` installed
// before the first boot only when it is the routine this build declares, owned by a closed
// purge role and executable by nobody but its owner and at most one other role, never PUBLIC:
// db init grants EXECUTE to the application role it was given, whose name the boot learns
// later and checks exactly (verifyRecordingPurgeAvailable). The table privileges cannot
// exist yet: there are no tables.
func verifyReservedRecordingPurge(ctx context.Context, tx *sql.Tx, dia dialect.Dialect) error {
	if dia.Name() != store.EnginePostgres {
		return fmt.Errorf("sqlstore: fresh bootstrap admission: the %s family was found on engine %q, which has no roles",
			recordingPurgeFamily, dia.Name())
	}
	var exact bool
	err := tx.QueryRowContext(ctx, `SELECT
  (SELECT count(*) FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
    WHERE n.nspname = 'public' AND p.proname = $2) = 1
  AND EXISTS (
    SELECT 1
      FROM pg_catalog.pg_proc p
      JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
      JOIN pg_catalog.pg_language l ON l.oid = p.prolang
      JOIN pg_catalog.pg_roles o ON o.oid = p.proowner
     WHERE n.nspname = 'public' AND p.proname = $2
       AND p.prosrc = $3 AND p.prosecdef AND p.provolatile = 'v' AND l.lanname = 'plpgsql'
       AND p.proconfig = ARRAY[$4]::pg_catalog.text[]
       AND pg_catalog.pg_get_function_identity_arguments(p.oid) = 'p_tenant text, p_session text, p_digest text, p_actor text, p_reason text'
       AND pg_catalog.pg_get_function_result(p.oid) = 'bigint'
       AND o.rolname = $1 AND NOT o.rolcanlogin AND NOT o.rolsuper AND NOT o.rolbypassrls
       AND NOT o.rolcreaterole AND NOT o.rolcreatedb AND NOT o.rolreplication AND NOT o.rolinherit
       AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member = o.oid OR (m.roleid = o.oid AND NOT (`+recordingPurgeAdminOnly+`)))
       AND (SELECT pg_catalog.count(*) FROM pg_catalog.aclexplode(COALESCE(p.proacl, pg_catalog.acldefault('f', p.proowner))) a
             WHERE a.privilege_type = 'EXECUTE' AND a.grantee <> p.proowner) <= 1
       AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(p.proacl, pg_catalog.acldefault('f', p.proowner))) a
                        WHERE a.privilege_type = 'EXECUTE' AND a.grantee = 0))`,
		dialect.RecordingPurgeRole, dialect.RecordingFrameReleaseFn, dialect.RecordingFrameReleaseBody,
		dialect.RecordingFrameReleaseConfig).Scan(&exact)
	if err != nil {
		return fmt.Errorf("%w: the reserved %s family is present and could not be read: %v. Nothing has been created or altered",
			ErrGuardManifestNoEdge, recordingPurgeFamily, err)
	}
	if !exact {
		return fmt.Errorf("%w: the reserved %s family is present and is not the release routine this build declares, owned by the closed purge role %s. It is admitted before core v1 only because `olivares db init` installs it. Nothing has been created or altered",
			ErrGuardManifestNoEdge, recordingPurgeFamily, dialect.RecordingPurgeRole)
	}
	return nil
}

// verifyRecordingPurgeFence keeps the purge off while the previous guard fence is
// installed, whose end leg does not watch the recording frame guard, and while the fence
// handler is one this build does not declare. A deployment without the fence is not
// refused here: the fence is an operator's step, and its absence is reported at boot.
func verifyRecordingPurgeFence(ctx context.Context, q rowQuerier) error {
	handler, present, err := projectGuardFunction(ctx, q, dialect.EngineSchema, dialect.GuardEventFenceHandlerFn)
	if err != nil {
		return fmt.Errorf("sqlstore: recording purge: read the guard event fence: %w", err)
	}
	if !present {
		return nil
	}
	if len(guardFunctionDiff(canonicalGuardEventFenceHandler(), handler)) == 0 {
		return nil
	}
	if len(guardFunctionDiff(previousGuardEventFenceHandler(), handler)) == 0 {
		return errRecordingPurgeFenceStale
	}
	return errRecordingPurgeFenceDivergent
}

func releaseRecordingFramesPostgres(ctx context.Context, tx *sql.Tx, tenant model.TenantID, session model.ID, digest, actor, reason string) (int64, error) {
	// The session row is locked for the release by the caller's transaction, as the
	// application role, which may update it: the purge role, which holds no UPDATE, cannot
	// take a row lock, and the routine serializes concurrent releases on the release
	// relation's primary key instead.
	var one int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM public."+dialect.RecordingSessionTable+" WHERE tenant_id = $1 AND id = $2 FOR UPDATE",
		tenant.String(), session.String()).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: no such recording session", errRecordingReleaseRefused)
	}
	if err != nil {
		return 0, err
	}
	var released int64
	err = tx.QueryRowContext(ctx, "SELECT public."+dialect.RecordingFrameReleaseFn+"($1, $2, $3, $4, $5)",
		tenant.String(), session.String(), digest, actor, reason).Scan(&released)
	if err != nil {
		switch sqlStateOf(err) {
		case "23505":
			return 0, errRecordingFramesAlreadyReleased
		case "22023", "42501", "55000", "P0002":
			return 0, fmt.Errorf("%w: %w", errRecordingReleaseRefused, err)
		}
		return 0, err
	}
	return released, nil
}

func releaseRecordingFramesSQLite(ctx context.Context, tx *sql.Tx, dia dialect.Dialect, tenant model.TenantID, session model.ID, digest, actor, reason string, now model.Timestamp) (int64, error) {
	var status, tip string
	var seal int64
	err := tx.QueryRowContext(ctx, dia.Rebind("SELECT status, tip_hash, seal_seq FROM "+dialect.RecordingSessionTable+" WHERE tenant_id = ? AND id = ?"),
		tenant.String(), session.String()).Scan(&status, &tip, &seal)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, fmt.Errorf("%w: no such recording session", errRecordingReleaseRefused)
	case err != nil:
		return 0, err
	case status != "sealed":
		return 0, fmt.Errorf("%w: the recording session is not sealed", errRecordingReleaseRefused)
	case tip != digest:
		return 0, fmt.Errorf("%w: the digest is not the sealed chain tip of the session", errRecordingReleaseRefused)
	case seal <= 0:
		return 0, fmt.Errorf("%w: the session records no seal sequence", errRecordingReleaseRefused)
	}
	tipRaw, err := hex.DecodeString(digest)
	if err != nil {
		return 0, fmt.Errorf("%w: the seal digest is not hexadecimal", errRecordingReleaseRefused)
	}
	var sealed int
	err = tx.QueryRowContext(ctx, dia.Rebind("SELECT 1 FROM "+auditTable+
		" WHERE tenant_id = ? AND seq = ? AND action = ? AND target_kind = ? AND target_id = ? AND payload_hash = ?"),
		tenant.String(), seal, dialect.RecordingSessionSealAction, dialect.RecordingSessionKind, session.String(), tipRaw).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: the seal event is not in the audit ledger at the session's seal sequence", errRecordingReleaseRefused)
	}
	if err != nil {
		return 0, err
	}
	var high, frames int64
	if err := tx.QueryRowContext(ctx, dia.Rebind("SELECT COALESCE(MAX(idx), 0), COUNT(*) FROM "+dialect.RecordingFrameTable+
		" WHERE tenant_id = ? AND session_id = ?"), tenant.String(), session.String()).Scan(&high, &frames); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, dia.Rebind("INSERT INTO "+dialect.RecordingFrameReleaseTable+
		" (tenant_id, session_id, seal_digest, seal_seq, frame_high_water, frames, actor, reason, released_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"),
		tenant.String(), session.String(), digest, seal, high, frames, actor, reason, now.String()); err != nil {
		if isUniqueViolation(err) {
			return 0, errRecordingFramesAlreadyReleased
		}
		return 0, err
	}
	res, err := tx.ExecContext(ctx, dia.Rebind("DELETE FROM "+dialect.RecordingFrameTable+
		" WHERE tenant_id = ? AND session_id = ? AND idx <= ?"), tenant.String(), session.String(), high)
	if err != nil {
		return 0, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if deleted != frames {
		return 0, fmt.Errorf("%w: the frames changed while they were released", errRecordingReleaseRefused)
	}
	return deleted, nil
}
