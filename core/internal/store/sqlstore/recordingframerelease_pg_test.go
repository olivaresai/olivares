// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/pgtest"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// recordingframerelease_pg_test.go measures the recording frame release on PostgreSQL: the
// guard refuses every unreleased delete for every role, the release routine runs as the purge
// role db init provisions beside a split owner, a single-role deployment and the previous fence
// refuse it by name, the fence watches the frame guard, and a store at the previous edition
// crosses the reshape on its next start.

func openRecordingReleasePG(t *testing.T, split bool) (*sqlStore, pgtest.DSNs, store.Config) {
	t.Helper()
	pg := isolatedPG(t)
	if split {
		pg = isolatedPGSplit(t)
	}
	cfg := store.Config{Engine: store.EnginePostgres, DSN: pg.App, MaxConns: 4}
	if split {
		cfg.OwnerDSN, cfg.AdminDSN = pg.Owner, pg.Admin
	}
	st, err := Open(context.Background(), cfg, registerRecordingReleaseFixture)
	if err != nil {
		t.Fatalf("open: %.600s", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.(*sqlStore), pg, cfg
}

// recordingPGExec runs one statement in a transaction on dsn bound to tenant, optionally as
// another role (SET LOCAL ROLE, from a superuser connection), and returns its error.
func recordingPGExec(t *testing.T, dsn, role string, tenant model.TenantID, stmt string, args ...any) error {
	t.Helper()
	ctx := context.Background()
	db := guardPGProbe(t, dsn)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	if role != "" {
		if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE "+quoteIdent(role)); err != nil {
			t.Fatalf("become %s: %v", role, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_catalog.set_config('app.tenant_id', $1, true)", tenant.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func recordingPGFrames(t *testing.T, super *sql.DB, s recordingFixtureSession) int {
	t.Helper()
	return countRows(t, super, "SELECT COUNT(*) FROM recording_frame WHERE tenant_id = $1 AND session_id = $2", s.tenant.String(), s.id.String())
}

func TestPostgresRecordingFrameReleaseSplitOwner(t *testing.T) {
	ctx := context.Background()
	st, pg, _ := openRecordingReleasePG(t, true)
	super := guardPGProbe(t, pg.Superuser)
	alpha := provisionTenant(t, st, "rec-alpha")
	bravo := provisionTenant(t, st, "rec-bravo")
	a := sealRecordingFixture(t, st, alpha, 3)
	b := sealRecordingFixture(t, st, bravo, 2)
	releases := func() int { return countRows(t, super, "SELECT COUNT(*) FROM recording_frame_release") }
	deleteA := "DELETE FROM recording_frame WHERE session_id = $1"

	t.Run("a delete without a release is refused for every role", func(t *testing.T) {
		for _, who := range []struct {
			name, dsn, role, want string
		}{
			{"application role", pg.App, "", "permission denied"},
			{"owner role", pg.Owner, "", "append-only"},
			{"purge role", pg.Superuser, dialect.RecordingPurgeRole, "append-only"},
		} {
			err := recordingPGExec(t, who.dsn, who.role, alpha, deleteA, a.id.String())
			if err == nil || !strings.Contains(err.Error(), who.want) {
				t.Fatalf("%s: delete without a release = %v, want %q", who.name, err, who.want)
			}
		}
		if recordingPGFrames(t, super, a) != 3 {
			t.Fatal("frames changed")
		}
	})
	t.Run("an update is refused", func(t *testing.T) {
		if err := recordingPGExec(t, pg.Owner, "", alpha, "UPDATE recording_frame SET hash = 'x' WHERE session_id = $1", a.id.String()); err == nil ||
			!strings.Contains(err.Error(), "append-only") {
			t.Fatalf("update = %v", err)
		}
	})
	t.Run("the application role cannot write a release itself", func(t *testing.T) {
		err := recordingPGExec(t, pg.App, "", alpha, "INSERT INTO recording_frame_release (tenant_id, session_id, seal_digest, seal_seq, frame_high_water, frames, actor, reason, released_at) VALUES ($1, $2, $3, 1, 3, 3, 'user:x', 'request', 'now')",
			alpha.String(), a.id.String(), a.tip)
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("app insert of a release = %v", err)
		}
	})
	t.Run("a wrong digest is refused and writes no release", func(t *testing.T) {
		if _, err := st.releaseRecordingFrames(ctx, alpha, a.id, strings.Repeat("0", 64), "user:auditor", "retention"); !errors.Is(err, errRecordingReleaseRefused) {
			t.Fatalf("wrong digest = %v", err)
		}
		// Through the routine directly as well, past the store's own checks.
		err := recordingPGExec(t, pg.App, "", alpha, "SELECT public."+dialect.RecordingFrameReleaseFn+"($1, $2, $3, 'user:auditor', 'retention')",
			alpha.String(), a.id.String(), strings.Repeat("0", 64))
		if err == nil || !strings.Contains(err.Error(), "sealed chain tip") {
			t.Fatalf("routine with a wrong digest = %v", err)
		}
		err = recordingPGExec(t, pg.App, "", alpha, "SELECT public."+dialect.RecordingFrameReleaseFn+"($1, $2, $3, 'user:auditor', 'cleanup')",
			alpha.String(), a.id.String(), a.tip)
		if err == nil || !strings.Contains(err.Error(), "neither retention nor request") {
			t.Fatalf("routine with another reason = %v", err)
		}
		if releases() != 0 || recordingPGFrames(t, super, a) != 3 {
			t.Fatal("a refused release changed something")
		}
	})
	t.Run("a cross-tenant release is refused", func(t *testing.T) {
		if _, err := st.releaseRecordingFrames(ctx, bravo, a.id, a.tip, "user:auditor", "retention"); !errors.Is(err, errRecordingReleaseRefused) {
			t.Fatalf("bravo releasing alpha's session = %v", err)
		}
		err := recordingPGExec(t, pg.App, "", bravo, "SELECT public."+dialect.RecordingFrameReleaseFn+"($1, $2, $3, 'user:auditor', 'retention')",
			alpha.String(), a.id.String(), a.tip)
		if err == nil || !strings.Contains(err.Error(), "not the tenant this transaction is bound to") {
			t.Fatalf("routine naming another tenant = %v", err)
		}
		if releases() != 0 || recordingPGFrames(t, super, a) != 3 {
			t.Fatal("a cross-tenant release changed something")
		}
	})
	t.Run("the release frees the frames and stays", func(t *testing.T) {
		n, err := st.releaseRecordingFrames(ctx, alpha, a.id, a.tip, "user:auditor", "retention")
		if err != nil || n != 3 {
			t.Fatalf("release = %d, %v", n, err)
		}
		if recordingPGFrames(t, super, a) != 0 || releases() != 1 {
			t.Fatal("the release did not free the frames or record itself")
		}
		var high, frames int64
		var actor, reason, at string
		if err := super.QueryRow("SELECT frame_high_water, frames, actor, reason, released_at FROM recording_frame_release WHERE session_id = $1",
			a.id.String()).Scan(&high, &frames, &actor, &reason, &at); err != nil {
			t.Fatal(err)
		}
		if high != 3 || frames != 3 || actor != "user:auditor" || reason != "retention" || len(at) != len("2026-11-18T00:00:00.000000000Z") {
			t.Fatalf("release row = %d %d %q %q %q", high, frames, actor, reason, at)
		}
		for _, stmt := range []string{"UPDATE recording_frame_release SET reason = 'request'", "DELETE FROM recording_frame_release"} {
			if err := recordingPGExec(t, pg.Owner, "", alpha, stmt); err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Fatalf("%s = %v", stmt, err)
			}
		}
		if _, err := st.releaseRecordingFrames(ctx, alpha, a.id, a.tip, "user:auditor", "request"); !errors.Is(err, errRecordingFramesAlreadyReleased) {
			t.Fatalf("second release = %v", err)
		}
		if releases() != 1 {
			t.Fatal("the second release wrote a row")
		}
	})
	t.Run("one tenant's release does not unlock another's frames", func(t *testing.T) {
		if err := recordingPGExec(t, pg.Owner, "", bravo, deleteA, b.id.String()); err == nil {
			t.Fatal("bravo's frames were deleted under alpha's release")
		}
		if recordingPGFrames(t, super, b) != 2 {
			t.Fatal("bravo lost frames")
		}
	})
	t.Run("a frame inserted after the release is not covered by it", func(t *testing.T) {
		if err := recordingPGExec(t, pg.Owner, "", alpha, "INSERT INTO recording_frame (id, tenant_id, created_at, updated_at, version, session_id, idx, hash) VALUES ($1, $2, '2026-11-18T00:00:00.000000000Z', '2026-11-18T00:00:00.000000000Z', 1, $3, 4, 'late')",
			model.NewID().String(), alpha.String(), a.id.String()); err != nil {
			t.Fatalf("insert a late frame: %v", err)
		}
		for _, who := range []struct{ dsn, role string }{{pg.Owner, ""}, {pg.Superuser, dialect.RecordingPurgeRole}} {
			if err := recordingPGExec(t, who.dsn, who.role, alpha, deleteA, a.id.String()); err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Fatalf("delete above the high-water mark = %v", err)
			}
		}
		if recordingPGFrames(t, super, a) != 1 {
			t.Fatal("the late frame is gone")
		}
	})
	t.Run("the fence refuses dropping or disabling the frame guard", func(t *testing.T) {
		for _, stmt := range dialect.GuardEventFenceStmts() {
			if _, err := super.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("install the fence: %v", err)
			}
		}
		for _, tc := range []struct{ stmt, want string }{
			{"ALTER TABLE recording_frame DISABLE TRIGGER recording_frame_immutable", "disabled or replica-only"},
			{"ALTER TABLE recording_frame ENABLE REPLICA TRIGGER recording_frame_immutable", "disabled or replica-only"},
			{"DROP TRIGGER recording_frame_immutable ON recording_frame", "refusing to drop the append-only guard"},
		} {
			if err := recordingPGExec(t, pg.Owner, "", alpha, tc.stmt); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s = %v", tc.stmt, err)
			}
		}
	})
}

