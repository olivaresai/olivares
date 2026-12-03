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
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// recordingframerelease_test.go measures the recording frame release on SQLite and holds
// the fixture both engines share. The recording relations are declared here under their
// physical names with the columns the guard and the release read: core never imports the
// module, and the guard edition plane knows the relations by name.

var recordingSessionFixture = model.EntityDescriptor{
	Kind:  "recording.session",
	Table: dialect.RecordingSessionTable,
	Fields: []model.FieldSpec{
		{Name: "status", Kind: model.KindText, Indexed: true},
		{Name: "tip_hash", Kind: model.KindText},
		{Name: "seal_seq", Kind: model.KindInt},
		{Name: "written", Kind: model.KindInt},
	},
}

var recordingFrameFixture = model.EntityDescriptor{
	Kind:       "recording.frame",
	Table:      dialect.RecordingFrameTable,
	AppendOnly: true,
	Fields: []model.FieldSpec{
		{Name: "session_id", Kind: model.KindUUID, Indexed: true},
		{Name: "idx", Kind: model.KindInt},
		{Name: "hash", Kind: model.KindText},
	},
	Indexes: []model.IndexSpec{{
		Name:    "recording_frame_idx_uniq",
		Columns: []string{model.ColTenantID, "session_id", "idx"},
		Unique:  true,
	}},
}

func registerRecordingReleaseFixture(reg store.ExtensionRegistry) error {
	if err := registerWidget(reg); err != nil {
		return err
	}
	for _, d := range []model.EntityDescriptor{recordingSessionFixture, recordingFrameFixture} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}

// recordingFixtureSession is one recorded session the fixture sealed the way the recorder
// does: frames 1..n, then the seal event in the ledger with the chain tip as its payload
// hash, then the session row sealed with that tip and the event's sequence.
type recordingFixtureSession struct {
	tenant model.TenantID
	id     model.ID
	tip    string
	frames int
}

func sealRecordingFixture(t *testing.T, st store.Store, tenant model.TenantID, frames int) recordingFixtureSession {
	t.Helper()
	ctx := context.Background()
	out := recordingFixtureSession{tenant: tenant, frames: frames}
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		sessions, err := sc.Ext(recordingSessionFixture.Kind)
		if err != nil {
			return err
		}
		rec, err := sessions.Create(ctx, model.Record{"status": "active", "tip_hash": "", "seal_seq": int64(0), "written": int64(0)})
		if err != nil {
			return err
		}
		out.id = model.ID(rec.String(model.ColID))
		repo, err := sc.Ext(recordingFrameFixture.Kind)
		if err != nil {
			return err
		}
		for i := 1; i <= frames; i++ {
			if _, err := repo.Create(ctx, model.Record{"session_id": out.id.String(), "idx": int64(i), "hash": fmt.Sprintf("%064x", i)}); err != nil {
				return err
			}
		}
		out.tip = fmt.Sprintf("%063x%x", frames, 0xa)
		raw, err := hex.DecodeString(out.tip)
		if err != nil {
			return err
		}
		ev, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: dialect.RecordingSessionSealAction, TargetKind: model.Kind(dialect.RecordingSessionKind), TargetID: out.id,
			Meta: map[string]any{"reason": "closed", "written": int64(frames)}, PayloadHash: raw,
		})
		if err != nil {
			return err
		}
		if ev.Seq <= 0 {
			return fmt.Errorf("the seal event has no ledger sequence")
		}
		rec["status"], rec["tip_hash"], rec["seal_seq"], rec["written"] = "sealed", out.tip, ev.Seq, int64(frames)
		_, err = sessions.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("seal a recording fixture: %v", err)
	}
	return out
}

// recordingRawExec runs one statement on the store's own connection in a transaction bound
// to tenant, the way the store binds a tenant, and returns its error.
func recordingRawExec(t *testing.T, st *sqlStore, tenant model.TenantID, stmt string, args ...any) error {
	t.Helper()
	ctx := context.Background()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	if err := st.dia.BindTenant(ctx, tx, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, st.dia.Rebind(stmt), args...); err != nil {
		return err
	}
	return tx.Commit()
}

func recordingCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func openRecordingReleaseSQLite(t *testing.T) (*sqlStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recording.db")
	st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: path}, registerRecordingReleaseFixture)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.(*sqlStore), path
}

