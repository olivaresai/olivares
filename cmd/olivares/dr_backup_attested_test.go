// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
)

// A fresh server's backup, restored on a clean server, made
// `audit verify --strict` exit 8 there: the checkpoint scheduler had not fired on
// the source yet, so the bundle carried no signed checkpoint. A server's backup now
// signs one per tenant before its snapshot, so the restored ledger is attested by
// the server it came from and the documented check answers 0.
func TestFreshServerBackupRestoredElsewherePassesStrictAuditVerify(t *testing.T) {
	// The restore compares the bundle's engine version with the binary's.
	previous := version
	version = "1.10.1"
	t.Cleanup(func() { version = previous })
	ctx := context.Background()
	const passphrase = "attested backup passphrase"
	cfg := bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Logger: slog.Default(), Version: version}
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	if _, err := eng.authr.BootstrapSuperadmin(ctx, demoEmail, demoPassword); err != nil {
		_ = eng.Close()
		t.Fatalf("bootstrap superadmin: %v", err)
	}
	handler := eng.api.Handler()
	bundle := consoleBackupBundle(t, handler, consoleLogin(t, handler), passphrase)
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	bundlePath := filepath.Join(t.TempDir(), "fresh.drbundle")
	if err := os.WriteFile(bundlePath, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte(passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, err := dr.ExtractBundle(bytes.NewReader(bundle), t.TempDir())
	if err != nil {
		t.Fatalf("read the bundle's manifest: %v", err)
	}

	target := t.TempDir()
	prepareCompositionTestBoot(t)
	if out, err := runCLI(t, "dr", "restore", "--in", bundlePath, "--data-dir", target, "--passphrase-file", passFile); err != nil {
		t.Fatalf("restore on a clean server: %v\n%s", err, out)
	}

	verified := 0
	for _, tip := range m.Tenants {
		if tip.HeadSeq == 0 {
			continue // an empty chain has nothing to attest
		}
		if tip.Checkpoints == 0 {
			t.Errorf("the bundle carries no signed checkpoint for tenant %s (head %d)", tip.Tenant, tip.HeadSeq)
		}
		prepareCompositionTestBoot(t)
		out, err := runCLI(t, "audit", "verify", "--strict", "--data-dir", target, "--tenant", tip.Tenant)
		if err != nil {
			t.Errorf("audit verify --strict on the restored server, tenant %s: exit %d: %v\n%s", tip.Tenant, exitcode.From(err), err, out)
		}
		verified++
	}
	if verified == 0 {
		t.Fatalf("the bundle names no tenant with events to verify: %+v", m.Tenants)
	}
}
