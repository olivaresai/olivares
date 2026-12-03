// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
)

// keyFingerprint is the manifest's fingerprint of the key file at path.
func keyFingerprint(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := dr.PubFingerprintFromSigningKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// TestDRBundleOfAnOperatorKeyEstateNamesTheKeyThatSignsIt is journey 1's backup and
// restore of an estate whose record IT signs with its own key. The package's
// first boot minted audit-signing.key in the data directory; the postgres-prod profile
// then gave the server OLIVARES_AUDIT_SIGNING_KEY_FILE, and every event is signed with
// that key. Every bundle carried the stale data-directory key and named it as the
// ledger's, so no restore verified, with the operator's key or without it.
//
// The bundle now names the key that signs the ledger and does not carry the stale one; a
// clean S2 given the same key restores and verifies, and S2 without it is told which key
// to give before anything is written.
func TestDRBundleOfAnOperatorKeyEstateNamesTheKeyThatSignsIt(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })

	src := t.TempDir()
	stale := filepath.Join(src, "audit-signing.key")
	if _, _, err := secure.LoadOrCreateSigningKey(stale); err != nil {
		t.Fatal(err)
	}
	operator := filepath.Join(t.TempDir(), "audit-operator.key")
	if _, _, err := secure.LoadOrCreateSigningKey(operator); err != nil {
		t.Fatal(err)
	}
	staleFP, operatorFP := keyFingerprint(t, stale), keyFingerprint(t, operator)
	t.Setenv(envAuditKeyFile, operator)
	seedDataDir(t, src)

	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if !strings.Contains(out, operatorFP) || !strings.Contains(out, envAuditKeyFile) {
		t.Errorf("backup does not say the bundle depends on the operator's key %s:\n%s", operatorFP, out)
	}
	out, err = runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if !strings.Contains(out, operatorFP) {
		t.Errorf("the manifest does not name the key that signs the ledger (%s):\n%s", operatorFP, out)
	}
	if strings.Contains(out, staleFP) {
		t.Errorf("the manifest still names the data directory's stale key %s:\n%s", staleFP, out)
	}

	// The DR drill and a clean S2, both given the operator's key: green.
	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify with the operator's key: %v\n%s", err, out)
	}
	s2 := t.TempDir()
	out, err = runDR(t, "restore", "--in", bundle, "--data-dir", s2, "--engine", "sqlite", "--passphrase-file", pf)
	if err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore on S2 with the operator's key: %v\n%s", err, out)
	}

	// S2 without it, and S2 with another key: refused before anything is written,
	// naming the key the ledger needs and how to give it.
	other := filepath.Join(t.TempDir(), "other.key")
	if _, _, err := secure.LoadOrCreateSigningKey(other); err != nil {
		t.Fatal(err)
	}
	for _, given := range []string{"", other} {
		t.Setenv(envAuditKeyFile, given)
		s2 := t.TempDir()
		out, err := runDR(t, "restore", "--in", bundle, "--data-dir", s2, "--engine", "sqlite", "--passphrase-file", pf)
		if err == nil || !strings.Contains(err.Error(), operatorFP) || !strings.Contains(err.Error(), envAuditKeyFile) {
			t.Fatalf("restore with %s=%q: want a refusal naming %s and the variable, got %v\n%s", envAuditKeyFile, given, operatorFP, err, out)
		}
		if _, serr := os.Stat(filepath.Join(s2, "olivares.db")); serr == nil {
			t.Fatalf("restore with %s=%q wrote the store before refusing", envAuditKeyFile, given)
		}
		if _, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err == nil || !strings.Contains(err.Error(), operatorFP) {
			t.Fatalf("verify with %s=%q: want a refusal naming %s, got %v", envAuditKeyFile, given, operatorFP, err)
		}
	}
}

// TestDRPostgresEstateSignedWithTheOperatorKeyRestoresOnACleanServer is the same journey
// row on PostgreSQL, as the postgres-prod profile installs it (owner/app/admin split): S's
// data directory keeps the key the package's first boot minted, the ledger is signed with
// the operator's key, and a clean S2 restores it given that key and refuses without it,
// before pg_restore touches the target.
func TestDRPostgresEstateSignedWithTheOperatorKeyRestoresOnACleanServer(t *testing.T) {
	stampVersion(t)
	src := newPGSplitFixture(t, "opsrc", true)
	dataDir := t.TempDir()
	if _, _, err := secure.LoadOrCreateSigningKey(filepath.Join(dataDir, "audit-signing.key")); err != nil {
		t.Fatal(err)
	}
	operator := filepath.Join(t.TempDir(), "audit-operator.key")
	if _, _, err := secure.LoadOrCreateSigningKey(operator); err != nil {
		t.Fatal(err)
	}
	operatorFP := keyFingerprint(t, operator)
	t.Setenv(envAuditKeyFile, operator)
	src.seed(t, dataDir)

	bundle := filepath.Join(t.TempDir(), "pg.drbundle")
	pf := passphraseFile(t)
	args := append([]string{"backup", "--data-dir", dataDir}, src.drArgs()...)
	args = append(args, "--pg-dump", src.bin("pg_dump"), "--out", bundle, "--passphrase-file", pf)
	if out, err := runDR(t, args...); err != nil {
		t.Fatalf("dr backup of an operator-key estate: %v\n%s", err, out)
	}

	restore := func(t *testing.T) (*pgSplitFixture, string, error) {
		dst := newPGSplitFixture(t, "opdst", true)
		rargs := append([]string{"restore", "--data-dir", t.TempDir()}, dst.drArgs()...)
		rargs = append(rargs, "--pg-restore", dst.bin("pg_restore"), "--in", bundle, "--passphrase-file", pf)
		out, err := runDR(t, rargs...)
		return dst, out, err
	}
	if _, out, err := restore(t); err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore on a clean S2 given the operator's key: %v\n%s", err, out)
	}

	t.Setenv(envAuditKeyFile, "")
	dst, out, err := restore(t)
	if err == nil || !strings.Contains(err.Error(), operatorFP) || !strings.Contains(err.Error(), envAuditKeyFile) {
		t.Fatalf("restore on S2 without the operator's key: want a refusal naming %s, got %v\n%s", operatorFP, err, out)
	}
	if tables := dst.superScalar(t, `SELECT count(*) FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r','p')`); tables != 0 {
		t.Fatalf("the refused restore wrote %d tables into S2", tables)
	}
}
