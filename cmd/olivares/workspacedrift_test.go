// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestBuildModulesLeavesWorkspaceDriftGuardUnwiredIn104(t *testing.T) {
	dir := t.TempDir()
	priv, _, err := secure.LoadOrCreateSigningKey(filepath.Join(dir, "audit-signing.key"))
	if err != nil {
		t.Fatalf("load signing key: %v", err)
	}
	signer, err := audit.NewSigner(priv)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	set, err := buildModules(nil, signer, nil, nil, nil, nil, nil, sourcesConfig{}, EditionConfig{DataDir: dir}, dir, log)
	if err != nil {
		t.Fatalf("buildModules: %v", err)
	}
	if set.gov == nil {
		t.Fatalf("buildModules returned nil governance module")
	}
	if set.gov.HasWorkspaceDriftGuard() {
		t.Fatalf("expected buildModules to leave WorkspaceDriftGuard unwired in 1.0.4")
	}
}

func TestWorkspaceDriftGuardAdapterFailClosed(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tnt_wire_drift")
	guard := newWorkspaceDriftGuard()

	wsDir := t.TempDir()
	otherDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("write wsDir/app.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("write otherDir/app.txt: %v", err)
	}

	// Non-workspace approval is unbound.
	if raw, bound, rec, err := guard.CaptureBaseline(ctx, tenant, governance.ApprovalRequest{}); err != nil || bound || len(raw) != 0 || rec != nil {
		t.Fatalf("unbound approval = (len=%d, bound=%v, rec=%v, err=%v), want unbound nil", len(raw), bound, rec, err)
	}

	baselineJSON, bound, baseRec, err := guard.CaptureBaseline(ctx, tenant, governance.ApprovalRequest{
		WorkspaceDir: wsDir,
	})
	if err != nil || !bound || len(baselineJSON) == 0 || baseRec == nil || baseRec.Drifted {
		t.Fatalf("CaptureBaseline failed: bound=%v len=%d rec=%+v err=%v", bound, len(baselineJSON), baseRec, err)
	}

	// Clean verification with matching directory succeeds.
	okRec, err := guard.VerifyBeforeConsume(ctx, tenant, "appr-wire-1", wsDir, baselineJSON)
	if err != nil || okRec.Drifted || okRec.Outcome != sessions.DriftOutcomeVerifiedUnchanged {
		t.Fatalf("clean VerifyBeforeConsume failed: rec=%+v err=%v", okRec, err)
	}

	// Empty workspace directory must fail closed.
	emptyRec, err := guard.VerifyBeforeConsume(ctx, tenant, "appr-wire-1", "", baselineJSON)
	if err == nil || !emptyRec.Drifted || emptyRec.ErrorClass != sessions.DriftErrorClassSnapshotInvalid {
		t.Fatalf("empty workspaceDir must fail closed: rec=%+v err=%v", emptyRec, err)
	}

	// Mismatched workspace directory (even with identical file contents) must fail closed.
	mismatchRec, err := guard.VerifyBeforeConsume(ctx, tenant, "appr-wire-1", otherDir, baselineJSON)
	if err == nil || !mismatchRec.Drifted || mismatchRec.ErrorClass != sessions.DriftErrorClassSnapshotInvalid {
		t.Fatalf("mismatched workspaceDir must fail closed: rec=%+v err=%v", mismatchRec, err)
	}

	// Mutating workspace file must fail closed as drifted.
	if err := os.WriteFile(filepath.Join(wsDir, "app.txt"), []byte("v2-mutated\n"), 0o644); err != nil {
		t.Fatalf("mutate wsDir/app.txt: %v", err)
	}
	driftRec, err := guard.VerifyBeforeConsume(ctx, tenant, "appr-wire-1", wsDir, baselineJSON)
	if err == nil || !driftRec.Drifted || driftRec.ErrorClass != sessions.DriftErrorClassDrifted {
		t.Fatalf("drifted workspace must fail closed: rec=%+v err=%v", driftRec, err)
	}
}
