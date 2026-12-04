// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import "fmt"

// recordingframerelease.go renders the database half of the recording retention purge
// (EDITIONS.md row O3, retention of the record): the append-only RELEASE relation, the
// recording frame's own guard, and on PostgreSQL the one routine that may write a release.
//
// THE RULE, on both engines. A recorded frame is never updated. It may be deleted only when
// an append-only release row names its sealed session with that session's sealed chain tip,
// in the same tenant, and only up to the frame high-water mark the release recorded: the
// largest frame index that existed when the release was made. A frame inserted after the
// release is not covered by it, and a session is released at most once (the primary key).
//
// The release row is the audit record of the purge and is itself append-only. On
// PostgreSQL the application role cannot insert it: only the release routine, owned by the
// NOLOGIN purge role that `olivares db init` provisions, writes it and deletes the frames,
// and the application role may only EXECUTE that routine.
//
// The frame table belongs to a module; core names it here, as the guard editions already do
// for module evidence relations (sqlstore/guardeditiongraph.go), and never imports the module.

const (
	// RecordingFrameTable and RecordingSessionTable are modules/schema/recording's
	// physical tables.
	RecordingFrameTable   = "recording_frame"
	RecordingSessionTable = "recording_session"
	// RecordingFrameReleaseTable is the core-owned append-only release relation.
	RecordingFrameReleaseTable = "recording_frame_release"
	// RecordingFrameGuardFn is the recording frame's own guard function (PostgreSQL).
	RecordingFrameGuardFn = "olivares_recording_frame_guard"
	// RecordingFrameReleaseFn is the release routine (PostgreSQL).
	RecordingFrameReleaseFn = "olivares_release_recording_frames"
	// RecordingFrameReleaseArgs is the routine's argument type list, schema-qualified, as
	// every statement that names the routine spells it: tenant, session, seal digest, actor,
	// reason. The catalog renders it unqualified (pg_get_function_identity_arguments).
	RecordingFrameReleaseArgs = "pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text"
	// RecordingPurgeRole is the NOLOGIN role that owns the release routine (PostgreSQL).
	RecordingPurgeRole = "olivares_recording_purge"
	// RecordingSessionSealAction is the ledger action the recorder appends when it seals
	// a session; its payload hash is the session's final chain tip.
	RecordingSessionSealAction = "recording.session.seal"
	// RecordingSessionKind is the ledger target kind of a recording session.
	RecordingSessionKind = "recording.session"
)

// RecordingFrameReleaseReasons is the closed vocabulary of the release reason: the
// retention policy's purge, or a person's request.
func RecordingFrameReleaseReasons() []string { return []string{"retention", "request"} }

// AppendOnlyGuardFunction names the trigger function the append-only guard of table calls.
// Every append-only relation calls the shared block-mutation function except the recording
// frame, whose guard admits a released delete.
func AppendOnlyGuardFunction(table string) string {
	if table == RecordingFrameTable {
		return RecordingFrameGuardFn
	}
	return blockMutationFn
}

// RecordingFrameGuardBody is the EXACT prosrc of the recording frame guard, leading and
// trailing newline included, because the guard manifest compares it byte for byte.
//
// Every relation is schema-qualified and every operator is OPERATOR(pg_catalog.…): the
// function runs with the caller's search_path, and the guard manifest records only whether
// proconfig is NULL, not its value, so a pinned search_path could not be verified. A trigger
// function needs no SET clause when nothing in its body resolves through the path.
const RecordingFrameGuardBody = `
BEGIN
  IF TG_OP OPERATOR(pg_catalog.=) 'DELETE' AND EXISTS (
    SELECT 1
      FROM public.recording_frame_release r
      JOIN public.recording_session s
        ON s.tenant_id OPERATOR(pg_catalog.=) r.tenant_id
       AND s.id OPERATOR(pg_catalog.=) r.session_id
     WHERE r.tenant_id OPERATOR(pg_catalog.=) OLD.tenant_id
       AND r.session_id OPERATOR(pg_catalog.=) OLD.session_id
       AND s.status OPERATOR(pg_catalog.=) 'sealed'
       AND r.seal_digest OPERATOR(pg_catalog.=) s.tip_hash
       AND OLD.idx OPERATOR(pg_catalog.<=) r.frame_high_water
  ) THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'table is append-only';
END;
`