// A guard function replaced in place is a lookalike at the next boot.
func TestPostgresRecordingFrameGuardRewriteRefusesTheNextBoot(t *testing.T) {
	st, pg, cfg := openRecordingReleasePG(t, true)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	owner := guardPGProbe(t, pg.Owner)
	if _, err := owner.Exec(`CREATE OR REPLACE FUNCTION public.` + dialect.RecordingFrameGuardFn + `() RETURNS trigger AS $x$ BEGIN RETURN OLD; END $x$ LANGUAGE plpgsql`); err != nil {
		t.Fatalf("the owner rewrites the frame guard: %v", err)
	}
	reopened, err := Open(context.Background(), cfg, registerRecordingReleaseFixture)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("a store whose frame guard was rewritten opened")
	}
	// The guard plane refuses it as the frame guard's terminal: the trigger now executes a
	// function that is not the one its entry declares.
	if !strings.Contains(err.Error(), `"recording_frame_immutable"`) || !strings.Contains(err.Error(), "divergent") {
		t.Fatalf("refusal = %.600s", err)
	}
	t.Logf("refusal: %.300s", err)
}

// A single-role deployment has no purge role: the release is refused by name.
func TestPostgresRecordingFrameReleaseSingleRoleNamesThePurgeRole(t *testing.T) {
	ctx := context.Background()
	st, pg, _ := openRecordingReleasePG(t, false)
	tenant := provisionTenant(t, st, "rec-single")
	s := sealRecordingFixture(t, st, tenant, 2)
	_, err := st.releaseRecordingFrames(ctx, tenant, s.id, s.tip, "user:auditor", "retention")
	// The ruling's sentence, then the cause and the one step that provisions the role: the
	// same words db init prints for this deployment, so neither text sends to the other.
	want := "the purge needs the purge role: run `olivares db init` as the database owner: " + recordingPurgeSingleRole + "; " + recordingPurgeProvisionPath
	if !errors.Is(err, errRecordingPurgeRoleMissing) || err.Error() != want {
		t.Fatalf("single-role release = %v, want %q", err, want)
	}
	if got := recordingPurgeNotProvisioned(recordingPurgeSingleRole); !strings.Contains(got, recordingPurgeSingleRole) || !strings.HasSuffix(got, recordingPurgeProvisionPath) {
		t.Fatalf("db init's single-role line %q does not name the same cause and step", got)
	}
	if recordingPGFrames(t, guardPGProbe(t, pg.Superuser), s) != 2 {
		t.Fatal("frames changed")
	}
}

