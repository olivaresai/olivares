// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// TestDRBackupInventory pins the CONTRACT of what a DR bundle must contain, so a
// change that silently omits a captured artifact (or that stops capturing a whole
// class of signing key) fails the build. The rule (docs/DR-RUNBOOK.md §2, "minimal
// data"): the bundle carries EVERY *-signing.key and memory-portability.key plus local communication custody, the four
// sealer keys (secret store, TOTP seed, SSO, eventing: what they sealed opens under
// no other key) and the store snapshot, and NOTHING else from the data dir (no TLS
// material, setup token or license — those come from the deployment).
func TestDRBackupInventory(t *testing.T) {
	src := t.TempDir()
	seedDataDir(t, src) // olivares.db + audit-signing.key + catalog-signing.key

	// A NEW signing-key class appears in the data dir. The backup must capture it too
	// (the glob is *-signing.key) — this is the "detects omissions" half: if capture
	// were narrowed to a fixed key list, this key would be missed and the test fails.
	writeSigningKey(t, filepath.Join(src, "custom-signing.key"))

	// Non-DR material that must NEVER be escrowed in a bundle (minimal data).
	for _, f := range []string{"setup-token", "license.jwt"} {
		if err := os.WriteFile(filepath.Join(src, f), []byte("SECRET-not-for-DR"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The server's TLS pair is custody: every browser that reaches the server trusts it, and a
	// restore is this server moved (journey 1).
	for _, f := range []string{"tls.crt", "tls.key"} {
		if err := os.WriteFile(filepath.Join(src, f), []byte("the server's "+f), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "inv.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	// Extract and inventory the bundle contents.
	tmp := t.TempDir()
	f, err := os.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := dr.ExtractBundle(f, tmp)
	_ = f.Close()
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	// 1) Every installation signing key is captured, including the dedicated portability key.
	captured := map[string]bool{}
	for _, kr := range m.Keys {
		captured[kr.Name] = true
	}
	// The two local communication keyrings (K3, Engineer) are minted only by the build
	// that carries channels (communicationdefaults.go): a fresh Community data dir holds
	// none, and the Community backup carries the pair an earlier release stored
	// (TestCommunityBackupCarriesAStoredK3KeyringAndTheChannelsStayRefused).
	communication := []string{localCommunicationContentKeyFile, localCommunicationCursorKeyFile}
	if !carriesWithheldModules() {
		for _, name := range communication {
			if _, err := os.Lstat(filepath.Join(src, name)); !os.IsNotExist(err) || captured[name] {
				t.Fatalf("a Community data dir holds or backs up the K3 keyring %q (stat %v, captured %v)", name, err, captured[name])
			}
		}
		communication = nil
	}
	for _, want := range append([]string{"audit-signing.key", "catalog-signing.key", "custom-signing.key", memoryPortabilityKeyFile,
		secretStoreKeyFile, totpSeedKeyFile, federationSecretKeyFile, eventingSecretKeyFile, executionEnvironmentFile,
		"tls.crt", "tls.key"}, communication...) {
		if !captured[want] {
			t.Fatalf("backup omitted installation signing key %q; captured=%v", want, captured)
		}
	}
	// The omission invariant: the bundle must carry exactly the *-signing.key files
	// plus memory portability, the two default communication keyrings where the build mints them, the four sealer keys, the execution-environment
	// identity the provider accounts are bound to, and the server's TLS pair. If boot mints a new signing-key
	// class (this test discovered policy-signing.key alongside audit/catalog) it is
	// captured automatically; if capture were ever narrowed, count < files and this
	// fails.
	onDisk, err := filepath.Glob(filepath.Join(src, "*-signing.key"))
	if err != nil {
		t.Fatal(err)
	}
	if want := len(onDisk) + 1 + len(communication) + 4 + 1 + 2; len(m.Keys) != want {
		t.Fatalf("backup captured %d keys but the data dir has %d — an omission; captured=%v, on-disk=%v", len(m.Keys), want, captured, onDisk)
	}

	// 2) The store snapshot is present (the other half of the DR set).
	if m.Store.File == "" || m.Store.SHA256 == "" {
		t.Fatalf("backup did not capture the store snapshot: %+v", m.Store)
	}
	if m.Store.Encryption == "" {
		t.Fatalf("the snapshot travels in the clear: %+v", m.Store)
	}
	if _, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(m.Store.File)+".enc")); err != nil {
		t.Fatalf("sealed store snapshot missing from the bundle: %v", err)
	}

	// 3) Non-DR material is NEVER escrowed (minimal data).
	for _, forbidden := range []string{"setup-token", "license.jwt"} {
		if captured[forbidden] {
			t.Fatalf("backup escrowed non-DR material %q — bundles must carry only installation custody + the store", forbidden)
		}
	}
}

// writeSigningKey writes a valid data-dir signing-key file (base64 Ed25519 private
// key + newline), the format sealSigningKeys/PubFingerprintFromSigningKey expect.
func writeSigningKey(t *testing.T, path string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