func TestRecordingFrameReleaseSQLite(t *testing.T) {
	ctx := context.Background()
	st, _ := openRecordingReleaseSQLite(t)
	alpha := provisionTenant(t, st, "rec-alpha")
	bravo := provisionTenant(t, st, "rec-bravo")
	a := sealRecordingFixture(t, st, alpha, 3)
	b := sealRecordingFixture(t, st, bravo, 2)
	frames := func(s recordingFixtureSession) int {
		return recordingCount(t, st.db, "SELECT COUNT(*) FROM recording_frame WHERE tenant_id = ? AND session_id = ?", s.tenant.String(), s.id.String())
	}
	releases := func() int { return recordingCount(t, st.db, "SELECT COUNT(*) FROM recording_frame_release") }

	t.Run("a delete without a release is refused", func(t *testing.T) {
		err := recordingRawExec(t, st, alpha, "DELETE FROM recording_frame WHERE session_id = ?", a.id.String())
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Fatalf("delete without a release = %v", err)
		}
		if frames(a) != 3 {
			t.Fatalf("frames changed: %d", frames(a))
		}
	})
	t.Run("an update is refused", func(t *testing.T) {
		if err := recordingRawExec(t, st, alpha, "UPDATE recording_frame SET hash = 'x' WHERE session_id = ?", a.id.String()); err == nil {
			t.Fatal("update accepted")
		}
	})
	t.Run("a wrong digest is refused and writes no release", func(t *testing.T) {
		wrong := strings.Repeat("0", 64)
		if _, err := st.releaseRecordingFrames(ctx, alpha, a.id, wrong, "user:auditor", "retention"); !errors.Is(err, errRecordingReleaseRefused) {
			t.Fatalf("wrong digest = %v", err)
		}
		if releases() != 0 || frames(a) != 3 {
			t.Fatalf("a refused release wrote %d rows or deleted frames (%d left)", releases(), frames(a))
		}
	})
	t.Run("malformed arguments are refused", func(t *testing.T) {
		for _, tc := range []struct{ digest, actor, reason string }{
			{"XYZ", "user:auditor", "retention"},
			{a.tip, "", "retention"},
			{a.tip, "user:auditor", "cleanup"},
		} {
			if _, err := st.releaseRecordingFrames(ctx, alpha, a.id, tc.digest, tc.actor, tc.reason); !errors.Is(err, errRecordingReleaseRefused) {
				t.Fatalf("%+v = %v", tc, err)
			}
		}
	})
	t.Run("a cross-tenant release is refused", func(t *testing.T) {
		if _, err := st.releaseRecordingFrames(ctx, bravo, a.id, a.tip, "user:auditor", "retention"); !errors.Is(err, errRecordingReleaseRefused) {
			t.Fatalf("bravo releasing alpha's session = %v", err)
		}
		if releases() != 0 || frames(a) != 3 {
			t.Fatal("a cross-tenant release changed something")
		}
	})
	t.Run("the release frees the frames and stays", func(t *testing.T) {
		n, err := st.releaseRecordingFrames(ctx, alpha, a.id, a.tip, "user:auditor", "retention")
		if err != nil || n != 3 {
			t.Fatalf("release = %d, %v", n, err)
		}
		if frames(a) != 0 || releases() != 1 {
			t.Fatalf("after the release: %d frames, %d releases", frames(a), releases())
		}
		var high, count int64
		var actor, reason, digest, at string
		if err := st.db.QueryRow("SELECT frame_high_water, frames, actor, reason, seal_digest, released_at FROM recording_frame_release WHERE tenant_id = ? AND session_id = ?",
			alpha.String(), a.id.String()).Scan(&high, &count, &actor, &reason, &digest, &at); err != nil {
			t.Fatal(err)
		}
		if high != 3 || count != 3 || actor != "user:auditor" || reason != "retention" || digest != a.tip || at == "" {
			t.Fatalf("release row = %d %d %q %q %q %q", high, count, actor, reason, digest, at)
		}
		if err := recordingRawExec(t, st, alpha, "UPDATE recording_frame_release SET reason = 'request'"); err == nil {
			t.Fatal("the release row was updated")
		}
		if err := recordingRawExec(t, st, alpha, "DELETE FROM recording_frame_release"); err == nil {
			t.Fatal("the release row was deleted")
		}
		if _, err := st.releaseRecordingFrames(ctx, alpha, a.id, a.tip, "user:auditor", "request"); !errors.Is(err, errRecordingFramesAlreadyReleased) {
			t.Fatalf("second release = %v", err)
		}
		if releases() != 1 {
			t.Fatal("the second release wrote a row")
		}
	})
	t.Run("one tenant's release does not unlock another's frames", func(t *testing.T) {
		if err := recordingRawExec(t, st, bravo, "DELETE FROM recording_frame WHERE session_id = ?", b.id.String()); err == nil {
			t.Fatal("bravo's frames were deleted under alpha's release")
		}
		if frames(b) != 2 {
			t.Fatalf("bravo has %d frames", frames(b))
		}
	})
	t.Run("a frame inserted after the release is not covered by it", func(t *testing.T) {
		if err := recordingRawExec(t, st, alpha, "INSERT INTO recording_frame (id, tenant_id, created_at, updated_at, version, session_id, idx, hash) VALUES (?, ?, '2026-11-18T00:00:00.000000000Z', '2026-11-18T00:00:00.000000000Z', 1, ?, 4, 'late')",
			model.NewID().String(), alpha.String(), a.id.String()); err != nil {
			t.Fatalf("insert a late frame: %v", err)
		}
		if err := recordingRawExec(t, st, alpha, "DELETE FROM recording_frame WHERE session_id = ? AND idx = 4", a.id.String()); err == nil {
			t.Fatal("a frame above the high-water mark was deleted")
		}
		if frames(a) != 1 {
			t.Fatalf("alpha has %d frames, want the late one", frames(a))
		}
	})
	t.Run("a pinned tenant cannot delete another tenant's released frame", func(t *testing.T) {
		c := sealRecordingFixture(t, st, alpha, 1)
		if err := recordingRawExec(t, st, alpha, "INSERT INTO recording_frame_release (tenant_id, session_id, seal_digest, seal_seq, frame_high_water, frames, actor, reason, released_at) SELECT tenant_id, id, tip_hash, seal_seq, 1, 1, 'user:auditor', 'request', 'now' FROM recording_session WHERE id = ?",
			c.id.String()); err != nil {
			t.Fatal(err)
		}
		err := recordingRawExec(t, st, bravo, "DELETE FROM recording_frame WHERE session_id = ?", c.id.String())
		if err == nil || !strings.Contains(err.Error(), "tenant scope violation") {
			t.Fatalf("bravo deleting alpha's released frame = %v", err)
		}
		if err := recordingRawExec(t, st, alpha, "DELETE FROM recording_frame WHERE session_id = ?", c.id.String()); err != nil {
			t.Fatalf("alpha deleting its released frame: %v", err)
		}
	})
}

