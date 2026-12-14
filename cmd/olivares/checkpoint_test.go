// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestCheckpointerWritesVerifiableAnchor proves the scheduled-checkpoint fix
// (docs/SECURITY-HARDENING.md): a serve deployment produces a signed, verifiable tamper-evidence
// anchor without anyone running the CLI. Here the graceful-shutdown path (stop)
// writes the final checkpoint; VerifyCheckpoints then confirms it.
func TestCheckpointerWritesVerifiableAnchor(t *testing.T) {
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{
		DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.Default(), DemoSeed: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// A long interval means the ticker never fires during the test; stop() must
	// still write the final shutdown checkpoint.
	cp := startCheckpointer(eng.signer, eng.store, time.Hour, eng.log, eng.metrics)
	cp.stop(ctx)

	if eng.demoTenant.IsZero() {
		t.Fatal("demo tenant not seeded")
	}
	if err := eng.store.View(ctx, eng.demoTenant, func(sc store.Scope) error {
		cr, err := audit.VerifyCheckpoints(ctx, sc.Audit(), eng.signer.PublicKey())
		if err != nil {
			return err
		}
		if cr.Checkpoints < 1 {
			t.Fatalf("scheduler/shutdown wrote no checkpoint (checkpoints=%d)", cr.Checkpoints)
		}
		if !cr.OK {
			t.Fatalf("checkpoint did not verify: %s at seq %d", cr.Reason, cr.FirstBadSeq)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify checkpoints: %v", err)
	}
}

// TestCheckpointerDisabled: interval<=0 disables the scheduler and stop() is a
// no-op (no panic, no checkpoint), for deployments that drive checkpoints out of band.
func TestCheckpointerDisabled(t *testing.T) {
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.Default(), DemoSeed: true})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	cp := startCheckpointer(eng.signer, eng.store, 0, eng.log, eng.metrics)
	cp.stop(ctx) // must not panic or block

	_ = eng.store.View(ctx, eng.demoTenant, func(sc store.Scope) error {
		cr, err := audit.VerifyCheckpoints(ctx, sc.Audit(), eng.signer.PublicKey())
		if err != nil {
			return err
		}
		if cr.Checkpoints != 0 {
			t.Fatalf("disabled scheduler still wrote %d checkpoint(s)", cr.Checkpoints)
		}
		return nil
	})
}

// TestCheckpointerStopKeepsToItsBound: stop's context bounds the final checkpoint (serve passes
// finalCheckpointBound). When it has ended, stop returns at once and says so at WARN, and the
// shutdown goes on: the tip stays signed by the last checkpoint and the next start anchors it.
func TestCheckpointerStopKeepsToItsBound(t *testing.T) {
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.Default(), DemoSeed: true})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cp := startCheckpointer(eng.signer, eng.store, time.Hour, log, eng.metrics)
	ended, cancel := context.WithCancel(ctx)
	cancel()
	started := time.Now()
	cp.stop(ended)
	if elapsed := time.Since(started); elapsed > finalCheckpointBound {
		t.Errorf("stop took %s with its context already ended, beyond its %s bound", elapsed, finalCheckpointBound)
	}
	if !strings.Contains(logged.String(), "final audit checkpoint not written in time; the next start anchors the tip") {
		t.Errorf("stop did not warn that the final checkpoint was cut: %q", logged.String())
	}
}