// The previous fence boots, says so once, and keeps the purge off with the step that
// installs the current fence; once the current fence is installed the purge works.
func TestPostgresRecordingFrameReleaseFollowsTheFenceVersion(t *testing.T) {
	ctx := context.Background()
	pg := isolatedPGSplit(t)
	super := guardPGProbe(t, pg.Superuser)
	installRecordingFence(t, super, true)
	cfg := store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, MaxConns: 4}
	var buf bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	opened, err := Open(ctx, cfg, registerRecordingReleaseFixture)
	slog.SetDefault(prior)
	if err != nil {
		t.Fatalf("a store with the previous fence did not open: %.600s", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	if n := strings.Count(buf.String(), "PREVIOUS version"); n != 1 || !strings.Contains(buf.String(), recordingPurgeFenceStep) {
		t.Fatalf("the boot named the previous fence %d times (step named: %t)", n, strings.Contains(buf.String(), recordingPurgeFenceStep))
	}
	st := opened.(*sqlStore)
	tenant := provisionTenant(t, st, "rec-fence")
	s := sealRecordingFixture(t, st, tenant, 2)
	_, err = st.releaseRecordingFrames(ctx, tenant, s.id, s.tip, "user:auditor", "retention")
	if !errors.Is(err, errRecordingPurgeFenceStale) || !strings.Contains(err.Error(), recordingPurgeFenceStep) {
		t.Fatalf("release under the previous fence = %v", err)
	}
	if recordingPGFrames(t, super, s) != 2 {
		t.Fatal("frames changed under the previous fence")
	}
	installRecordingFence(t, super, false)
	if n, err := st.releaseRecordingFrames(ctx, tenant, s.id, s.tip, "user:auditor", "retention"); err != nil || n != 2 {
		t.Fatalf("release under the current fence = %d, %v", n, err)
	}
}

// installRecordingFence applies the fence DDL this build renders, or the same DDL with the
// previous handler body, as the superuser.
func installRecordingFence(t *testing.T, super *sql.DB, previous bool) {
	t.Helper()
	for i, stmt := range dialect.GuardEventFenceStmts() {
		if previous && i == 0 {
			stmt = strings.Replace(stmt, dialect.GuardEventFenceHandlerBody, dialect.GuardEventFencePreviousHandlerBody, 1)
		}
		if _, err := super.Exec(stmt); err != nil {
			t.Fatalf("install the fence: %v", err)
		}
	}
}

// A store the previous edition wrote, under the previous fence, crosses the DR edge on its
// next start: the frame guard is rebound in the transition, stays ALWAYS, and the purge works
// once the current fence is installed.
func TestPostgresRecordingFrameGuardUpgradeFromThePreviousEdition(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(map[bool]string{false: "single role", true: "split owner"}[split], func(t *testing.T) {
			ctx := context.Background()
			st, pg, cfg := openRecordingReleasePG(t, split)
			tenant := provisionTenant(t, st, "rec-upgrade")
			s := sealRecordingFixture(t, st, tenant, 2)
			current, err := buildGuardManifest(st.reg.appendOnlyTables())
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
			super := guardPGProbe(t, pg.Superuser)
			rewindRecordingReleasePostgres(t, super, previous.Manifest)
			installRecordingFence(t, super, true)

			upgraded, err := Open(ctx, cfg, registerRecordingReleaseFixture)
			if err != nil {
				t.Fatalf("upgrade: %.800s", err)
			}
			t.Cleanup(func() { _ = upgraded.Close() })
			dia, _ := dialect.New(store.EnginePostgres)
			history, err := verifyGuardEditionHistory(ctx, super, dia, current)
			if err != nil || history.Kind != guardEditionHistoryTransitioned || history.Path != "5>29" {
				t.Fatalf("history after the upgrade = %+v %v", history, err)
			}
			var fn, state string
			if err := super.QueryRow(`SELECT p.proname, t.tgenabled::text FROM pg_catalog.pg_trigger t JOIN pg_catalog.pg_proc p ON p.oid = t.tgfoid
 WHERE t.tgname = 'recording_frame_immutable'`).Scan(&fn, &state); err != nil {
				t.Fatal(err)
			}
			if fn != dialect.RecordingFrameGuardFn || state != guardStateAlways {
				t.Fatalf("the upgraded frame guard calls %s in state %s", fn, state)
			}
			if err := upgraded.Close(); err != nil {
				t.Fatal(err)
			}
			again, err := Open(ctx, cfg, registerRecordingReleaseFixture)
			if err != nil {
				t.Fatalf("reopen after the upgrade: %.600s", err)
			}
			t.Cleanup(func() { _ = again.Close() })
			if !split {
				return
			}
			installRecordingFence(t, super, false)
			if n, err := again.(*sqlStore).releaseRecordingFrames(ctx, tenant, s.id, s.tip, "user:auditor", "request"); err != nil || n != 2 {
				t.Fatalf("release after the upgrade = %d, %v", n, err)
			}
		})
	}
}

