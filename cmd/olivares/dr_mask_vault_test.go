// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// vaultBackup stores items in a person's vault, writes transcript into a tool's home, takes a
// CLI backup, restores it, and returns the data directory, the bundle and every restored
// file of the tools' homes.
func vaultBackup(t *testing.T, items map[string]auth.VaultItem, transcript string) (string, string, map[string][]byte) {
	t.Helper()
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	ctx := context.Background()
	src := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: src, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = o.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	for name, item := range items {
		if _, err := eng.secretStore.PutVault(ctx, person, tenant, auth.PersonalVaultPrefix+person.UserID.String()+"/"+name, item, ""); err != nil {
			t.Fatalf("store the vault item %s: %v", name, err)
		}
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(src, "profile-homes", "p1", "claude", ".claude", "projects", "-work")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "s.jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	restored := map[string][]byte{}
	if err := filepath.WalkDir(filepath.Join(dst, "profile-homes"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dst, path)
		restored[rel] = raw
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return src, bundle, restored
}

// A person's vault password, or an authenticator seed, that a tool printed alone (the person
// pasted it into a session) is in no byte a backup carries: a vault item is masked field by
// field, not only as the whole document it is stored as.
func TestABackupMasksAVaultPasswordAndSeedPrintedAlone(t *testing.T) {
	const password = "CanaryVaultPassword-2026!"
	const seed = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	_, _, restored := vaultBackup(t, map[string]auth.VaultItem{
		"bank": {Type: auth.VaultLogin, Username: "ana.lopez@acme.example", Password: password},
		"otp":  {Type: auth.VaultTOTP, TOTP: seed},
	}, `{"tool_result":"the password is `+password+`"}`+"\n"+`{"tool_result":"seed `+seed+`"}`+"\n")
	if len(restored) == 0 {
		t.Fatal("the bundle carries no file of the tools' homes: the case is not made")
	}
	for path, raw := range restored {
		for name, value := range map[string]string{"the vault password": password, "the authenticator seed": seed} {
			if bytes.Contains(raw, []byte(value)) {
				t.Errorf("the bundle carries %s in plain text in %s", name, path)
			}
		}
	}
}

// A stored value shorter than 8 characters cannot be masked without rewriting ordinary text:
// the backup's ledger entry and its manifest say how many it could not mask, so the operator
// knows how many the bundle may carry as they are.
func TestABackupCountsTheStoredValuesItCannotMask(t *testing.T) {
	src, bundle, _ := vaultBackup(t, map[string]auth.VaultItem{
		"pin": {Type: auth.VaultLogin, Username: "ana.lopez@acme.example", Password: "pin42"},
	}, `{"tool_result":"nothing to see"}`+"\n")
	entries := drBackupCreatedEntries(t, src)
	if len(entries) != 1 || entries[0]["secret_values_short"] != float64(1) {
		t.Fatalf("the backup's ledger entry = %v, want secret_values_short 1 (the vault item's short password)", entries)
	}
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil || !strings.Contains(out, `"secret_values_short": 1`) {
		t.Fatalf("the bundle's manifest does not count the value it could not mask (%v):\n%s", err, out)
	}
}