// RecordingFrameGuardDDL creates the guard function. CREATE, never CREATE OR REPLACE: core
// v37 runs once, and a function of that name it did not create is refused rather than
// adopted.
const RecordingFrameGuardDDL = `CREATE FUNCTION public.` + RecordingFrameGuardFn + `() RETURNS trigger AS $olivares_frame_guard$` +
	RecordingFrameGuardBody + `$olivares_frame_guard$ LANGUAGE plpgsql`

// RecordingFrameReleaseBody is the EXACT prosrc of the release routine.
//
// It runs as the purge role (SECURITY DEFINER) under row-level security, so it sees only
// the tenant the caller's transaction is bound to, and it refuses any other tenant by name.
// It validates every argument, requires the session sealed with that chain tip, requires the
// seal event the recorder appended to the ledger at the session's seal sequence with that
// tip as its payload hash, records the release with the frame high-water mark (the largest
// frame index at this moment), deletes the frames at or below it, and returns how many.
// search_path is pinned to pg_catalog and then pg_temp, LAST: PostgreSQL searches the
// session's temporary schema FIRST for relation and type names unless search_path names it,
// so a caller that planted pg_temp.text (a domain whose CHECK calls its own function) would
// otherwise have that function run as the purge role. Every type, relation and operator is
// qualified as well, so nothing in the body resolves through the path at all.
const RecordingFrameReleaseBody = `
DECLARE
  bound pg_catalog.text := pg_catalog.current_setting('app.tenant_id', true);
  v_status pg_catalog.text;
  v_tip pg_catalog.text;
  v_seal pg_catalog.int8;
  v_high pg_catalog.int8;
  v_frames pg_catalog.int8;
  v_deleted pg_catalog.int8;
BEGIN
  IF p_tenant IS NULL OR bound IS NULL OR p_tenant OPERATOR(pg_catalog.=) ''
     OR p_tenant OPERATOR(pg_catalog.<>) bound THEN
    RAISE EXCEPTION 'olivares: recording release: the tenant is not the tenant this transaction is bound to'
      USING ERRCODE = '42501';
  END IF;
  IF p_session IS NULL OR pg_catalog.octet_length(p_session) OPERATOR(pg_catalog.<) 1
     OR pg_catalog.octet_length(p_session) OPERATOR(pg_catalog.>) 128 THEN
    RAISE EXCEPTION 'olivares: recording release: the session id is not valid' USING ERRCODE = '22023';
  END IF;
  IF p_digest IS NULL OR NOT (p_digest OPERATOR(pg_catalog.~) '^[0-9a-f]{64}$') THEN
    RAISE EXCEPTION 'olivares: recording release: the seal digest is not 64 lowercase hexadecimal digits'
      USING ERRCODE = '22023';
  END IF;
  IF p_actor IS NULL OR pg_catalog.char_length(p_actor) OPERATOR(pg_catalog.<) 1
     OR pg_catalog.char_length(p_actor) OPERATOR(pg_catalog.>) 256 THEN
    RAISE EXCEPTION 'olivares: recording release: the actor is not valid' USING ERRCODE = '22023';
  END IF;
  IF p_reason IS NULL OR (p_reason OPERATOR(pg_catalog.<>) 'retention'
     AND p_reason OPERATOR(pg_catalog.<>) 'request') THEN
    RAISE EXCEPTION 'olivares: recording release: the reason is neither retention nor request'
      USING ERRCODE = '22023';
  END IF;
  SELECT s.status, s.tip_hash, s.seal_seq INTO v_status, v_tip, v_seal
    FROM public.recording_session s
   WHERE s.tenant_id OPERATOR(pg_catalog.=) p_tenant
     AND s.id OPERATOR(pg_catalog.=) p_session;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'olivares: recording release: no such recording session' USING ERRCODE = 'P0002';
  END IF;
  IF v_status IS NULL OR v_status OPERATOR(pg_catalog.<>) 'sealed' THEN
    RAISE EXCEPTION 'olivares: recording release: the recording session is not sealed' USING ERRCODE = '55000';
  END IF;
  IF v_tip IS NULL OR v_tip OPERATOR(pg_catalog.<>) p_digest THEN
    RAISE EXCEPTION 'olivares: recording release: the digest is not the sealed chain tip of the session'
      USING ERRCODE = '55000';
  END IF;
  IF v_seal IS NULL OR v_seal OPERATOR(pg_catalog.<=) 0 OR NOT EXISTS (
    SELECT 1
      FROM public.audit_events a
     WHERE a.tenant_id OPERATOR(pg_catalog.=) p_tenant
       AND a.seq OPERATOR(pg_catalog.=) v_seal
       AND a.action OPERATOR(pg_catalog.=) 'recording.session.seal'
       AND a.target_kind OPERATOR(pg_catalog.=) 'recording.session'
       AND a.target_id OPERATOR(pg_catalog.=) p_session
       AND a.payload_hash OPERATOR(pg_catalog.=) pg_catalog.decode(p_digest, 'hex')
  ) THEN
    RAISE EXCEPTION 'olivares: recording release: the seal event is not in the audit ledger at the session''s seal sequence'
      USING ERRCODE = '55000';
  END IF;
  SELECT COALESCE(pg_catalog.max(f.idx), 0), pg_catalog.count(*) INTO v_high, v_frames
    FROM public.recording_frame f
   WHERE f.tenant_id OPERATOR(pg_catalog.=) p_tenant
     AND f.session_id OPERATOR(pg_catalog.=) p_session;
  INSERT INTO public.recording_frame_release
    (tenant_id, session_id, seal_digest, seal_seq, frame_high_water, frames, actor, reason, released_at)
  VALUES (p_tenant, p_session, p_digest, v_seal, v_high, v_frames, p_actor, p_reason,
          pg_catalog.to_char(pg_catalog.timezone('UTC', pg_catalog.statement_timestamp()),
                             'YYYY-MM-DD"T"HH24:MI:SS.US"000Z"'));
  DELETE FROM public.recording_frame f
   WHERE f.tenant_id OPERATOR(pg_catalog.=) p_tenant
     AND f.session_id OPERATOR(pg_catalog.=) p_session
     AND f.idx OPERATOR(pg_catalog.<=) v_high;
  GET DIAGNOSTICS v_deleted = ROW_COUNT;
  IF v_deleted OPERATOR(pg_catalog.<>) v_frames THEN
    RAISE EXCEPTION 'olivares: recording release: the frames changed while they were released'
      USING ERRCODE = '40001';
  END IF;
  RETURN v_deleted;
END;
`