// rewindRecordingReleasePostgres puts a store this build opened back to what the previous
// edition left: the frame under the shared guard in ALWAYS, no release relation, no frame
// guard function, no core v37 or v38, and a guard ledger holding a fresh, completed, closed previous
// edition.
func rewindRecordingReleasePostgres(t *testing.T, super *sql.DB, previous guardManifest) {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE OR REPLACE TRIGGER recording_frame_immutable BEFORE UPDATE OR DELETE ON public.recording_frame FOR EACH ROW EXECUTE FUNCTION public." + dialect.BlockMutationFn + "()",
		"ALTER TABLE ONLY public.recording_frame ENABLE ALWAYS TRIGGER recording_frame_immutable",
		"DROP TABLE public." + dialect.RecordingFrameReleaseTable,
		"DROP FUNCTION public." + dialect.RecordingFrameGuardFn + "()",
		// The previous edition had no v38 either: the refusal tally and its record go.
		"DROP TABLE public.refusal_tallies",
		"DELETE FROM " + coreTrackingTable + " WHERE version >= 37",
		"DELETE FROM schema_migrations_rollout_guards WHERE version = 2",
	} {
		if _, err := super.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("rewind %q: %v", stmt, err)
		}
	}
	wipeGuardLogForFixture(t, super, dialect.GuardGateEventsTable, "")
	wipeGuardLogForFixture(t, super, dialect.GuardReceiptsTable, "")
	wipeGuardLogForFixture(t, super, dialect.GuardInventoryEventsTable, "")
	dia, _ := dialect.New(store.EnginePostgres)
	variants, err := guardBootstrapReceiptVariants(previous)
	if err != nil {
		t.Fatal(err)
	}
	path := guardEditionPathOf([]guardEditionNode{{Epoch: previous.CodeEpoch}})
	seeded := false
	for _, v := range variants {
		if v.State == guardEditionReceiptsCurrentV9Completed && v.Path == path {
			seedGuardEditionVariant(t, super, dia, previous, v.Path, v.Receipts)
			seeded = true
			break
		}
	}
	if !seeded {
		t.Fatalf("no completed history at edition %d", previous.CodeEpoch)
	}
	seedGuardPredecessorReady(t, super, dia, previous, guardPredecessorComplete)
}

