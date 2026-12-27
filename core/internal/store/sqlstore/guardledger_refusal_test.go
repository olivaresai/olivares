// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/store"
)

type sqliteCodedErr struct {
	code int
	msg  string
}

func (e sqliteCodedErr) Error() string { return e.msg }
func (e sqliteCodedErr) Code() int     { return e.code }

type failingGuardQuerier struct {
	err error
}

func (f failingGuardQuerier) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, f.err
}

func (f failingGuardQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, f.err
}

func (f failingGuardQuerier) QueryRowContext(context.Context, string, ...any) *sql.Row {
	// Return a *sql.Row that surfaces an error on Scan by running against a closed DB is avoided;
	// guard edition queries hit QueryContext first. Keep QueryRowContext nil-safe only if needed.
	return nil
}

func TestIsGuardBootRefusal(t *testing.T) {
	t.Parallel()

	nonRestartable := []struct {
		name string
		err  error
	}{
		{"ErrGuardControlPlaneBootstrapInconsistent", ErrGuardControlPlaneBootstrapInconsistent},
		{"ErrGuardReceiptConflict", ErrGuardReceiptConflict},
		{"ErrGuardBootstrapFunctionDivergent", ErrGuardBootstrapFunctionDivergent},
		{"ErrGuardManifestDrift", ErrGuardManifestDrift},
		{"ErrGuardManifestAhead", ErrGuardManifestAhead},
		{"ErrGuardFormatAhead", ErrGuardFormatAhead},
		{"ErrGuardUnsupportedPostgresMajor", ErrGuardUnsupportedPostgresMajor},
		{"ErrGuardGateChainBroken", ErrGuardGateChainBroken},
		{"ErrGuardGateBlocked", ErrGuardGateBlocked},
		{"ErrGuardInventoryUnsupported", ErrGuardInventoryUnsupported},
		{"ErrGuardGateIllegalTransition", ErrGuardGateIllegalTransition},
		{"ErrGuardControlPlaneShapeDivergent", ErrGuardControlPlaneShapeDivergent},
		{"ErrGuardBootstrapReceiptsInvalid", ErrGuardBootstrapReceiptsInvalid},
		{"ErrGuardManifestNoEdge", ErrGuardManifestNoEdge},
	}

	for _, tc := range nonRestartable {
		if !IsGuardBootRefusal(tc.err) {
			t.Errorf("IsGuardBootRefusal(%s) = false, want true", tc.name)
		}
		wrapped := fmt.Errorf("open store: %w", tc.err)
		if !IsGuardBootRefusal(wrapped) {
			t.Errorf("IsGuardBootRefusal(wrapped %s) = false, want true", tc.name)
		}
	}

	transientErrors := []struct {
		name string
		err  error
	}{
		{"ErrGuardReceiptLedgerUnavailable", ErrGuardReceiptLedgerUnavailable},
		{"context.Canceled", context.Canceled},
		{"context.DeadlineExceeded", context.DeadlineExceeded},
		{"sql.ErrConnDone", sql.ErrConnDone},
		{"driver.ErrBadConn", driver.ErrBadConn},
		{"pgconn.ErrConnClosed", pgconn.ErrConnClosed},
		{"pg 08006 connection_failure", &pgconn.PgError{Code: "08006", Message: "connection failure"}},
		{"pg 57P01 admin_shutdown", &pgconn.PgError{Code: "57P01", Message: "terminating connection due to administrator command"}},
		{"net.OpError", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}},
	}

	for _, tc := range transientErrors {
		if IsGuardBootRefusal(tc.err) {
			t.Errorf("IsGuardBootRefusal(%s) = true, want false", tc.name)
		}
		if IsGuardBootRefusal(fmt.Errorf("open store: %w", tc.err)) {
			t.Errorf("IsGuardBootRefusal(wrapped %s) = true, want false", tc.name)
		}
		// B1: a permanent sentinel joined or wrapped with a transient read/connection
		// error must stay restartable (exit 1), never exit 15.
		joined := errors.Join(ErrGuardManifestNoEdge, tc.err)
		if IsGuardBootRefusal(joined) {
			t.Errorf("IsGuardBootRefusal(Join(ErrGuardManifestNoEdge, %s)) = true, want false", tc.name)
		}
		multiWrap := fmt.Errorf("%w: %w", ErrGuardInventoryUnsupported, tc.err)
		if IsGuardBootRefusal(multiWrap) {
			t.Errorf("IsGuardBootRefusal(Wrap(ErrGuardInventoryUnsupported, %s)) = true, want false", tc.name)
		}
	}

	// 57P04 (database dropped) is NOT a pool reset; joined with a permanent sentinel it remains permanent.
	dropped := errors.Join(ErrGuardManifestNoEdge, &pgconn.PgError{Code: "57P04", Message: "database dropped"})
	if !IsGuardBootRefusal(dropped) {
		t.Error("IsGuardBootRefusal(Join(ErrGuardManifestNoEdge, pg 57P04)) = false, want true")
	}

	if IsGuardBootRefusal(errors.New("transient connection reset")) {
		t.Error("IsGuardBootRefusal(transient error) = true, want false")
	}
	if IsGuardBootRefusal(nil) {
		t.Error("IsGuardBootRefusal(nil) = true, want false")
	}
}

