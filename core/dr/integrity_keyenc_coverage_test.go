// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestCheckImportCompatibilityCoverage(t *testing.T) {
	t.Parallel()
	if err := CheckImportCompatibility(nil, "1.0.3"); err == nil {
		t.Error("nil manifest should be rejected")
	}
	if err := CheckImportCompatibility(&Manifest{Version: "  "}, "1.0.3"); err == nil {
		t.Error("blank manifest version should be rejected")
	}

	// Snapshot build only restores its exact match.
	snap := "1.0.3-SNAPSHOT-abcdef0"
	if err := CheckImportCompatibility(&Manifest{Version: snap}, snap); err != nil {
		t.Errorf("matching snapshot should pass: %v", err)
	}
	if err := CheckImportCompatibility(&Manifest{Version: snap}, "1.0.3"); err == nil {
		t.Error("snapshot manifest into release should fail")
	}
	if err := CheckImportCompatibility(&Manifest{Version: "1.0.3"}, snap); err == nil {
		t.Error("release manifest into snapshot should fail")
	}

	// Unorderable or unstamped versions.
	if err := CheckImportCompatibility(&Manifest{Version: "dev"}, "1.0.3"); err == nil {
		t.Error("unstamped manifest should fail")
	}
	if err := CheckImportCompatibility(&Manifest{Version: "1.0.3"}, "dev"); err == nil {
		t.Error("unstamped current binary should fail")
	}
	if err := CheckImportCompatibility(&Manifest{Version: "1.0.3"}, "bad-ver"); err == nil {
		t.Error("unorderable current binary should fail")
	}

	// Newer producer refused; equal and older allowed.
	if err := CheckImportCompatibility(&Manifest{Version: "1.0.4"}, "1.0.3"); err == nil {
		t.Error("newer producer should be refused")
	}
	if err := CheckImportCompatibility(&Manifest{Version: "1.0.3"}, "1.0.3"); err != nil {
		t.Errorf("equal version should pass: %v", err)
	}
	if err := CheckImportCompatibility(&Manifest{Version: "1.0.3-rc.1"}, "1.0.3"); err != nil {
		t.Errorf("older rc into release should pass: %v", err)
	}
}