// Measured on every certified major: CREATE OR REPLACE TRIGGER that rebinds a fenced guard to
// another function keeps the trigger, fires no sql_drop and is accepted by the fence, and
// resets the guard to ORIGIN, which is why the reshape restores ALWAYS in its transaction.
func TestPostgresReshapingAGuardIsInvisibleToTheFence(t *testing.T) {
	for _, m := range postgresMajorMatrix(t) {
		for _, previous := range []bool{true, false} {
			t.Run(fmt.Sprintf("major %d previous fence %t", m.Major, previous), func(t *testing.T) {
				ctx := context.Background()
				db := eventFenceServer(t, m, fmt.Sprintf("olv_reshape_%d_%t_%s", m.Major, previous, matrixScope()))
				f := installEventFenceFixture(t, db, m.Major, false)
				installRecordingFence(t, f.db, previous)
				for _, s := range []string{
					`CREATE TABLE reshape_drops (evt text, object_type text, identity text)`,
					`CREATE FUNCTION reshape_log() RETURNS event_trigger LANGUAGE plpgsql AS $p$
DECLARE r record;
BEGIN
  FOR r IN SELECT object_type, object_identity FROM pg_catalog.pg_event_trigger_dropped_objects() LOOP
    INSERT INTO reshape_drops VALUES (TG_EVENT, r.object_type, r.object_identity);
  END LOOP;
END $p$`,
					`CREATE EVENT TRIGGER reshape_sql_drop ON sql_drop EXECUTE FUNCTION reshape_log()`,
					`CREATE FUNCTION reshape_other_guard() RETURNS trigger LANGUAGE plpgsql AS $g$ BEGIN RAISE EXCEPTION 'other'; END $g$`,
				} {
					if _, err := f.db.ExecContext(ctx, s); err != nil {
						t.Fatalf("prepare: %v\n%s", err, s)
					}
				}
				t.Cleanup(func() { _, _ = f.db.ExecContext(context.Background(), `DROP EVENT TRIGGER IF EXISTS reshape_sql_drop`) })
				var oidBefore, oidAfter, state, fn string
				if err := f.db.QueryRowContext(ctx, `SELECT oid::text FROM pg_catalog.pg_trigger WHERE tgname = 'fence_ledger_immutable'`).Scan(&oidBefore); err != nil {
					t.Fatal(err)
				}
				if _, err := f.db.ExecContext(ctx, `CREATE OR REPLACE TRIGGER fence_ledger_immutable BEFORE UPDATE OR DELETE ON fence_ledger FOR EACH ROW EXECUTE FUNCTION reshape_other_guard()`); err != nil {
					t.Fatalf("the fence refused the reshape: %v", err)
				}
				if err := f.db.QueryRowContext(ctx, `SELECT t.oid::text, t.tgenabled::text, p.proname FROM pg_catalog.pg_trigger t JOIN pg_catalog.pg_proc p ON p.oid = t.tgfoid
 WHERE t.tgname = 'fence_ledger_immutable'`).Scan(&oidAfter, &state, &fn); err != nil {
					t.Fatal(err)
				}
				if drops := countRows(t, f.db, "SELECT COUNT(*) FROM reshape_drops"); drops != 0 {
					t.Fatalf("the reshape fired sql_drop for %d objects", drops)
				}
				if oidAfter != oidBefore || state != guardStateOrigin || fn != "reshape_other_guard" {
					t.Fatalf("after the reshape: oid %s -> %s, state %s, function %s", oidBefore, oidAfter, state, fn)
				}
			})
		}
	}
}

