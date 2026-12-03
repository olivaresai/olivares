// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/webaddr"
)

// estateWithAdministrator seeds dir as a server whose setup is complete: its store holds
// the first administrator and no setup token is on disk.
func estateWithAdministrator(t *testing.T, dir string) {
	t.Helper()
	seedDataDir(t, dir)
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	if _, _, err := auth.NewAuthenticator(eng.store, nil).BootstrapSuperadminOwning(ctx, "emma@larkspur.example", "a long enough password", ""); err != nil {
		_ = eng.Close()
		t.Fatalf("first administrator: %v", err)
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		_ = eng.Close()
		t.Fatalf("checkpoint: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "setup.token")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func recordConsole(t *testing.T, dir string) {
	t.Helper()
	addr := resolveConsoleAddress(webaddr.Address{}, ":8443", false).withPlan(webAuthnPlan{Source: "per-request"})
	if err := writeConsoleState(dir, newConsoleState(addr, ":8443", ":8444", false)); err != nil {
		t.Fatalf("writeConsoleState: %v", err)
	}
}

func mintLeftoverToken(t *testing.T, dir string) []byte {
	t.Helper()
	if _, created, err := secure.NewSetupToken(filepath.Join(dir, "setup.token")).Ensure(); err != nil || !created {
		t.Fatalf("mint the leftover setup token: created=%v err=%v", created, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "setup.token"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// first-boot reads setup's state from the accounts in the store, the truth the engine's
// POST /v1/setup reads, not from the presence of setup.token: with an administrator in the
// store and a token left on disk it reports setup complete and refuses to mint another.
func TestFirstBootReadsTheAccountsNotTheTokenFile(t *testing.T) {
	dir := t.TempDir()
	recordConsole(t, dir)
	estateWithAdministrator(t, dir)
	before := mintLeftoverToken(t, dir)

	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("first-boot: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Setup is COMPLETE") || strings.Contains(out.String(), "PENDING") {
		t.Fatalf("first-boot with an administrator in the store and a token on disk:\n%s", out.String())
	}

	out.Reset()
	err := runFirstBoot(&out, dir, true)
	if err == nil || exitcode.From(err) != exitcode.Err {
		t.Fatalf("--new-token with an administrator in the store = %v, want the refusal", err)
	}
	if !strings.Contains(out.String(), "--new-token was refused") {
		t.Fatalf("--new-token did not say it was refused:\n%s", out.String())
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "setup.token")); !bytes.Equal(after, before) {
		t.Fatal("--new-token minted a token while an administrator exists")
	}
}

// A fresh install still works: a store with no account and a token on disk is setup
// pending, and the token is the way in.
func TestFirstBootOfAFreshInstallIsPending(t *testing.T) {
	dir := t.TempDir()
	recordConsole(t, dir)
	seedDataDir(t, dir)
	mintLeftoverToken(t, dir)
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("first-boot: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Setup is PENDING") {
		t.Fatalf("first-boot of a fresh install:\n%s", out.String())
	}
}

// The restore how-to installs the package on the new machine first, whose engine mints
// its own setup token at its first start. Restoring the backed-up server onto it brings
// the administrators back, so the restore retires that token, records it in the restore's
// audit record, and first-boot then reports the backed-up server's state: complete.
func TestDRRestoreOntoAReplacementMachineRetiresItsSetupToken(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	t.Setenv(envExecutionEnvironmentID, "")
	src := filepath.Join(t.TempDir(), "first-server")
	estateWithAdministrator(t, src)
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	dst := filepath.Join(t.TempDir(), "replacement")
	seedDataDir(t, dst)
	mintLeftoverToken(t, dst)
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
		"--force", "--operator", "Daniel Brooks", "--reason", "restore onto the replacement machine")
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dst, "setup.token")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the replacement machine's setup token survived the restore (stat: %v)\n%s", err, out)
	}
	if !strings.Contains(out, "setup token") {
		t.Fatalf("the restore does not say what it did with the setup token:\n%s", out)
	}

	db, err := sql.Open("sqlite", filepath.Join(dst, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var meta string
	if err := db.QueryRow(`SELECT meta FROM audit_events WHERE action = ?`, drRestoreDeclarationAction).Scan(&meta); err != nil {
		t.Fatalf("read the restore record: %v", err)
	}
	if !strings.Contains(meta, `"setup_token":"retired"`) {
		t.Fatalf("the restore record does not say the setup token was retired:\n%s", meta)
	}

	recordConsole(t, dst)
	var report bytes.Buffer
	if err := runFirstBoot(&report, dst, false); err != nil {
		t.Fatalf("first-boot after the restore: %v\n%s", err, report.String())
	}
	if !strings.Contains(report.String(), "Setup is COMPLETE") {
		t.Fatalf("first-boot after the restore:\n%s", report.String())
	}
}
