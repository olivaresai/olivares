// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The offline boot of olivares dr (backup, verify, restore, drill) reads a store's exact ledger
// tip. On a licensed paid build it must not write to the ledger first: arming the licensed
// defaults or recording a secret use would move the tip the bundle or the restore checks.

func TestDRBootSkipsActivationServiceSideEffects(t *testing.T) {
	dir := t.TempDir()
	seedDataDir(t, dir)

	orig := thisEdition.activationService
	t.Cleanup(func() { thisEdition.activationService = orig })

	called := false
	thisEdition.activationService = func(_ string, _ store.Store, _ string, _ *slog.Logger) api.ActivationService {
		called = true
		return nil
	}

	eng, err := drBoot(t.Context(), drFlags{dataDir: dir, engineKind: "sqlite"})
	if err != nil {
		t.Fatalf("drBoot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	if called {
		t.Fatal("drBoot invoked activationService during offline DR verification boot; paid defaults would advance the system ledger tip before RestoreVerify")
	}
}

func TestDRBootDoesNotRecordSecretUseRefusalInSystemLedger(t *testing.T) {
	dir := t.TempDir()
	seedDataDir(t, dir)

	// Record the SystemTenantID ledger head before drBoot runs with licensed
	// secret-use recording eligible and a module dependency probing a missing secret.
	stBefore, err := drBoot(t.Context(), drFlags{dataDir: dir, engineKind: "sqlite"})
	if err != nil {
		t.Fatalf("initial drBoot: %v", err)
	}
	var seqBefore int64
	if err := stBefore.store.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		head, _, herr := sc.Audit().Head(t.Context())
		seqBefore = head.Seq
		return herr
	}); err != nil {
		_ = stBefore.Close()
		t.Fatalf("read head before: %v", err)
	}
	_ = stBefore.Close()

	origGrant := thisEdition.grantEdition
	origBind := thisEdition.bindModuleDependencies
	t.Cleanup(func() {
		thisEdition.grantEdition = origGrant
		thisEdition.bindModuleDependencies = origBind
	})
	thisEdition.grantEdition = func() string { return license.EditionBusiness }
	thisEdition.bindModuleDependencies = func(ctx context.Context, _ EditionConfig, _ []api.Module, deps EditionDependencies, _ *slog.Logger) ([]io.Closer, error) {
		if deps.SecretStore != nil {
			_, _ = deps.SecretStore.Resolve(ctx, auth.GlobalSecretScope, "session-cockpit.local-node")
		}
		return nil, nil
	}

	eng, err := drBoot(t.Context(), drFlags{dataDir: dir, engineKind: "sqlite"})
	if err != nil {
		t.Fatalf("drBoot with licensed dependency probe: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	var seqAfter int64
	if err := eng.store.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		head, _, herr := sc.Audit().Head(t.Context())
		seqAfter = head.Seq
		return herr
	}); err != nil {
		t.Fatalf("read head after: %v", err)
	}
	if seqAfter != seqBefore {
		t.Fatalf("drBoot advanced SystemTenantID ledger seq from %d to %d during licensed secret probe; RestoreVerify would fail exact tip match", seqBefore, seqAfter)
	}
}

// Leaving secret reads unrecorded is the DR boot's alone: a read-only boot (the one audit verify
// and the upgrade's folder precheck run) that reads a secret leaves its record in the ledger.
func TestAReadOnlyBootRecordsTheSecretItReads(t *testing.T) {
	dir := t.TempDir()
	seedDataDir(t, dir)
	readOnly := func() (*engine, error) {
		return boot(t.Context(), bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", ReadOnly: true, NoIngest: true})
	}
	head := func(eng *engine) int64 {
		t.Helper()
		var seq int64
		if err := eng.store.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
			h, _, herr := sc.Audit().Head(t.Context())
			seq = h.Seq
			return herr
		}); err != nil {
			t.Fatalf("read the ledger head: %v", err)
		}
		return seq
	}
	before, err := readOnly()
	if err != nil {
		t.Fatalf("read-only boot: %v", err)
	}
	seqBefore := head(before)
	_ = before.Close()

	origGrant := thisEdition.grantEdition
	origBind := thisEdition.bindModuleDependencies
	t.Cleanup(func() {
		thisEdition.grantEdition = origGrant
		thisEdition.bindModuleDependencies = origBind
	})
	thisEdition.grantEdition = func() string { return license.EditionBusiness }
	thisEdition.bindModuleDependencies = func(ctx context.Context, _ EditionConfig, _ []api.Module, deps EditionDependencies, _ *slog.Logger) ([]io.Closer, error) {
		if deps.SecretStore != nil {
			_, _ = deps.SecretStore.Resolve(ctx, auth.GlobalSecretScope, "session-cockpit.local-node")
		}
		return nil, nil
	}
	eng, err := readOnly()
	if err != nil {
		t.Fatalf("read-only boot with a licensed dependency reading a secret: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if seqAfter := head(eng); seqAfter == seqBefore {
		t.Fatalf("a read-only boot read a secret and left no record: the system ledger stayed at seq %d", seqBefore)
	}
}