// TestCheckpointerTriggerAnchorsWithoutWaitingForInterval proves that serve's startup
// trigger anchors existing chains immediately instead of leaving a restored or restarted
// server unattested for a full checkpoint interval.
func TestCheckpointerTriggerAnchorsWithoutWaitingForInterval(t *testing.T) {
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{
		DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.Default(), DemoSeed: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	cp := startCheckpointer(eng.signer, eng.store, time.Hour, eng.log, eng.metrics)
	defer func() {
		cp.cancelTick()
		close(cp.stopCh)
		<-cp.doneCh
	}()

	cp.trigger()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cp.lastSuccess.Load() != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cp.lastSuccess.Load() == 0 {
		t.Fatal("trigger() did not write an initial checkpoint within 5s")
	}
	if err := eng.store.View(ctx, eng.demoTenant, func(sc store.Scope) error {
		cr, err := audit.VerifyCheckpoints(ctx, sc.Audit(), eng.signer.PublicKey())
		if err != nil {
			return err
		}
		if !cr.OK || cr.Checkpoints < 1 || cr.LatestAttestedSeq < 1 {
			t.Fatalf("checkpoints after startup trigger = %+v, want OK with >=1 checkpoint", cr)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify checkpoints: %v", err)
	}
}

// TestCheckpointerAnchorSetupAttestsFreshSetupImmediately reproduces the real-use
// Business and Server pre-qualification defect where a clean install completed /setup
// and recorded events without restarting for less than an hour, leaving `olivares audit
// verify` reporting "unattested" ("no-checkpoints"). With serve's AfterSetupTenant hook
// wired to cp.anchorSetup, POST /v1/setup attests the new organization immediately.
func TestCheckpointerAnchorSetupAttestsFreshSetupImmediately(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		DataDir: dir, Engine: "sqlite", Version: "test", Logger: slog.Default(),
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	tok, _, err := eng.setupTok.Ensure()
	if err != nil {
		_ = eng.Close()
		t.Fatalf("setup token: %v", err)
	}

	cp := startCheckpointer(eng.signer, eng.store, time.Hour, eng.log, eng.metrics)
	eng.api.SetAfterSetupTenant(cp.anchorSetup)

	code, created, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/setup", "", "", map[string]any{
		"token":        tok,
		"email":        "emma.carter@larkspur.example",
		"password":     "fixture-setup-password-1!",
		"organization": "Larkspur",
	})
	if code != http.StatusCreated {
		_ = eng.Close()
		t.Fatalf("POST /v1/setup = %d %s", code, raw)
	}
	org, _ := created["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	if tenantID == "" {
		_ = eng.Close()
		t.Fatalf("setup response missing organization.tenant_id: %s", raw)
	}

	// Simulate post-setup activity (additional signed events before any periodic tick).
	if err := eng.store.Mutate(ctx, model.TenantID(tenantID), func(sc store.Scope) error {
		for i := 0; i < 5; i++ {
			if _, aerr := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: "emma.carter@larkspur.example", ActorKind: model.ActorUser,
				Action: "test.activity", TargetKind: "core.session",
			}); aerr != nil {
				return aerr
			}
		}
		return nil
	}); err != nil {
		_ = eng.Close()
		t.Fatalf("append post-setup events: %v", err)
	}

	// Verify live via store before any shutdown checkpoint runs.
	if err := eng.store.View(ctx, model.TenantID(tenantID), func(sc store.Scope) error {
		cr, verr := audit.VerifyCheckpoints(ctx, sc.Audit(), eng.signer.PublicKey())
		if verr != nil {
			return verr
		}
		if !cr.OK || cr.Checkpoints < 1 || cr.LatestAttestedSeq < 1 {
			t.Fatalf("checkpoints immediately after /v1/setup = %+v, want OK with >=1 checkpoint", cr)
		}
		return nil
	}); err != nil {
		_ = eng.Close()
		t.Fatalf("verify checkpoints: %v", err)
	}

	// Stop the ticker WITHOUT writing a shutdown checkpoint so `olivares audit verify --strict`
	// sees the exact ledger state of a running server that has never restarted.
	cp.cancelTick()
	close(cp.stopCh)
	<-cp.doneCh
	if err := eng.Close(); err != nil {
		t.Fatalf("close engine: %v", err)
	}

	cmd := newAuditCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"verify", "--tenant", tenantID, "--data-dir", dir, "--strict"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("olivares audit verify --strict after fresh /v1/setup failed: %v\n%s", err, out.String())
	}
	var report struct {
		Status      string `json:"status"`
		Checkpoints struct {
			Checkpoints       int   `json:"Checkpoints"`
			OK                bool  `json:"OK"`
			LatestAttestedSeq int64 `json:"LatestAttestedSeq"`
		} `json:"checkpoints"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("parse audit verify output: %v\n%s", err, out.String())
	}
	if report.Status != "ok" || !report.Checkpoints.OK || report.Checkpoints.Checkpoints < 1 || report.Checkpoints.LatestAttestedSeq < 1 {
		t.Fatalf("audit verify report = %+v, want status=ok with >=1 valid checkpoint", report)
	}
}

// TestCheckpointerDisabledSkipsSetupAnchor proves --checkpoint-interval=0 still writes no
// automatic checkpoints during /v1/setup or startup trigger.
func TestCheckpointerDisabledSkipsSetupAnchor(t *testing.T) {
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{
		DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.Default(),
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()
	tok, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatalf("setup token: %v", err)
	}

	cp := startCheckpointer(eng.signer, eng.store, 0, eng.log, eng.metrics)
	eng.api.SetAfterSetupTenant(cp.anchorSetup)
	cp.trigger()

	code, created, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/setup", "", "", map[string]any{
		"token":        tok,
		"email":        "root@disabled.example",
		"password":     "fixture-setup-password-1!",
		"organization": "Disabled",
	})
	if code != http.StatusCreated {
		t.Fatalf("POST /v1/setup = %d %s", code, raw)
	}
	org, _ := created["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	if err := eng.store.View(ctx, model.TenantID(tenantID), func(sc store.Scope) error {
		cr, verr := audit.VerifyCheckpoints(ctx, sc.Audit(), eng.signer.PublicKey())
		if verr != nil {
			return verr
		}
		if cr.Checkpoints != 0 || cr.Status() != audit.CheckpointStatusPending {
			t.Fatalf("disabled checkpointer wrote %+v, want 0 checkpoints (pending)", cr)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify checkpoints: %v", err)
	}
}