// TestGuardWalkReadErrorsAreNotPermanentRefusals proves B1: when database reads fail
// during lineage/edition/v7 walks, the returned error keeps the read failure in its
// chain and IsGuardBootRefusal returns false (so the binary exits 1 and systemd retries).
func TestGuardWalkReadErrorsAreNotPermanentRefusals(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dia, ok := dialect.New(store.EngineSQLite)
	if !ok {
		t.Fatal("sqlite dialect missing")
	}
	manifest := coreOnlyAccessEvidenceManifest(t)
	graph, err := guardEditionGraphFor(manifest)
	if err != nil {
		t.Fatal(err)
	}
	q := failingGuardQuerier{err: sql.ErrConnDone}

	t.Run("verifyGuardCompletedV7History", func(t *testing.T) {
		_, err := verifyGuardCompletedV7History(ctx, q, dia, manifest)
		if err == nil {
			t.Fatal("expected error from failing querier")
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on read failure, want false: %v", err)
		}
	})

	t.Run("guardAdmissionVerifyCompletedV7History", func(t *testing.T) {
		_, err := guardAdmissionVerifyCompletedV7History(ctx, q, dia, manifest)
		if err == nil {
			t.Fatal("expected error from failing querier")
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on read failure, want false: %v", err)
		}
	})

	t.Run("selectGuardEditionStanding", func(t *testing.T) {
		_, _, err := selectGuardEditionStanding(ctx, q, dia, graph)
		if err == nil {
			t.Fatal("expected error from failing querier")
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on read failure, want false: %v", err)
		}
	})

	t.Run("guardV7MigrationManifest", func(t *testing.T) {
		_, _, err := guardV7MigrationManifest(ctx, q, dia, manifest)
		if err == nil {
			t.Fatal("expected error from failing querier")
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on read failure, want false: %v", err)
		}
	})

	t.Run("verifyGuardHistoricalGatePath", func(t *testing.T) {
		path := guardEditionPath(fmt.Sprintf("%d", manifest.CodeEpoch))
		err := verifyGuardHistoricalGatePath(ctx, q, dia, graph, manifest.CodeEpoch, path, 0, [32]byte{}, false)
		if err == nil {
			t.Fatal("expected error from failing querier")
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on read failure, want false: %v", err)
		}
	})
}