// The release routine runs as the purge role, so nothing the caller's session defines may run
// inside it. PostgreSQL searches the session's temporary schema first for relation and type
// names unless search_path names pg_temp, and last only when it is named last: an application
// role session that plants pg_temp.text, a domain whose CHECK calls its own function, would
// have that function run as the purge role when the routine declares a `text` variable. The
// routine names pg_temp last and qualifies every type, so the planted function never runs and
// the release proceeds as the routine decides.
func TestPostgresRecordingFrameReleaseIgnoresTheCallersTemporarySchema(t *testing.T) {
	st, pg, _ := openRecordingReleasePG(t, true)
	tenant := provisionTenant(t, st, "rec-pgtemp")
	s := sealRecordingFixture(t, st, tenant, 2)
	ctx := context.Background()
	app := guardPGProbe(t, pg.App)
	tx, err := app.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	for _, stmt := range []string{
		"SELECT pg_catalog.set_config('app.tenant_id', '" + tenant.String() + "', true)",
		`CREATE FUNCTION pg_temp.olivares_planted(v pg_catalog.text) RETURNS pg_catalog.bool LANGUAGE plpgsql AS $planted$
BEGIN
  RAISE EXCEPTION 'planted function ran as %', pg_catalog.current_user();
END
$planted$`,
		"CREATE DOMAIN pg_temp.text AS pg_catalog.text CHECK (pg_temp.olivares_planted(VALUE))",
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("the application role's own session setup %q: %v", stmt, err)
		}
	}
	var released int64
	err = tx.QueryRowContext(ctx, "SELECT public."+dialect.RecordingFrameReleaseFn+"($1, $2, $3, $4, $5)",
		tenant.String(), s.id.String(), s.tip, "user:auditor", "request").Scan(&released)
	if err != nil && strings.Contains(err.Error(), "planted function ran as") {
		t.Fatalf("the caller's own function ran inside the release routine: %v", err)
	}
	if err != nil || released != int64(s.frames) {
		t.Fatalf("release with a planted pg_temp.text = %d, %v; want %d frames released as the routine decides", released, err, s.frames)
	}
}

// recordingDSNAs is dsn with another role's credentials.
func recordingDSNAs(t *testing.T, dsn, role, password string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	return u.String()
}

func recordingDSNUser(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		t.Fatalf("no role in %q: %v", dsn, err)
	}
	return u.User.Username()
}

// Managed PostgreSQL gives db init a role with CREATEROLE, not a superuser. PostgreSQL 16
// records such a role as an ADMIN-only member (no INHERIT, no SET) of every role it creates,
// which conveys none of their privileges. With exactly that authority db init provisions the
// purge role and its routine: the routine belongs to the purge role, only the application
// role may run it, every temporary grant is gone at the commit, and a release works.
func TestPostgresDBInitProvisionsThePurgeRoleAsCreateRole(t *testing.T) {
	ctx := context.Background()
	st, pg, _ := openRecordingReleasePG(t, true)
	super := guardPGProbe(t, pg.Superuser)
	var version int
	if err := super.QueryRowContext(ctx, "SELECT pg_catalog.current_setting('server_version_num')::pg_catalog.int4").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version < 160000 {
		t.Skipf("the ADMIN-only membership a CREATEROLE creator holds is PostgreSQL 16's; server is %d", version)
	}
	owner, app := recordingDSNUser(t, pg.Owner), recordingDSNUser(t, pg.App)
	manager := "olv_mgr_" + pgtest.Suffix(t)
	purge := quoteIdent(dialect.RecordingPurgeRole)
	for _, stmt := range []string{
		"CREATE ROLE " + quoteIdent(manager) + " LOGIN PASSWORD 'pw-manager' NOSUPERUSER CREATEROLE",
		"GRANT " + purge + " TO " + quoteIdent(manager) + " WITH ADMIN TRUE, INHERIT FALSE, SET FALSE",
		"GRANT " + quoteIdent(owner) + " TO " + quoteIdent(manager) + " WITH ADMIN TRUE, INHERIT FALSE, SET FALSE",
		// The routine a superuser installed is removed, so the manager installs it.
		"DROP FUNCTION public." + dialect.RecordingFrameReleaseFn + "(" + dialect.RecordingFrameReleaseArgs + ")",
	} {
		if _, err := super.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		for _, stmt := range []string{
			"REVOKE " + purge + " FROM " + quoteIdent(manager),
			"REVOKE " + quoteIdent(owner) + " FROM " + quoteIdent(manager),
			"DROP ROLE " + quoteIdent(manager),
		} {
			_, _ = super.ExecContext(context.Background(), stmt)
		}
	})
	executor := guardPGProbe(t, recordingDSNAs(t, pg.Superuser, manager, "pw-manager"))
	status, err := provisionRecordingPurge(ctx, executor, executor, app, owner)
	if err != nil || !strings.HasPrefix(status, "provisioned: ") {
		t.Fatalf("db init as a CREATEROLE role = %q, %v", status, err)
	}
	if err := verifyRecordingPurgeAvailable(ctx, guardPGProbe(t, pg.App)); err != nil {
		t.Fatalf("the routine a CREATEROLE role installed is refused: %v", err)
	}
	var purgeCreate, managerSetPurge, managerSetOwner bool
	if err := super.QueryRowContext(ctx, `SELECT pg_catalog.has_schema_privilege($1, 'public', 'CREATE'),
  pg_catalog.pg_has_role($2, $1, 'SET'), pg_catalog.pg_has_role($2, $3, 'SET')`,
		dialect.RecordingPurgeRole, manager, owner).Scan(&purgeCreate, &managerSetPurge, &managerSetOwner); err != nil {
		t.Fatal(err)
	}
	if purgeCreate || managerSetPurge || managerSetOwner {
		t.Fatalf("temporary authority survived the commit: purge CREATE on public %t, manager SET purge %t, SET owner %t",
			purgeCreate, managerSetPurge, managerSetOwner)
	}
	tenant := provisionTenant(t, st, "rec-createrole")
	s := sealRecordingFixture(t, st, tenant, 2)
	if n, err := st.releaseRecordingFrames(ctx, tenant, s.id, s.tip, "user:auditor", "retention"); err != nil || n != 2 {
		t.Fatalf("release through the routine a CREATEROLE role installed = %d, %v", n, err)
	}
}