// RecordingFrameReleaseConfig is the routine's exact proconfig: its only element.
const RecordingFrameReleaseConfig = "search_path=pg_catalog, pg_temp"

// RecordingFrameReleaseDDL renders the release routine. Only `olivares db init`, running
// as the maintenance role, applies it: it then hands the routine to the purge role, which
// nobody can log in as or become.
func RecordingFrameReleaseDDL(replace bool) string {
	verb := "CREATE FUNCTION"
	if replace {
		verb = "CREATE OR REPLACE FUNCTION"
	}
	return verb + ` public.` + RecordingFrameReleaseFn +
		`(p_tenant pg_catalog.text, p_session pg_catalog.text, p_digest pg_catalog.text, p_actor pg_catalog.text, p_reason pg_catalog.text)
RETURNS pg_catalog.int8 LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $olivares_frame_release$` + RecordingFrameReleaseBody + `$olivares_frame_release$`
}

// RecordingPurgeRoleDDL creates the purge role: it cannot log in, inherits nothing and
// holds no attribute.
const RecordingPurgeRoleDDL = "CREATE ROLE " + RecordingPurgeRole +
	" NOLOGIN NOINHERIT NOSUPERUSER NOBYPASSRLS NOCREATEROLE NOCREATEDB NOREPLICATION"