// The frame delete trigger is the released-delete rule after the tracked migration, which
// is recorded once; a trigger changed after it refuses the next boot.
func TestRecordingFrameGuardSQLiteMigrationIsTrackedAndVerified(t *testing.T) {
	ctx := context.Background()
	st, path := openRecordingReleaseSQLite(t)
	var stored string
	if err := st.db.QueryRow("SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'recording_frame_no_delete'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != dialect.SQLiteRecordingFrameNoDelete() {
		t.Fatalf("stored trigger = %q", stored)
	}
	if n := recordingCount(t, st.db, "SELECT COUNT(*) FROM "+recordingFrameGuardTracker+" WHERE version = 1 AND name = ?", recordingFrameGuardName); n != 1 {
		t.Fatalf("tracker rows = %d", n)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, registerRecordingReleaseFixture)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	db := again.(*sqlStore).db
	for _, stmt := range []string{"DROP TRIGGER recording_frame_no_delete", dialect.SQLiteRecordingFrameNoDeleteLegacy()} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	if third, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, registerRecordingReleaseFixture); err == nil {
		_ = third.Close()
		t.Fatal("a store whose frame guard was put back to refuse every delete opened")
	} else if !strings.Contains(err.Error(), "recording frame delete guard changed") {
		t.Fatalf("refusal = %v", err)
	}
}

