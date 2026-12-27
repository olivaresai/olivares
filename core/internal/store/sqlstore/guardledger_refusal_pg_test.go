// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

// TestPostgresBootTerminatedDuringV7CheckNotGuardRefusal reproduces the B1 failover
// regression against a real PostgreSQL instance: while a node boots and runs the
// tracked-v7 preflight check inside withMigrationLock, its PostgreSQL backend is
// terminated. The resulting error must NOT be classified as a permanent guard boot
// refusal (so the binary exits 1 and systemd retries), and the subsequent boot must
// succeed cleanly.
func TestPostgresBootTerminatedDuringV7CheckNotGuardRefusal(t *testing.T) {
	cfg, owner, _ := accessEvidencePGStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), postgresBootBudget)
	defer cancel()

	// Seed a healthy migrated PostgreSQL store first.
	st, err := Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("seed Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("seed Close: %v", err)
	}

	// Lock olivares_guard_inventory_events exclusively on a separate connection so the
	// next Open passes bootGuardCensus and withMigrationLock, enters
	// guardAdmissionVerifyCompletedV7History -> verifyGuardCompletedV7History, and blocks
	// right on its read of olivares_guard_inventory_events.
	blocker, err := sql.Open("pgx", cfg.OwnerDSN)
	if err != nil {
		t.Fatalf("open blocker pool: %v", err)
	}
	defer blocker.Close()

	tx, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("blocker begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "LOCK TABLE "+guardInventoryEventsTable+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("lock %s: %v", guardInventoryEventsTable, err)
	}

	openErrCh := make(chan error, 1)
	go func() {
		s, oerr := Open(ctx, cfg, nil)
		if s != nil {
			_ = s.Close()
		}
		openErrCh <- oerr
	}()

	// Wait until the booting node's migration backend is blocked waiting for a lock on
	// olivares_guard_inventory_events inside the v7 check, then terminate that exact
	// backend and release our lock.
	var victimPID int64
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		err := owner.QueryRowContext(ctx, `
			SELECT l.pid
			FROM pg_catalog.pg_locks l
			JOIN pg_catalog.pg_class c ON c.oid = l.relation
			WHERE c.relname = 'olivares_guard_inventory_events'
			  AND NOT l.granted
			LIMIT 1`).Scan(&victimPID)
		if err == nil && victimPID > 0 {
			break
		}
		select {
		case oerr := <-openErrCh:
			t.Fatalf("Open returned before reaching v7 inventory read: %v", oerr)
		case <-time.After(25 * time.Millisecond):
		}
	}
	if victimPID == 0 {
		t.Fatal("timed out waiting for Open to block on olivares_guard_inventory_events during v7 check")
	}

	var terminated bool
	if err := owner.QueryRowContext(ctx, "SELECT pg_catalog.pg_terminate_backend($1, 5000)", victimPID).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("terminate backend %d: terminated=%t err=%v", victimPID, terminated, err)
	}
	_ = tx.Rollback()

	openErr := <-openErrCh
	if openErr == nil {
		t.Fatal("Open succeeded after its migration backend was terminated during v7 check")
	}
	if !strings.Contains(openErr.Error(), "preflight core v7 guard witness") {
		t.Fatalf("Open error did not come from v7 preflight check: %v", openErr)
	}
	if IsGuardBootRefusal(openErr) {
		t.Fatalf("IsGuardBootRefusal = true after backend termination during v7 check (would exit 15 instead of 1): %v", openErr)
	}

	// Prove a subsequent restart recovers cleanly.
	recovered, err := Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("restart Open after termination: %v", err)
	}
	_ = recovered.Close()
}