// RecordingPurgeRoleConvergeDDL converges an existing purge role to the same posture.
const RecordingPurgeRoleConvergeDDL = "ALTER ROLE " + RecordingPurgeRole +
	" NOLOGIN NOINHERIT NOSUPERUSER NOBYPASSRLS NOCREATEROLE NOCREATEDB NOREPLICATION"

// RecordingPurgeRoutineStmts hands the release routine to the purge role and lets only the
// application role run it.
func RecordingPurgeRoutineStmts(appRole string) []string {
	sig := "public." + RecordingFrameReleaseFn + "(" + RecordingFrameReleaseArgs + ")"
	return []string{
		"GRANT USAGE ON SCHEMA " + EngineSchema + " TO " + RecordingPurgeRole,
		"ALTER FUNCTION " + sig + " OWNER TO " + RecordingPurgeRole,
		"REVOKE ALL ON FUNCTION " + sig + " FROM PUBLIC",
		"GRANT EXECUTE ON FUNCTION " + sig + " TO " + quoteRoleIdent(appRole),
	}
}

// RecordingPurgeTableGrants is every table privilege the purge role holds, and nothing
// else: DELETE on the frames and the columns its WHERE reads, INSERT and SELECT on the
// release relation (the frame guard reads it as the purge role), and SELECT on the
// session and ledger columns the routine checks.
func RecordingPurgeTableGrants() []string {
	return []string{
		"GRANT SELECT (tenant_id, session_id, idx), DELETE ON public." + RecordingFrameTable + " TO " + RecordingPurgeRole,
		"GRANT SELECT, INSERT ON public." + RecordingFrameReleaseTable + " TO " + RecordingPurgeRole,
		"GRANT SELECT (tenant_id, id, status, tip_hash, seal_seq) ON public." + RecordingSessionTable + " TO " + RecordingPurgeRole,
		"GRANT SELECT (tenant_id, seq, action, target_kind, target_id, payload_hash) ON public." + pgAuditEventsTable + " TO " + RecordingPurgeRole,
	}
}

// quoteRoleIdent double-quotes a role name for a statement that takes an identifier.
func quoteRoleIdent(name string) string {
	out := make([]byte, 0, len(name)+2)
	out = append(out, '"')
	for i := 0; i < len(name); i++ {
		if name[i] == '"' {
			out = append(out, '"')
		}
		out = append(out, name[i])
	}
	return string(append(out, '"'))
}

// RecordingFrameReleaseStmts renders core v37 for PostgreSQL: the release relation, its
// tenant guard, its append-only guard in ALWAYS, and the recording frame guard function.
// Role-free: the application role's revoke is appended by the migration constructor that
// knows the resolved roles.
func (postgresDialect) RecordingFrameReleaseStmts() []string {
	t := RecordingFrameReleaseTable
	stmts := []string{
		`CREATE TABLE ` + t + ` (
  tenant_id TEXT NOT NULL,
  session_id TEXT NOT NULL CHECK (pg_catalog.octet_length(session_id) BETWEEN 1 AND 128),
  seal_digest TEXT NOT NULL CHECK (seal_digest ~ '^[0-9a-f]{64}$'),
  seal_seq BIGINT NOT NULL CHECK (seal_seq > 0),
  frame_high_water BIGINT NOT NULL CHECK (frame_high_water >= 0),
  frames BIGINT NOT NULL CHECK (frames >= 0),
  actor TEXT NOT NULL CHECK (pg_catalog.char_length(actor) BETWEEN 1 AND 256),
  reason TEXT NOT NULL CHECK (reason IN ('retention', 'request')),
  released_at TEXT NOT NULL,
  PRIMARY KEY (tenant_id, session_id)
)`,
	}
	stmts = append(stmts, pgTenantGuard(t)...)
	stmts = append(stmts,
		fmt.Sprintf("CREATE TRIGGER %s_immutable BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION %s()", t, t, blockMutationFn),
		fmt.Sprintf("ALTER TABLE ONLY %s ENABLE ALWAYS TRIGGER %s_immutable", t, t),
		RecordingFrameGuardDDL,
	)
	return stmts
}