func TestKeyCipherAndHelpersCoverage(t *testing.T) {
	t.Parallel()
	if _, err := NewPassphraseCipher(nil); err == nil {
		t.Error("empty passphrase should fail")
	}
	if _, err := NewRawKeyCipher(make([]byte, 16)); err == nil {
		t.Error("short raw key should fail")
	}

	rawKey := bytes.Repeat([]byte{0x42}, kekLen)
	c, err := NewRawKeyCipher(rawKey)
	if err != nil {
		t.Fatalf("NewRawKeyCipher: %v", err)
	}
	if p := c.Params(); p.KDF != kdfRaw || p.AEAD != aeadAESGCM {
		t.Fatalf("unexpected params: %+v", p)
	}

	pt := []byte("sensitive-signing-key-material")
	sealed, err := c.Seal(pt)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	opened, err := c.Open(sealed)
	if err != nil || !bytes.Equal(opened, pt) {
		t.Fatalf("Open = (%q, %v), want %q", opened, err, pt)
	}
	if _, err := c.Open([]byte("short")); err == nil {
		t.Error("Open short ciphertext should fail")
	}
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := c.Open(tampered); err == nil {
		t.Error("Open tampered ciphertext should fail")
	}

	// ExportKEK / ImportKEK round-trip and validation.
	exported, params := c.ExportKEK()
	imported, err := ImportKEK(exported, params)
	if err != nil {
		t.Fatalf("ImportKEK: %v", err)
	}
	opened2, err := imported.Open(sealed)
	if err != nil || !bytes.Equal(opened2, pt) {
		t.Fatalf("imported Open failed: %v", err)
	}
	if _, err := ImportKEK([]byte("short"), params); err == nil {
		t.Error("ImportKEK short key should fail")
	}
	if _, err := ImportKEK(exported, KDFParams{KDF: kdfRaw, AEAD: "bad"}); err == nil {
		t.Error("ImportKEK bad AEAD should fail")
	}
	if _, err := ImportKEK(exported, KDFParams{KDF: "bad", AEAD: aeadAESGCM}); err == nil {
		t.Error("ImportKEK bad KDF should fail")
	}

	// OpenCipher validation branches (fast minimal Argon2id cost).
	if _, err := OpenCipher(rawKey, KDFParams{KDF: kdfRaw, AEAD: "bad"}); err == nil {
		t.Error("OpenCipher bad AEAD should fail")
	}
	if _, err := OpenCipher(rawKey, KDFParams{KDF: "unknown", AEAD: aeadAESGCM}); err == nil {
		t.Error("OpenCipher unknown KDF should fail")
	}
	if _, err := OpenCipher([]byte("pw"), KDFParams{KDF: kdfArgon2id, AEAD: aeadAESGCM, Salt: "not-hex", Time: 1, Memory: 1, Threads: 1, KeyLen: kekLen}); err == nil {
		t.Error("OpenCipher bad salt should fail")
	}
	if _, err := OpenCipher([]byte("pw"), KDFParams{KDF: kdfArgon2id, AEAD: aeadAESGCM, Salt: hex.EncodeToString(make([]byte, saltLen)), Time: 1, Memory: 1, Threads: 1, KeyLen: 16}); err == nil {
		t.Error("OpenCipher wrong keylen should fail")
	}
	if _, err := OpenCipher(nil, KDFParams{KDF: kdfArgon2id, AEAD: aeadAESGCM, Salt: hex.EncodeToString(make([]byte, saltLen)), Time: 1, Memory: 1, Threads: 1, KeyLen: kekLen}); err == nil {
		t.Error("OpenCipher empty passphrase should fail")
	}
	if _, err := OpenCipher([]byte("pw"), KDFParams{KDF: kdfArgon2id, AEAD: aeadAESGCM, Salt: hex.EncodeToString(make([]byte, saltLen)), Time: 0, Memory: 1, Threads: 1, KeyLen: kekLen}); err == nil {
		t.Error("OpenCipher zero time should fail")
	}
	if _, err := OpenCipher([]byte("pw"), KDFParams{KDF: kdfArgon2id, AEAD: aeadAESGCM, Salt: hex.EncodeToString(make([]byte, saltLen)), Time: argonTime + 1, Memory: 1, Threads: 1, KeyLen: kekLen}); err == nil {
		t.Error("OpenCipher excessive time should fail")
	}
	a2, err := OpenCipher([]byte("pw"), KDFParams{KDF: kdfArgon2id, AEAD: aeadAESGCM, Salt: hex.EncodeToString(make([]byte, saltLen)), Time: 1, Memory: 64, Threads: 1, KeyLen: kekLen})
	if err != nil {
		t.Fatalf("OpenCipher valid minimal argon2id: %v", err)
	}
	a2.Wipe()
	if _, err := a2.Seal(pt); err == nil {
		t.Error("Seal after Wipe should fail")
	}

	// Constant-time fingerprint matcher and sha256hex.
	if keyMatches("", "") || keyMatches("abc", "abd") || !keyMatches("abc", "abc") {
		t.Error("keyMatches behavior mismatch")
	}
	if got := sha256hex([]byte("hello")); len(got) != 64 {
		t.Errorf("sha256hex length = %d, want 64", len(got))
	}
}

