// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/secure/securetest"
	"github.com/olivaresai/olivares/core/store"
)

// TestEveryMintedFileSurvivesAPowerCut is the inventory of the files the engine mints once in
// its data directory and cannot mint again without loss: a key or an identity that something
// is sealed, signed or bound with from the moment it exists. Each is minted here as the engine
// mints it, and a power cut right after must leave it whole.
//
// The disk is modeled (securetest): only what the writer flushed is on it. On 1.0.5 a cut
// eight seconds after the first start left the four sealer keys at 0 bytes, and every secret
// sealed in those seconds was lost. Files the engine rewrites from other state
// (operator.token, the served certificate) are not here; the writers that were already
// durable with their own code (the DR recovery key, the communication keyrings, the license
// and its activation state, the next key of a rotation) have their own tests.
func TestEveryMintedFileSurvivesAPowerCut(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	aead := func(t *testing.T, path string) {
		if _, err := loadOrCreateAEADKey(path); err != nil {
			t.Fatal(err)
		}
	}
	signing := func(t *testing.T, path string) {
		if _, _, err := secure.LoadOrCreateSigningKey(path); err != nil {
			t.Fatal(err)
		}
	}
	localTLS := func(t *testing.T, path string) {
		dir := filepath.Dir(path)
		if _, _, err := secure.EnsureTLSCert(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		mint func(t *testing.T, path string)
	}{
		{dr.SecretStoreKeyFile, aead},
		{dr.TOTPSeedKeyFile, aead},
		{dr.SSOSecretKeyFile, aead},
		{dr.EventingSecretKeyFile, aead},
		{erasureTombstoneKeyFile, func(t *testing.T, path string) {
			if _, err := (&erasureTombstoneLog{dir: filepath.Dir(path)}).Key(); err != nil {
				t.Fatal(err)
			}
		}},
		{"audit-signing.key", signing},
		{"catalog-signing.key", signing},
		{"policy-signing.key", signing},
		{memoryPortabilityKeyFile, func(t *testing.T, path string) {
			if _, err := loadMemoryPortabilityKey(filepath.Dir(path)); err != nil {
				t.Fatal(err)
			}
		}},
		{executionEnvironmentFile, func(t *testing.T, path string) {
			if _, err := resolveExecutionEnvironmentRef(filepath.Dir(path), true, func(string) string { return "" }, quiet, true); err != nil {
				t.Fatal(err)
			}
		}},
		{"install-id", func(t *testing.T, path string) { resolveInstallID(filepath.Dir(path)) }},
		{"setup.token", func(t *testing.T, path string) {
			if _, _, err := secure.NewSetupToken(path).Ensure(); err != nil {
				t.Fatal(err)
			}
		}},
		{"tls.key", localTLS},
		{"tls.key.ca", localTLS},
		{"tls.crt.ca", localTLS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			disk := securetest.Watch(t)
			tc.mint(t, path)
			disk.MustSurvive(t, path)
		})
	}
}