// Core v37 converges when its record is missing: a re-run over its own objects creates
// nothing and records v37 again, and a release relation that is not the one v37 creates is
// refused, naming what differs and the step to take, with nothing altered.
func TestRecordingFrameReleaseMigrationConvergesAndRefusesAForeignRelation(t *testing.T) {
	ctx := context.Background()
	st, path := openRecordingReleaseSQLite(t)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	forget := func(stmts ...string) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		// v38 (the refusal tally) follows v37: a history without v37 holds no later version either, so its
		// record goes too and the re-run converges over both versions' own objects.
		for _, stmt := range append([]string{"DELETE FROM " + coreTrackingTable + " WHERE version >= 37"}, stmts...) {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("%q: %v", stmt, err)
			}
		}
	}
	forget()
	again, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, registerRecordingReleaseFixture)
	if err != nil {
		t.Fatalf("a store whose v37 record is missing over its own objects: %v", err)
	}
	if n := recordingCount(t, again.(*sqlStore).db, "SELECT COUNT(*) FROM "+coreTrackingTable+" WHERE version = 37"); n != 1 {
		t.Fatalf("v37 records = %d", n)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}

	forget("DROP TRIGGER " + dialect.RecordingFrameReleaseTable + "_scope_ins")
	if third, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, registerRecordingReleaseFixture); err == nil {
		_ = third.Close()
		t.Fatal("a release relation without its tenant scope trigger was adopted")
	} else {
		for _, want := range []string{
			"the table " + dialect.RecordingFrameReleaseTable + " exists and is not the release relation this build creates",
			"_scope_ins", "Nothing has been altered",
			"rename it (ALTER TABLE " + dialect.RecordingFrameReleaseTable + " RENAME TO",
			"restore the database from the DR bundle", "docs/DR-RUNBOOK.md",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("the refusal does not say %q: %v", want, err)
			}
		}
	}
}

// A store the previous edition wrote, with the recording frame under the shared guard and no
// release relation, crosses the DR edge on its next start and ends with the frame guard.
func TestRecordingFrameGuardSQLiteUpgradeFromThePreviousEdition(t *testing.T) {
	ctx := context.Background()
	st, path := openRecordingReleaseSQLite(t)
	tenant := provisionTenant(t, st, "rec-upgrade")
	s := sealRecordingFixture(t, st, tenant, 2)
	census := st.reg.appendOnlyTables()
	current, err := buildGuardManifest(census)
	if err != nil {
		t.Fatal(err)
	}
	if current.CodeEpoch != 29 {
		t.Fatalf("the fixture census is edition %d, want 29", current.CodeEpoch)
	}
	graph, err := guardEditionGraphFor(current)
	if err != nil {
		t.Fatal(err)
	}
	previous, _ := graph.node(5)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	rewindRecordingReleaseSQLite(t, path, previous.Manifest)

	upgraded, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, registerRecordingReleaseFixture)
	if err != nil {
		t.Fatalf("upgrade: %.600s", err)
	}
	t.Cleanup(func() { _ = upgraded.Close() })
	u := upgraded.(*sqlStore)
	dia := u.dia
	history, err := verifyGuardEditionHistory(ctx, u.db, dia, current)
	if err != nil || history.Kind != guardEditionHistoryTransitioned || history.Path != "5>29" {
		t.Fatalf("history after the upgrade = %+v %v", history, err)
	}
	var stored string
	if err := u.db.QueryRow("SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'recording_frame_no_delete'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != dialect.SQLiteRecordingFrameNoDelete() {
		t.Fatalf("the upgraded frame guard = %q", stored)
	}
	if n, err := u.releaseRecordingFrames(ctx, tenant, s.id, s.tip, "user:auditor", "retention"); err != nil || n != 2 {
		t.Fatalf("release after the upgrade = %d, %v", n, err)
	}
}

