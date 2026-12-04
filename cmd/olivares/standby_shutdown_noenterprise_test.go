// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

// Two engines live in one process here. The licensed build keeps process-wide edition state, so its
// standby shutdown is proven in a process of its own, by TestDRBackupPostgresWhileAnEngineHoldsTheLeaderLock.
// TestAnEngineBesideAServingLeaderShutsDownWithoutError: an engine that boots beside a serving node is
// its standby, and its shutdown resigns an election it never won. That shutdown must return no error and
// log no ERROR line, through the store's close and through the edition's release, which resigns first:
// operators alarm on ERROR lines, and every command run beside a serving engine (a backup, a drill) ends
// with this shutdown.
func TestAnEngineBesideAServingLeaderShutsDownWithoutError(t *testing.T) {
	stampVersion(t)
	src := newPGSplitFixture(t, "standby_close", false)
	dataDir := t.TempDir()
	src.seed(t, dataDir)
	prepareCompositionTestBoot(t)
	cfg := bootConfig{
		DataDir: dataDir, Engine: "postgres",
		DSN: src.appDSN, OwnerDSN: src.ownerDSN, AdminDSN: src.adminDSN,
		Version: "test", NoIngest: true,
	}
	serving, err := boot(t.Context(), cfg)
	if err != nil {
		t.Fatalf("boot the serving node: %v", err)
	}
	defer func() { _ = serving.Close() }()
	if !serving.store.Leader().IsLeader() {
		t.Fatal("the serving node did not take the leader lock: the engine below would not be a standby")
	}
	standby, err := boot(t.Context(), cfg)
	if err != nil {
		t.Fatalf("boot the standby: %v", err)
	}
	if standby.store.Leader().IsLeader() {
		t.Fatal("the second engine leads beside a serving leader")
	}
	errs := captureErrorLogs(t)
	// The edition's release resigns before anything else closes, whatever the edition owns.
	if err := closeEditionResources([]io.Closer{io.NopCloser(nil)}, standby.store.Leader(), slog.Default()); err != nil {
		t.Errorf("the edition's release beside a serving leader: %v", err)
	}
	if err := standby.Close(); err != nil {
		t.Errorf("the standby's shutdown: %v", err)
	}
	if got := errs(); len(got) > 0 {
		t.Errorf("the standby's shutdown logged %d error(s): %s", len(got), strings.Join(got, " | "))
	}
}