// TestBootGuardCensusFailsOnTransientReadAndAcceptsMissingTable proves B2:
// bootGuardCensus falls back to the registry census ONLY when olivares_guard_receipts
// does not exist (fresh store or pre-v6/1.0.0-era store), and returns any other
// ErrGuardReceiptLedgerUnavailable so Community opening a Business directory on a
// transient read error never misclassifies it as ErrGuardBootstrapReceiptsInvalid (exit 15).
func TestBootGuardCensusFailsOnTransientReadAndAcceptsMissingTable(t *testing.T) {
	ctx := context.Background()
	reg := coreOnlyRegistry(t)
	registered := reg.appendOnlyTables()

	t.Run("fresh sqlite store without ledger table boots as before", func(t *testing.T) {
		cfg, db, dia := accessEvidenceSQLiteStore(t)
		got, _, _, err := bootGuardCensus(ctx, db, dia, registered)
		if err != nil {
			t.Fatalf("bootGuardCensus on fresh store: %v", err)
		}
		if len(got) != len(registered) {
			t.Fatalf("census len = %d, want %d", len(got), len(registered))
		}
		st, err := Open(ctx, cfg, nil)
		if err != nil {
			t.Fatalf("Open on fresh store: %v", err)
		}
		_ = st.Close()
	})

	t.Run("pre-v6 1.0.0-era sqlite store without ledger table boots as before", func(t *testing.T) {
		cfg, db, dia := accessEvidenceSQLiteStore(t)
		migrations := buildCoreMigrations(dia, coreDescriptors(), nil, nil)
		// Version 1 predates v6 (which introduces olivares_guard_receipts).
		if err := migrate.Apply(ctx, db, dia, coreTrackingTable, migrations[:1]); err != nil {
			t.Fatalf("apply v1 migration: %v", err)
		}
		got, _, _, err := bootGuardCensus(ctx, db, dia, registered)
		if err != nil {
			t.Fatalf("bootGuardCensus on pre-v6 store: %v", err)
		}
		if len(got) != len(registered) {
			t.Fatalf("census len = %d, want %d", len(got), len(registered))
		}
		st, err := Open(ctx, cfg, nil)
		if err != nil {
			t.Fatalf("Open on pre-v6 store: %v", err)
		}
		_ = st.Close()
	})

	t.Run("sqlite transient read error returns ErrGuardReceiptLedgerUnavailable", func(t *testing.T) {
		dia, _ := dialect.New(store.EngineSQLite)
		_, _, _, err := bootGuardCensus(ctx, failingGuardQuerier{err: sql.ErrConnDone}, dia, registered)
		if err == nil {
			t.Fatal("bootGuardCensus fell back to registry census on sql.ErrConnDone; want error")
		}
		if !errors.Is(err, ErrGuardReceiptLedgerUnavailable) {
			t.Fatalf("err = %v, want ErrGuardReceiptLedgerUnavailable", err)
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on transient census error, want false: %v", err)
		}
	})

	t.Run("postgres 42P01 missing table falls back, 57P01 returns error", func(t *testing.T) {
		dia, _ := dialect.New(store.EnginePostgres)
		got, _, _, err := bootGuardCensus(ctx, failingGuardQuerier{
			err: &pgconn.PgError{Code: "42P01", Message: `relation "olivares_guard_receipts" does not exist`},
		}, dia, registered)
		if err != nil {
			t.Fatalf("bootGuardCensus on PG 42P01: %v", err)
		}
		if len(got) != len(registered) {
			t.Fatalf("census len = %d, want %d", len(got), len(registered))
		}

		_, _, _, err = bootGuardCensus(ctx, failingGuardQuerier{
			err: &pgconn.PgError{Code: "57P01", Message: "terminating connection due to administrator command"},
		}, dia, registered)
		if err == nil {
			t.Fatal("bootGuardCensus fell back to registry census on PG 57P01; want error")
		}
		if !errors.Is(err, ErrGuardReceiptLedgerUnavailable) {
			t.Fatalf("err = %v, want ErrGuardReceiptLedgerUnavailable", err)
		}
		if IsGuardBootRefusal(err) {
			t.Fatalf("IsGuardBootRefusal = true on PG 57P01 census error, want false: %v", err)
		}
	})
}

// TestGuardHistoryChangedBetweenReadsIsNotPermanentRefusal proves m2: a concurrent
// change between two reads before pending-opened stays exit 1 (restartable).
func TestGuardHistoryChangedBetweenReadsIsNotPermanentRefusal(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg, db, dia := accessEvidenceSQLiteStore(t)
	st, err := Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_ = st.Close()

	manifest := coreOnlyAccessEvidenceManifest(t)
	// Pass a stale history claiming GateState == guardEditionGateAbsent and wrong revision
	// while the database already has a different state, so openOrVerifyGuardRollout's
	// locked re-read sees a change between reads before pending-opened.
	stale := guardEditionHistory{
		Kind:      guardEditionHistoryCurrentV9Completed,
		GateState: guardEditionGateAbsent,
		Revision:  999999,
	}
	_, _, _, err = openOrVerifyGuardRollout(ctx, db, dia, manifest, stale, nil, true)
	if err == nil {
		t.Fatal("openOrVerifyGuardRollout accepted a changed history")
	}
	if IsGuardBootRefusal(err) {
		t.Fatalf("IsGuardBootRefusal = true for concurrent history change before pending-opened, want false: %v", err)
	}
}