// rewindRecordingReleaseSQLite puts a store this build opened back to what the previous
// edition left: the frame delete trigger refuses every delete, there is no release relation
// and no core v37 or v38, and the guard ledger records a fresh, completed previous edition.
func rewindRecordingReleaseSQLite(t *testing.T, path string, previous guardManifest) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dia, _ := dialect.New(store.EngineSQLite)
	for _, stmt := range []string{
		"DROP TRIGGER recording_frame_no_delete",
		dialect.SQLiteRecordingFrameNoDeleteLegacy(),
		"DROP TABLE " + recordingFrameGuardTracker,
		"DROP TABLE " + dialect.RecordingFrameReleaseTable,
		// The previous edition had no v38 either: the refusal tally and its record go.
		"DROP TABLE refusal_tallies",
		"DELETE FROM " + coreTrackingTable + " WHERE version >= 37",
		"DELETE FROM schema_migrations_rollout_guards WHERE version = 2",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("rewind %q: %v", stmt, err)
		}
	}
	for _, table := range []string{guardGateEventsTable, guardReceiptsTable, guardInventoryEventsTable} {
		rows, err := db.QueryContext(ctx, "SELECT name, sql FROM sqlite_master WHERE type = 'trigger' AND tbl_name = ?", table)
		if err != nil {
			t.Fatal(err)
		}
		type trigger struct{ name, sql string }
		var triggers []trigger
		for rows.Next() {
			var tr trigger
			if err := rows.Scan(&tr.name, &tr.sql); err != nil {
				t.Fatal(err)
			}
			triggers = append(triggers, tr)
		}
		_ = rows.Close()
		for _, tr := range triggers {
			if _, err := db.ExecContext(ctx, "DROP TRIGGER "+tr.name); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
		for _, tr := range triggers {
			if _, err := db.ExecContext(ctx, tr.sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	variants, err := guardBootstrapReceiptVariants(previous)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range variants {
		if v.State == guardEditionReceiptsCurrentV9Completed && v.Path == guardEditionPathOf([]guardEditionNode{{Epoch: previous.CodeEpoch}}) {
			seedGuardEditionVariant(t, db, dia, previous, v.Path, v.Receipts)
			return
		}
	}
	t.Fatalf("no completed history at edition %d", previous.CodeEpoch)
}

// db init provisions the purge role and hands it the release routine beside a split owner,
// and only there; and its bulk grant takes back the application role's writes on the release
// relation in the same transaction.
func TestRenderProvisionSQLProvisionsTheRecordingPurgeRoleBesideASplitOwner(t *testing.T) {
	t.Parallel()
	split, err := RenderProvisionSQL(store.PgProvisionSpec{
		Database: "olivares",
		App:      store.PgRole{Name: "olivares_app", Password: "a"},
		Owner:    store.PgRole{Name: "olivares_owner", Password: "b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	all := joinSteps(split)
	for _, want := range []string{
		"CREATE ROLE olivares_recording_purge NOLOGIN NOINHERIT NOSUPERUSER NOBYPASSRLS NOCREATEROLE NOCREATEDB NOREPLICATION;",
		"CREATE OR REPLACE FUNCTION public.olivares_release_recording_frames(p_tenant pg_catalog.text, p_session pg_catalog.text, p_digest pg_catalog.text, p_actor pg_catalog.text, p_reason pg_catalog.text)",
		"SECURITY DEFINER",
		"SET search_path = pg_catalog, pg_temp\n",
		"ALTER FUNCTION public.olivares_release_recording_frames(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text) OWNER TO olivares_recording_purge;",
		"REVOKE ALL ON FUNCTION public.olivares_release_recording_frames(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text) FROM PUBLIC;",
		`GRANT EXECUTE ON FUNCTION public.olivares_release_recording_frames(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.text) TO "olivares_app";`,
		"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON TABLE %s FROM %I",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the split render lacks %q", want)
		}
	}
	single, err := RenderProvisionSQL(store.PgProvisionSpec{Database: "olivares", App: store.PgRole{Name: "olivares_app", Password: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(joinSteps(single), dialect.RecordingPurgeRole) {
		t.Error("a single-role render provisions the purge role")
	}
}

// Every operator and relation the frame guard names is qualified: the guard runs with the
// caller's search_path, and the manifest records only whether proconfig is NULL.
func TestRecordingFrameGuardBodyQualifiesEveryOperator(t *testing.T) {
	for _, body := range []string{dialect.RecordingFrameGuardBody, dialect.RecordingFrameReleaseBody} {
		stripped := body
		for _, op := range []string{"OPERATOR(pg_catalog.=)", "OPERATOR(pg_catalog.<>)", "OPERATOR(pg_catalog.<=)", "OPERATOR(pg_catalog.<)", "OPERATOR(pg_catalog.>)", "OPERATOR(pg_catalog.~)"} {
			stripped = strings.ReplaceAll(stripped, op, " ")
		}
		// The assignment := of a declaration and the RAISE format are the only other uses.
		stripped = strings.ReplaceAll(stripped, ":=", " ")
		stripped = strings.ReplaceAll(stripped, "ERRCODE = ", "ERRCODE ")
		stripped = strings.ReplaceAll(stripped, "v_deleted = ROW_COUNT", "v_deleted ROW_COUNT")
		for _, bare := range []string{"=", "<", ">", "~"} {
			if strings.Contains(stripped, bare) {
				t.Fatalf("a bare %q remains in:\n%s", bare, stripped)
			}
		}
		for _, relation := range []string{"recording_frame_release", "recording_session", "audit_events"} {
			if strings.Contains(strings.ReplaceAll(body, "public."+relation, ""), " "+relation) {
				t.Fatalf("%s is not schema-qualified", relation)
			}
		}
	}
	if strings.Contains(dialect.RecordingFrameGuardDDL, "SET ") {
		t.Fatal("the frame guard pins a configuration the manifest cannot verify")
	}
}