// RecordingFrameReleaseStmts renders core v37 for SQLite: the release relation, its tenant
// tripwire and its append-only pair. The frame trigger is replaced by its own tracked
// migration once the module relation exists (sqlstore/recordingframerelease.go).
func (sqliteDialect) RecordingFrameReleaseStmts() []string {
	t := RecordingFrameReleaseTable
	stmts := []string{
		`CREATE TABLE ` + t + ` (
  tenant_id TEXT NOT NULL,
  session_id TEXT NOT NULL CHECK (length(CAST(session_id AS BLOB)) BETWEEN 1 AND 128),
  seal_digest TEXT NOT NULL CHECK (length(seal_digest) = 64 AND seal_digest NOT GLOB '*[^0-9a-f]*'),
  seal_seq INTEGER NOT NULL CHECK (seal_seq > 0),
  frame_high_water INTEGER NOT NULL CHECK (frame_high_water >= 0),
  frames INTEGER NOT NULL CHECK (frames >= 0),
  actor TEXT NOT NULL CHECK (length(actor) BETWEEN 1 AND 256),
  reason TEXT NOT NULL CHECK (reason IN ('retention', 'request')),
  released_at TEXT NOT NULL,
  PRIMARY KEY (tenant_id, session_id)
)`,
	}
	stmts = append(stmts, sqliteScopeTriggers(t, true)...)
	return append(stmts, sqliteAppendOnlyTriggers(t)...)
}

// SQLiteRecordingFrameNoDeleteLegacy is the recording frame's delete trigger as the
// descriptor DDL creates it: every delete refused.
func SQLiteRecordingFrameNoDeleteLegacy() string {
	return sqliteAppendOnlyTriggers(RecordingFrameTable)[1]
}

// SQLiteRecordingFrameNoDelete is the released-delete rule on SQLite. It refuses a delete
// unless a release row names the frame's sealed session with its sealed chain tip, in the
// same tenant, and the frame's index is at or below the release's high-water mark; and it
// refuses a delete of another tenant's frame while a tenant scope is pinned, which the
// append-only pair has no scope trigger for. The UPDATE trigger stays as it is.
func SQLiteRecordingFrameNoDelete() string {
	t := RecordingFrameTable
	return fmt.Sprintf(`CREATE TRIGGER %s_no_delete BEFORE DELETE ON %s
BEGIN
  SELECT RAISE(ABORT,'%s is append-only')
  WHERE NOT EXISTS (
    SELECT 1
      FROM %s r
      JOIN %s s ON s.tenant_id = r.tenant_id AND s.id = r.session_id
     WHERE r.tenant_id = OLD.tenant_id
       AND r.session_id = OLD.session_id
       AND s.status = 'sealed'
       AND r.seal_digest = s.tip_hash
       AND OLD.idx <= r.frame_high_water
  );
  SELECT RAISE(ABORT,'tenant scope violation')
  WHERE EXISTS(SELECT 1 FROM %s) AND OLD.tenant_id <> (SELECT tenant_id FROM %s LIMIT 1);
END`, t, t, t, RecordingFrameReleaseTable, RecordingSessionTable, ScopeTenantTable, ScopeTenantTable)
}