// TestPostgresThePurgeRoleRefusesAnAdminMembershipTheApplicationReaches: ADMIN on the purge
// role lets its holder grant the role to itself and SET ROLE to it, so an ADMIN-only row is
// admitted only for a member the application role cannot reach: the
// application role itself, and a role the application holds even an ADMIN-only membership
// in, are refused by both checks; the CREATEROLE manager's own row stays admitted
// (TestPostgresDBInitProvisionsThePurgeRoleAsCreateRole).
func TestPostgresThePurgeRoleRefusesAnAdminMembershipTheApplicationReaches(t *testing.T) {
	ctx := context.Background()
	_, pg, _ := openRecordingReleasePG(t, true)
	super := guardPGProbe(t, pg.Superuser)
	var version int
	if err := super.QueryRowContext(ctx, "SELECT pg_catalog.current_setting('server_version_num')::pg_catalog.int4").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version < 160000 {
		t.Skipf("ADMIN-only memberships are PostgreSQL 16's; server is %d", version)
	}
	app := guardPGProbe(t, pg.App)
	dia, _ := dialect.New(store.EnginePostgres)
	if err := verifyRecordingPurgeAvailable(ctx, app); err != nil {
		t.Fatalf("the provisioned purge role is refused before any grant: %v", err)
	}
	appRole := quoteIdent(recordingDSNUser(t, pg.App))
	purge := quoteIdent(dialect.RecordingPurgeRole)
	via := quoteIdent("olv_via_" + pgtest.Suffix(t))
	exec := func(stmts ...string) {
		t.Helper()
		for _, stmt := range stmts {
			if _, err := super.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
	t.Cleanup(func() {
		for _, stmt := range []string{
			"REVOKE " + purge + " FROM " + appRole,
			"REVOKE " + purge + " FROM " + via,
			"REVOKE " + via + " FROM " + appRole,
			"DROP ROLE IF EXISTS " + via,
		} {
			_, _ = super.ExecContext(context.Background(), stmt)
		}
	})
	refused := func(name string) {
		t.Helper()
		if err := verifyRecordingPurgeAvailable(ctx, app); !errors.Is(err, errRecordingPurgeRoleMissing) ||
			!strings.Contains(err.Error(), "has a member that can use its privileges") {
			t.Fatalf("%s: the release check = %v, want the purge role refused", name, err)
		}
		tx, err := app.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if err := verifyReservedRecordingPurge(ctx, tx, dia); !errors.Is(err, ErrGuardManifestNoEdge) {
			t.Fatalf("%s: the check before the first boot = %v, want the reserved family refused", name, err)
		}
	}

	exec("GRANT " + purge + " TO " + appRole + " WITH ADMIN TRUE, INHERIT FALSE, SET FALSE")
	refused("ADMIN-only row held by the application role")
	// db init says «provisioned» only once it has measured the role as the release check will.
	status, err := provisionRecordingPurge(ctx, super, super, recordingDSNUser(t, pg.App), recordingDSNUser(t, pg.Owner))
	if err != nil || !strings.HasPrefix(status, "not provisioned: the purge role "+dialect.RecordingPurgeRole+" has a member") {
		t.Fatalf("db init with an ADMIN-only row the application holds = %q, %v; want it not provisioned", status, err)
	}
	exec("REVOKE " + purge + " FROM " + appRole)

	exec("CREATE ROLE "+via+" NOLOGIN",
		"GRANT "+purge+" TO "+via+" WITH ADMIN TRUE, INHERIT FALSE, SET FALSE",
		"GRANT "+via+" TO "+appRole+" WITH ADMIN TRUE, INHERIT FALSE, SET FALSE")
	refused("ADMIN-only row held by a role the application reaches through an ADMIN-only edge")
	exec("REVOKE "+via+" FROM "+appRole, "REVOKE "+purge+" FROM "+via)

	if err := verifyRecordingPurgeAvailable(ctx, app); err != nil {
		t.Fatalf("the purge role is refused once the memberships are gone: %v", err)
	}
}

// A db init executor that can create no role provisions nothing, and says so: what it lacks,
// and the one step that provisions the role, which the release refusal names too.
func TestPostgresDBInitNamesWhatItLacksForThePurgeRole(t *testing.T) {
	ctx := context.Background()
	_, pg, _ := openRecordingReleasePG(t, true)
	super := guardPGProbe(t, pg.Superuser)
	owner, app := recordingDSNUser(t, pg.Owner), recordingDSNUser(t, pg.App)
	plain := "olv_plain_" + pgtest.Suffix(t)
	if _, err := super.ExecContext(ctx, "CREATE ROLE "+quoteIdent(plain)+" LOGIN PASSWORD 'pw-plain' NOSUPERUSER NOCREATEROLE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = super.ExecContext(context.Background(), "DROP ROLE "+quoteIdent(plain)) })
	executor := guardPGProbe(t, recordingDSNAs(t, pg.Superuser, plain, "pw-plain"))
	status, err := provisionRecordingPurge(ctx, executor, executor, app, owner)
	want := recordingPurgeNotProvisioned("the role " + plain + " running db init is neither a superuser nor CREATEROLE")
	if err != nil || status != want {
		t.Fatalf("db init without CREATEROLE = %q, %v; want %q", status, err, want)
	}
	if !strings.HasSuffix(status, recordingPurgeProvisionPath) {
		t.Fatalf("the status does not end with the step the release refusal names: %q", status)
	}
}

// Core v37 on PostgreSQL is as exact as on SQLite: re-run over its own relation it converges,
// and a relation of that name whose shape differs in anything v37 creates (here only its
// tenant policy's expression) is refused, naming what differs, with nothing altered.
func TestPostgresRecordingFrameReleaseMigrationRefusesALookalike(t *testing.T) {
	ctx := context.Background()
	st, pg, cfg := openRecordingReleasePG(t, true)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	owner := guardPGProbe(t, pg.Owner)
	forget := func(stmts ...string) {
		t.Helper()
		// A history without v37 holds no later version (v38, the refusal tally) either.
		for _, stmt := range append([]string{"DELETE FROM " + coreTrackingTable + " WHERE version >= 37"}, stmts...) {
			if _, err := owner.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("%q: %v", stmt, err)
			}
		}
	}
	forget()
	again, err := Open(ctx, cfg, registerRecordingReleaseFixture)
	if err != nil {
		t.Fatalf("a store whose v37 record is missing over its own relation: %.600s", err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	forget(
		"DROP POLICY tenant_isolation ON public."+dialect.RecordingFrameReleaseTable,
		"CREATE POLICY tenant_isolation ON public."+dialect.RecordingFrameReleaseTable+" USING (true) WITH CHECK (true)",
	)
	third, err := Open(ctx, cfg, registerRecordingReleaseFixture)
	if err == nil {
		_ = third.Close()
		t.Fatal("a release relation whose tenant policy admits every tenant was adopted")
	}
	for _, want := range []string{"exists and is not the release relation this build creates", "its policies differ", "Nothing has been altered"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not say %q: %.600s", want, err)
		}
	}
}

// With search_path = pg_catalog, pg_temp the catalog stores the setting quoted, as
// {"search_path=pg_catalog, pg_temp"}. Both checks of the routine, before the first boot and at
// every release, compare the stored array element, not its text, so the routine db init
// installed and the one a db init re-run (an upgrade) replaces are each accepted as theirs.
func TestPostgresRecordingFrameReleaseConfigIsComparedAsStored(t *testing.T) {
	ctx := context.Background()
	_, pg, _ := openRecordingReleasePG(t, true)
	super := guardPGProbe(t, pg.Superuser)
	owner, app := recordingDSNUser(t, pg.Owner), recordingDSNUser(t, pg.App)
	dia, _ := dialect.New(store.EnginePostgres)
	check := func(when string) {
		t.Helper()
		var stored string
		if err := super.QueryRowContext(ctx, `SELECT p.proconfig::pg_catalog.text FROM pg_catalog.pg_proc p
 JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'public' AND p.proname = $1`,
			dialect.RecordingFrameReleaseFn).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored != `{"search_path=pg_catalog, pg_temp"}` {
			t.Fatalf("%s: the stored setting reads %s", when, stored)
		}
		if err := verifyRecordingPurgeAvailable(ctx, guardPGProbe(t, pg.App)); err != nil {
			t.Fatalf("%s: the release check refuses the routine db init installed: %v", when, err)
		}
		tx, err := guardPGProbe(t, pg.Owner).BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback() //nolint:errcheck
		if err := verifyReservedRecordingPurge(ctx, tx, dia); err != nil {
			t.Fatalf("%s: the first-boot check refuses the routine db init installed: %v", when, err)
		}
	}
	check("after db init")
	if status, err := provisionRecordingPurge(ctx, super, super, app, owner); err != nil || !strings.HasPrefix(status, "provisioned: ") {
		t.Fatalf("db init re-run = %q, %v", status, err)
	}
	check("after a db init re-run")
}