func TestManifestSnapshotAndIntegrityGuardsCoverage(t *testing.T) {
	t.Parallel()
	var nilManifest *Manifest
	if nilManifest.UnsealedSnapshotWarning() != "" {
		t.Error("nil manifest should produce empty warning")
	}
	pitr := &Manifest{Store: StoreSnapshot{Method: MethodPITR}}
	if pitr.UnsealedSnapshotWarning() != "" {
		t.Error("PITR manifest should produce empty warning")
	}
	sealedSnap := StoreSnapshot{Method: MethodVacuumInto, File: "store/olivares.db", Encryption: snapshotEncChunked}
	if !sealedSnap.sealed() || !strings.HasPrefix(sealedSnap.memberPath(), "store/olivares.db") || sealedSnap.memberPath() == sealedSnap.File {
		t.Errorf("sealed StoreSnapshot unexpected: %+v memberPath=%q", sealedSnap, sealedSnap.memberPath())
	}
	if (&Manifest{Store: sealedSnap}).UnsealedSnapshotWarning() != "" {
		t.Error("sealed manifest should produce empty warning")
	}
	plainSnap := StoreSnapshot{Method: MethodVacuumInto, File: "store/olivares.db"}
	if plainSnap.sealed() || plainSnap.memberPath() != "store/olivares.db" {
		t.Errorf("plain StoreSnapshot unexpected: %+v", plainSnap)
	}
	if (&Manifest{Store: plainSnap}).UnsealedSnapshotWarning() == "" {
		t.Error("unsealed manifest should produce warning")
	}

	c, err := NewRawKeyCipher(bytes.Repeat([]byte{0x11}, kekLen))
	if err != nil {
		t.Fatalf("NewRawKeyCipher: %v", err)
	}

	// AuthenticateBundle nil/uninitialized guards.
	if err := AuthenticateBundle(BundleInput{}, c); err == nil {
		t.Error("AuthenticateBundle nil manifest should fail")
	}
	if err := AuthenticateBundle(BundleInput{Manifest: &Manifest{}}, nil); err == nil {
		t.Error("AuthenticateBundle nil cipher should fail")
	}

	// VerifyBundleIntegrity guards.
	if err := VerifyBundleIntegrity(t.TempDir(), nil, KDFParams{}, c, false); err == nil {
		t.Error("VerifyBundleIntegrity nil manifest should fail")
	}
	if err := VerifyBundleIntegrity(t.TempDir(), &Manifest{}, KDFParams{}, nil, false); err == nil {
		t.Error("VerifyBundleIntegrity nil cipher should fail")
	}

	// Legacy unsigned manifest gates.
	legacyV1 := &Manifest{Format: ManifestFormatV1, Store: plainSnap}
	if err := VerifyBundleIntegrity(t.TempDir(), legacyV1, KDFParams{}, c, false); err == nil {
		t.Error("unsigned legacy manifest without allowLegacyUnsigned should fail")
	}
	if err := VerifyBundleIntegrity(t.TempDir(), legacyV1, KDFParams{}, c, true); err != nil {
		t.Errorf("unsigned legacy v1 manifest with allowLegacyUnsigned should pass: %v", err)
	}
	legacyV2 := &Manifest{Format: ManifestFormat, Store: sealedSnap}
	if err := VerifyBundleIntegrity(t.TempDir(), legacyV2, KDFParams{}, c, true); err == nil {
		t.Error("unsigned v2 manifest should fail even with allowLegacyUnsigned")
	}
	legacyWithTrees := &Manifest{Format: ManifestFormatV1, Store: plainSnap, Trees: []Tree{{Name: "t"}}}
	if err := VerifyBundleIntegrity(t.TempDir(), legacyWithTrees, KDFParams{}, c, true); err == nil {
		t.Error("unsigned manifest with trees should fail")
	}
	legacyWithLicense := &Manifest{Format: ManifestFormatV1, Store: plainSnap, License: &LicenseCustody{}}
	if err := VerifyBundleIntegrity(t.TempDir(), legacyWithLicense, KDFParams{}, c, true); err == nil {
		t.Error("unsigned manifest with license should fail")
	}

	// Unsupported algorithm and MAC mismatch.
	badAlg := &Manifest{Authentication: ManifestAuthentication{Algorithm: "md5", Value: "deadbeef"}}
	if err := VerifyBundleIntegrity(t.TempDir(), badAlg, KDFParams{}, c, false); err == nil {
		t.Error("unsupported manifest auth algorithm should fail")
	}
	badMAC := &Manifest{
		Format:         ManifestFormat,
		Store:          sealedSnap,
		Authentication: ManifestAuthentication{Algorithm: manifestAuthAlgorithm, Value: "0000"},
	}
	if err := VerifyBundleIntegrity(t.TempDir(), badMAC, KDFParams{}, c, false); err == nil {
		t.Error("mismatched manifest MAC should fail")
	}

	// digestBytes and manifestMAC determinism.
	d := digestBytes("keys/kek.json", []byte("{}"))
	if d.Path != "keys/kek.json" || d.SizeBytes != 2 || len(d.SHA256) != 64 {
		t.Errorf("digestBytes = %+v", d)
	}
	m := &Manifest{Format: ManifestFormat, EngineKind: "sqlite", Store: sealedSnap}
	mac1, err := manifestMAC(m, c.kek)
	if err != nil || len(mac1) != 64 {
		t.Fatalf("manifestMAC = (%q, %v)", mac1, err)
	}
	m.Authentication.Value = mac1
	mac2, err := manifestMAC(m, c.kek)
	if err != nil || mac2 != mac1 {
		t.Fatalf("manifestMAC should ignore Authentication.Value: %q vs %q (%v)", mac2, mac1, err)
	}
}