// TestPostgresEditionCrossedHistoricalGateReadTerminatedNotGuardRefusal reproduces the
// reviewer's B1a+B1b scenario on real PostgreSQL 16: a store that has crossed an edition
// (1>2>5) reboots, its migration backend is terminated while reading the historical gate
// tuple (olivares_guard_gate_events inside guardAdmissionVerifyHistoricalGatePath), and
// Open must return a restartable error (IsGuardBootRefusal == false -> exit 1), followed
// by a clean restart.
func TestPostgresEditionCrossedHistoricalGateReadTerminatedNotGuardRefusal(t *testing.T) {
	cfg, owner, dia := accessEvidencePGStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), postgresBootBudget)
	defer cancel()

	graph := accessEvidenceCoreOnlyGraph(t)
	edition1, _ := graph.node(1)
	edition5, _ := graph.node(5)

	// Build a real PostgreSQL 16 store whose durable history crossed editions 1 -> 2 -> 5.
	st, err := Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("seed Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("seed Close: %v", err)
	}
	rewindPostgresToK2(t, owner, dia, edition1.Manifest)
	upgraded, err := Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("edition-crossing Open (1->2->5): %v", err)
	}
	if err := upgraded.Close(); err != nil {
		t.Fatalf("upgraded Close: %v", err)
	}
	hist, err := verifyGuardEditionHistory(ctx, owner, dia, edition5.Manifest)
	if err != nil || hist.Kind != guardEditionHistoryTransitioned || hist.Path != "1>2>5" {
		t.Fatalf("expected transitioned 1>2>5 history, got (%+v, %v)", hist, err)
	}

	// Lock olivares_guard_gate_events exclusively so the next Open passes bootGuardCensus
	// and inventory verification, enters guardAdmissionVerifyHistoricalGatePath ->
	// verifyGuardGateTuple, and blocks on reading olivares_guard_gate_events.
	blocker, err := sql.Open("pgx", cfg.OwnerDSN)
	if err != nil {
		t.Fatalf("open blocker pool: %v", err)
	}
	defer blocker.Close()

	tx, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("blocker begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "LOCK TABLE "+guardGateEventsTable+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("lock %s: %v", guardGateEventsTable, err)
	}

	openErrCh := make(chan error, 1)
	go func() {
		s, oerr := Open(ctx, cfg, nil)
		if s != nil {
			_ = s.Close()
		}
		openErrCh <- oerr
	}()

	var victimPID int64
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		err := owner.QueryRowContext(ctx, `
			SELECT l.pid
			FROM pg_catalog.pg_locks l
			JOIN pg_catalog.pg_class c ON c.oid = l.relation
			WHERE c.relname = 'olivares_guard_gate_events'
			  AND NOT l.granted
			LIMIT 1`).Scan(&victimPID)
		if err == nil && victimPID > 0 {
			break
		}
		select {
		case oerr := <-openErrCh:
			t.Fatalf("Open returned before reaching historical gate read: %v", oerr)
		case <-time.After(25 * time.Millisecond):
		}
	}
	if victimPID == 0 {
		t.Fatal("timed out waiting for Open to block on olivares_guard_gate_events during historical gate read")
	}

	var terminated bool
	if err := owner.QueryRowContext(ctx, "SELECT pg_catalog.pg_terminate_backend($1, 5000)", victimPID).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("terminate backend %d: terminated=%t err=%v", victimPID, terminated, err)
	}
	_ = tx.Rollback()

	openErr := <-openErrCh
	if openErr == nil {
		t.Fatal("Open succeeded after its backend was terminated during historical gate read")
	}
	if IsGuardBootRefusal(openErr) {
		t.Fatalf("IsGuardBootRefusal = true after backend termination during historical gate read (would exit 15 instead of 1): %v", openErr)
	}

	recovered, err := Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("restart Open after termination: %v", err)
	}
	_ = recovered.Close()

	// Also exercise commercial_admission_plane.go:451 (guardAdmissionVerifyHistoricalGates)
	// directly against this real edition-crossed PostgreSQL 16 database while its backend
	// is terminated on olivares_guard_gate_events.
	admGraph, err := guardAdmissionGraphFor(edition5.Manifest)
	if err != nil {
		t.Fatalf("guardAdmissionGraphFor: %v", err)
	}
	readerPool, err := sql.Open("pgx", cfg.OwnerDSN)
	if err != nil {
		t.Fatalf("open reader pool: %v", err)
	}
	defer readerPool.Close()
	readerConn, err := readerPool.Conn(ctx)
	if err != nil {
		t.Fatalf("reader conn: %v", err)
	}
	defer readerConn.Close()

	tx2, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("blocker begin 2: %v", err)
	}
	defer func() { _ = tx2.Rollback() }()
	if _, err := tx2.ExecContext(ctx, "LOCK TABLE "+guardGateEventsTable+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("lock %s (2): %v", guardGateEventsTable, err)
	}

	gateErrCh := make(chan error, 1)
	go func() {
		gateErrCh <- guardAdmissionVerifyHistoricalGates(ctx, readerConn, dia, admGraph, edition5.Manifest.CodeEpoch, hist.Path, hist.Revision, hist.Retained, true)
	}()

	var victimPID2 int64
	deadline2 := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline2) {
		err := owner.QueryRowContext(ctx, `
			SELECT l.pid
			FROM pg_catalog.pg_locks l
			JOIN pg_catalog.pg_class c ON c.oid = l.relation
			WHERE c.relname = 'olivares_guard_gate_events'
			  AND NOT l.granted
			LIMIT 1`).Scan(&victimPID2)
		if err == nil && victimPID2 > 0 {
			break
		}
		select {
		case gerr := <-gateErrCh:
			t.Fatalf("guardAdmissionVerifyHistoricalGates returned before blocking: %v", gerr)
		case <-time.After(25 * time.Millisecond):
		}
	}
	if victimPID2 == 0 {
		t.Fatal("timed out waiting for guardAdmissionVerifyHistoricalGates to block on olivares_guard_gate_events")
	}
	var terminated2 bool
	if err := owner.QueryRowContext(ctx, "SELECT pg_catalog.pg_terminate_backend($1, 5000)", victimPID2).Scan(&terminated2); err != nil || !terminated2 {
		t.Fatalf("terminate backend %d: terminated=%t err=%v", victimPID2, terminated2, err)
	}
	_ = tx2.Rollback()

	gateErr := <-gateErrCh
	if gateErr == nil {
		t.Fatal("guardAdmissionVerifyHistoricalGates succeeded after backend termination")
	}
	if IsGuardBootRefusal(gateErr) {
		t.Fatalf("IsGuardBootRefusal = true after backend termination in guardAdmissionVerifyHistoricalGates (would exit 15 instead of 1): %v", gateErr)
	}
}