// A restore puts back keys the engine cannot mint again: they are on the disk when
// `olivares dr restore` returns, or a power cut right after it takes them and everything the
// restored store holds sealed or signed under them.
func TestRestoredKeysSurviveAPowerCut(t *testing.T) {
	previous := version
	version = "1.10.1" // the restore compares the bundle's engine version with the binary's
	t.Cleanup(func() { version = previous })
	const passphrase = "power cut backup passphrase"
	src := seededAuditDataDir(t)
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: src, Engine: "sqlite", Version: version, Logger: discardLog()})
	if err != nil {
		t.Fatalf("boot the source: %v", err)
	}
	if _, err := eng.authr.BootstrapSuperadmin(context.Background(), demoEmail, demoPassword); err != nil {
		_ = eng.Close()
		t.Fatal(err)
	}
	handler := eng.api.Handler()
	bundle := consoleBackupBundle(t, handler, consoleLogin(t, handler), passphrase)
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	bundlePath := filepath.Join(t.TempDir(), "server.drbundle")
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(bundlePath, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(passFile, []byte(passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	disk := securetest.Watch(t)
	prepareCompositionTestBoot(t)
	if out, err := runCLI(t, "dr", "restore", "--in", bundlePath, "--data-dir", target, "--passphrase-file", passFile); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	keys, err := filepath.Glob(filepath.Join(target, "*.key"))
	if err != nil || len(keys) == 0 {
		t.Fatalf("no restored key in %s (%v)", target, err)
	}
	for _, k := range keys {
		disk.MustSurvive(t, k)
	}
}

// An in-place restore gives the staged store, keys, activation manifest and the marker of an
// erasure replay to run again their live names last: the files, names and bytes, are on the disk
// when it returns, or a power cut takes the store, a key or the reminder to erase with them.
func TestThePromotedFilesSurviveAPowerCut(t *testing.T) {
	dir, staging := t.TempDir(), t.TempDir()
	promoted := []string{"olivares.db", dr.TOTPSeedKeyFile, activationManifestFile, dr.ErasureReplayMarker}
	for _, name := range promoted {
		if err := os.WriteFile(filepath.Join(staging, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	disk := securetest.Watch(t)
	staged, err := dr.StageFiles(staging, dir, promotedNames(staging, &dr.Manifest{Keys: []dr.KeyRef{{Name: dr.TOTPSeedKeyFile}}}))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	if err := staged.Promote(); err != nil {
		t.Fatal(err)
	}
	for _, name := range promoted {
		disk.MustSurvive(t, filepath.Join(dir, name))
	}
}

// A key a start puts in place of one a power cut took (sealerkeys.go) is on the disk, bytes and
// name, before it is used, and the unusable file it set aside keeps its new name.
func TestAReplacedSealerKeySurvivesAPowerCut(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, dr.TOTPSeedKeyFile)
	if err := os.WriteFile(path, []byte("cut short"), 0o600); err != nil {
		t.Fatal(err)
	}
	disk := securetest.Watch(t)
	spec, _ := sealerKeySpecFor("totp")
	aside, err := replaceSealerKey(context.Background(), nil, spec, path, auth.Principal{})
	if err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, path)
	if present, _ := disk.AfterPowerCut(aside); !present {
		t.Fatalf("a power cut now loses the name of %s", aside)
	}
}

// A backup that reported success, and what a restore leaves for the next start to finish, are on
// the disk too: an empty bundle where the earlier one was, or a restored store with nothing that
// says its erasures are still to be applied, would lose data as the keys did.
func TestBackupAndRestoreMarkersSurviveAPowerCut(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "estate.drbundle")
	if err := os.WriteFile(out, []byte("the earlier bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	disk := securetest.Watch(t)
	f, commit, _, err := openBundleOutput(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("the new bundle"); err != nil {
		t.Fatal(err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, out)
	for name, mark := range map[string]func(string) error{
		dr.ErasureReplayMarker:    dr.MarkErasureReplay,
		dr.RestoredSessionsMarker: dr.MarkRestoredSessions,
	} {
		if err := mark(dir); err != nil {
			t.Fatal(err)
		}
		disk.MustSurvive(t, filepath.Join(dir, name))
	}
}

// The copy of the engine's binary an upgrade keeps to go back to is flushed before it has its name.
func TestTheUpgradeBackupIsFlushedBeforeItsName(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "olivares"), filepath.Join(dir, "olivares.bak-1")
	if err := os.WriteFile(src, []byte("the engine"), 0o755); err != nil {
		t.Fatal(err)
	}
	disk := securetest.Watch(t)
	if err := copyFilePreserve(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := secure.SyncDir(dir); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, dst)
}

// `quickstart --postgres` and `db init` make the passwords of the database's roles, and the files
// they write are the only copy: they are on the disk before a role is given one. The server here
// answers nothing, so the command stops exactly where it would have made the roles.
func TestThePostgresPasswordsSurviveAPowerCutBeforeTheRolesHaveThem(t *testing.T) {
	for _, split := range []bool{true, false} {
		dir := t.TempDir()
		disk := securetest.Watch(t)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, err := initPostgresConfig(ctx, dir, "postgres://postgres:unused@127.0.0.1:1/postgres?sslmode=disable", store.PgProvisionSpec{}, split)
		cancel()
		if err == nil || !strings.Contains(err.Error(), "provisioning failed") {
			t.Fatalf("want the provisioning to fail, got %v", err)
		}
		for _, role := range []string{"app", "owner"} {
			disk.MustSurvive(t, filepath.Join(dir, "postgres", role+".dsn"))
		}
		if present, _ := disk.AfterPowerCut(filepath.Join(dir, "postgres")); !present {
			t.Fatal("a power cut now loses the folder of the credentials")
		}
	}
}

// A key `olivares license keygen` writes, with or without --force, and the files a failed restore
// puts back, are on the disk when the command says so.
func TestOtherKeyWritersSurviveAPowerCut(t *testing.T) {
	dir := t.TempDir()
	disk := securetest.Watch(t)
	key := filepath.Join(dir, "license-signing.key")
	if err := writeKeyFile(key, []byte("a private key\n"), 0o600, false, "key material"); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, key)

	kept := filepath.Join(dir, dr.TOTPSeedKeyFile)
	if err := os.WriteFile(kept, []byte("the key before the restore"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := takeRestoreBefore(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("the bundle's key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := before.putBack("20261222T000000Z", dr.TreeRestoreReport{}); err != nil || !changed {
		t.Fatalf("put back: changed=%v, %v", changed, err)
	}
	if b, err := os.ReadFile(kept); err != nil || string(b) != "the key before the restore" {
		t.Fatalf("put back %q, %v", b, err)
	}
	disk.MustSurvive(t, kept)
}

// The binary an upgrade puts in place is on the disk before it takes the engine's name, so a power
// cut after the swap leaves the old binary or the new one, and the copy to go back to is whole.
func TestAnUpgradedBinarySurvivesAPowerCut(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "olivares")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho olivares 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	disk := securetest.Watch(t)
	kept, _, err := atomicSwap(target, []byte("#!/bin/sh\necho olivares 1.0.1\n"))
	if err != nil {
		t.Fatal(err)
	}
	// The names reach the disk with the filesystem's own journal: what must be there first is what
	// they name.
	if err := secure.SyncDir(dir); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, target)
	disk.MustSurvive(t, kept)
}