// TestIsGuardBootRefusalTransientTable proves B1b: every required transient error
// (driver EOF, PG SQLSTATEs, SQLite busy/locked/ioerr/full) keeps IsGuardBootRefusal
// false even when wrapped under a permanent guard sentinel OR joined behind an earlier
// non-transient *pgconn.PgError, while non-transient PG/SQLite errors stay permanent.
func TestIsGuardBootRefusalTransientTable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		cause         error
		wantPermanent bool
	}{
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF, false},
		{"io.EOF", io.EOF, false},
		{"pgconn.ErrConnClosed", pgconn.ErrConnClosed, false},
		{"driver.ErrBadConn", driver.ErrBadConn, false},
		{"sql.ErrConnDone", sql.ErrConnDone, false},
		{"context.Canceled", context.Canceled, false},
		{"context.DeadlineExceeded", context.DeadlineExceeded, false},
		{"ErrGuardReceiptLedgerUnavailable", ErrGuardReceiptLedgerUnavailable, false},
		{"net.Error timeout", &net.DNSError{Err: "i/o timeout", IsTimeout: true}, false},
		{"PG 08000 connection_exception", &pgconn.PgError{Code: "08000"}, false},
		{"PG 08006 connection_failure", &pgconn.PgError{Code: "08006"}, false},
		{"PG 40001 serialization_failure", &pgconn.PgError{Code: "40001"}, false},
		{"PG 40P01 deadlock_detected", &pgconn.PgError{Code: "40P01"}, false},
		{"PG 53100 disk_full", &pgconn.PgError{Code: "53100"}, false},
		{"PG 53200 out_of_memory", &pgconn.PgError{Code: "53200"}, false},
		{"PG 53300 too_many_connections", &pgconn.PgError{Code: "53300"}, false},
		{"PG 55P03 lock_not_available", &pgconn.PgError{Code: "55P03"}, false},
		{"PG 57014 query_canceled", &pgconn.PgError{Code: "57014"}, false},
		{"PG 57P01 admin_shutdown", &pgconn.PgError{Code: "57P01"}, false},
		{"PG 25006 read_only_sql_transaction", &pgconn.PgError{Code: "25006"}, false},
		{"PG 58000 system_error", &pgconn.PgError{Code: "58000"}, false},
		{"PG 58030 io_error", &pgconn.PgError{Code: "58030"}, false},
		{"SQLite code 5 SQLITE_BUSY", sqliteCodedErr{code: 5, msg: "busy"}, false},
		{"SQLite code 517 SQLITE_BUSY_SNAPSHOT", sqliteCodedErr{code: 517, msg: "busy snapshot"}, false},
		{"SQLite code 6 SQLITE_LOCKED", sqliteCodedErr{code: 6, msg: "locked"}, false},
		{"SQLite code 10 SQLITE_IOERR", sqliteCodedErr{code: 10, msg: "ioerr"}, false},
		{"SQLite code 266 SQLITE_IOERR_READ", sqliteCodedErr{code: 266, msg: "ioerr read"}, false},
		{"SQLite code 13 SQLITE_FULL", sqliteCodedErr{code: 13, msg: "full"}, false},
		{"SQLite text database is locked", errors.New("database is locked"), false},
		{"SQLite text database table is locked", errors.New("database table is locked"), false},
		{"SQLite text disk I/O error", errors.New("disk I/O error"), false},
		{"SQLite text database or disk is full", errors.New("database or disk is full"), false},
		// Non-transient errors under a permanent sentinel remain permanent (exit 15).
		{"PG 57P04 database_dropped stays permanent", &pgconn.PgError{Code: "57P04"}, true},
		{"PG 42P01 undefined_table stays permanent", &pgconn.PgError{Code: "42P01"}, true},
		{"SQLite code 19 SQLITE_CONSTRAINT stays permanent", sqliteCodedErr{code: 19, msg: "constraint"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := fmt.Errorf("%w: %w", ErrGuardManifestNoEdge, tc.cause)
			if got := IsGuardBootRefusal(wrapped); got != tc.wantPermanent {
				t.Errorf("IsGuardBootRefusal(wrapped %s) = %t, want %t", tc.name, got, tc.wantPermanent)
			}
			// Joined behind an earlier non-transient *pgconn.PgError (proves full tree walk,
			// not just the first PgError that errors.As stops at).
			joinedBehindPg := errors.Join(
				ErrGuardManifestNoEdge,
				&pgconn.PgError{Code: "42P01", Message: "earlier non-transient pg error"},
				tc.cause,
			)
			if got := IsGuardBootRefusal(joinedBehindPg); got != tc.wantPermanent {
				t.Errorf("IsGuardBootRefusal(joined-behind-PgError %s) = %t, want %t", tc.name, got, tc.wantPermanent)
			}
		})
	}
}

// TestGuardAdmissionHistoricalGateReadErrorStaysTransient proves B1a at
// commercial_admission_plane.go:451: a read failure in guardAdmissionVerifyHistoricalGates
// preserves its underlying cause so IsGuardBootRefusal returns false (exit 1).
func TestGuardAdmissionHistoricalGateReadErrorStaysTransient(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dia, _ := dialect.New(store.EnginePostgres)
	manifest, graph := guardAdmissionBusinessGraph(t)
	fixture := guardAdmissionCurrentFixture(t, manifest, graph)
	err := guardAdmissionVerifyHistoricalGates(
		ctx,
		failingGuardQuerier{err: io.ErrUnexpectedEOF},
		dia,
		graph,
		manifest.CodeEpoch,
		fixture.Path,
		1,
		[32]byte{},
		true,
	)
	if err == nil {
		t.Fatal("guardAdmissionVerifyHistoricalGates succeeded on failing querier")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("guardAdmissionVerifyHistoricalGates dropped cause (%v); want errors.Is(io.ErrUnexpectedEOF)", err)
	}
	if IsGuardBootRefusal(err) {
		t.Fatalf("IsGuardBootRefusal = true on historical gate EOF, want false: %v", err)
	}
}

// TestGuardPredecessorInventoryChangedBetweenReadsNotPermanentRefusal proves Minor 2 at
// guardplane.go:944 and commercial_admission_plane.go:53: predecessor inventory drift
// between classification and transition uses ErrGuardHistoryChanged and stays exit 1.
func TestGuardPredecessorInventoryChangedBetweenReadsNotPermanentRefusal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	graph := accessEvidenceCoreOnlyGraph(t)
	edge, err := graph.edge(2, 5)
	if err != nil {
		t.Fatalf("missing compiled edge 2 -> 5: %v", err)
	}
	// Seed a database standing at edition 2 inventory so verifyInventoryChain(edge.From)
	// succeeds, then pass a stale history with a mismatched Revision.
	ed2DB, ed2Dia := guardEmptyEditionSQLiteDB(t)
	variants, err := guardBootstrapReceiptVariants(edge.From)
	if err != nil {
		t.Fatalf("variants for epoch 2: %v", err)
	}
	var picked *guardBootstrapReceiptVariant
	for i := range variants {
		if variants[i].State == guardEditionReceiptsCurrent {
			picked = &variants[i]
			break
		}
	}
	if picked == nil {
		t.Fatal("no current variant for epoch 2")
	}
	seedGuardEditionVariant(t, ed2DB, ed2Dia, edge.From, picked.Path, picked.Receipts)
	staleHistory := guardEditionHistory{
		Kind:        guardEditionHistoryPredecessorV7,
		ParentEpoch: edge.From.CodeEpoch,
		Revision:    999999,
	}

	t.Run("guardplane transitionGuardEditionInTx", func(t *testing.T) {
		tx, err := ed2DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		err = transitionGuardEditionInTx(ctx, tx, ed2Dia, edge.To, edge, staleHistory, nil, false)
		if err == nil {
			t.Fatal("transitionGuardEditionInTx accepted stale predecessor revision")
		}
		if !errors.Is(err, ErrGuardHistoryChanged) || IsGuardBootRefusal(err) {
			t.Fatalf("transitionGuardEditionInTx err = %v (IsGuardBootRefusal=%t), want ErrGuardHistoryChanged and false", err, IsGuardBootRefusal(err))
		}
	})

	t.Run("commercial_admission_plane guardAdmissionTransitionInTx", func(t *testing.T) {
		tx, err := ed2DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		err = guardAdmissionTransitionInTx(ctx, tx, ed2Dia, edge.To, edge, staleHistory, nil, false)
		if err == nil {
			t.Fatal("guardAdmissionTransitionInTx accepted stale predecessor revision")
		}
		if !errors.Is(err, ErrGuardHistoryChanged) || IsGuardBootRefusal(err) {
			t.Fatalf("guardAdmissionTransitionInTx err = %v (IsGuardBootRefusal=%t), want ErrGuardHistoryChanged and false", err, IsGuardBootRefusal(err))
		}
	})
}
