// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package opgate

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func testFingerprint(t *testing.T, seed byte) PublicFingerprint {
	t.Helper()
	pub := make([]byte, ed25519.PublicKeySize)
	for i := range pub {
		pub[i] = seed + byte(i)
	}
	fp, err := FingerprintPublicKey(pub)
	if err != nil {
		t.Fatalf("FingerprintPublicKey: %v", err)
	}
	return fp
}

func TestFingerprintPublicKeyAndCustodySourceForLoader(t *testing.T) {
	t.Parallel()

	rawPub := make([]byte, ed25519.PublicKeySize)
	rawPub[0] = 0x42
	fp, err := FingerprintPublicKey(rawPub)
	if err != nil {
		t.Fatalf("FingerprintPublicKey(32 bytes) error = %v", err)
	}
	wantSum := sha256.Sum256(rawPub)
	if fp.String() != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("fp.String() = %q, want %q", fp.String(), hex.EncodeToString(wantSum[:]))
	}

	for _, badLen := range []int{0, 1, 31, 33, ed25519.PrivateKeySize} {
		if _, err := FingerprintPublicKey(make([]byte, badLen)); err == nil {
			t.Errorf("FingerprintPublicKey(%d bytes) succeeded, want error", badLen)
		}
	}

	validModes := map[string]CustodySource{
		"minted":    CustodyLocal,
		"byok-env":  CustodyBYOKEnv,
		"byok-file": CustodyBYOKFile,
		"cmek":      CustodyCMEK,
	}
	for mode, want := range validModes {
		got, err := CustodySourceForLoader(mode)
		if err != nil || got != want {
			t.Errorf("CustodySourceForLoader(%q) = (%q, %v), want (%q, nil)", mode, got, err, want)
		}
	}
	for _, badMode := range []string{"", "local", "kms", "MINTED"} {
		if got, err := CustodySourceForLoader(badMode); err == nil || got != "" {
			t.Errorf("CustodySourceForLoader(%q) = (%q, %v), want error", badMode, got, err)
		}
	}
}

func TestNewKeysetAndTypedRoundTrip(t *testing.T) {
	t.Parallel()

	keys := []SelectedKey{
		{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: testFingerprint(t, 1)},
		{Purpose: KeyCatalog, Source: CustodyBYOKEnv, PublicSHA256: testFingerprint(t, 2)},
		{Purpose: KeyPolicy, Source: CustodyCMEK, PublicSHA256: testFingerprint(t, 3)},
	}

	wire, err := NewKeyset(keys)
	if err != nil {
		t.Fatalf("NewKeyset error = %v", err)
	}
	if wire.Format != KeysetFormat || len(wire.Keys) != 3 || len(wire.SHA256) != 64 {
		t.Fatalf("unexpected wire keyset: %+v", wire)
	}

	typed, err := wire.Typed()
	if err != nil {
		t.Fatalf("Typed() error = %v", err)
	}
	if typed.Digest().String() != wire.SHA256 {
		t.Fatalf("Digest() = %q, want %q", typed.Digest().String(), wire.SHA256)
	}
	gotKeys := typed.Keys()
	for i := range keys {
		if gotKeys[i] != keys[i] {
			t.Fatalf("key[%d] = %+v, want %+v", i, gotKeys[i], keys[i])
		}
	}

	// Changing a custody source must change the canonical commitment digest.
	altKeys := append([]SelectedKey(nil), keys...)
	altKeys[0].Source = CustodyBYOKFile
	altWire, err := NewKeyset(altKeys)
	if err != nil {
		t.Fatalf("NewKeyset(alt) error = %v", err)
	}
	if altWire.SHA256 == wire.SHA256 {
		t.Fatal("changing custody source produced identical keyset digest")
	}
}

func TestNewKeysetAndTypedValidationErrors(t *testing.T) {
	t.Parallel()

	fp1 := testFingerprint(t, 10)
	fp2 := testFingerprint(t, 20)
	fp3 := testFingerprint(t, 30)

	t.Run("NewKeyset rejections", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			keys []SelectedKey
		}{
			{"empty", nil},
			{"missing policy", []SelectedKey{
				{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: fp1},
				{Purpose: KeyCatalog, Source: CustodyLocal, PublicSHA256: fp2},
			}},
			{"wrong order", []SelectedKey{
				{Purpose: KeyCatalog, Source: CustodyLocal, PublicSHA256: fp1},
				{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: fp2},
				{Purpose: KeyPolicy, Source: CustodyLocal, PublicSHA256: fp3},
			}},
			{"duplicate purpose", []SelectedKey{
				{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: fp1},
				{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: fp2},
				{Purpose: KeyPolicy, Source: CustodyLocal, PublicSHA256: fp3},
			}},
			{"unsupported source", []SelectedKey{
				{Purpose: KeyAudit, Source: CustodySource("hsm"), PublicSHA256: fp1},
				{Purpose: KeyCatalog, Source: CustodyLocal, PublicSHA256: fp2},
				{Purpose: KeyPolicy, Source: CustodyLocal, PublicSHA256: fp3},
			}},
			{"zero public fingerprint", []SelectedKey{
				{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: PublicFingerprint{}},
				{Purpose: KeyCatalog, Source: CustodyLocal, PublicSHA256: fp2},
				{Purpose: KeyPolicy, Source: CustodyLocal, PublicSHA256: fp3},
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := NewKeyset(tc.keys); err == nil {
					t.Fatalf("NewKeyset(%s) succeeded, want error", tc.name)
				}
			})
		}
	})

	t.Run("Typed rejections", func(t *testing.T) {
		t.Parallel()
		valid, err := NewKeyset([]SelectedKey{
			{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: fp1},
			{Purpose: KeyCatalog, Source: CustodyLocal, PublicSHA256: fp2},
			{Purpose: KeyPolicy, Source: CustodyLocal, PublicSHA256: fp3},
		})
		if err != nil {
			t.Fatal(err)
		}

		badFormat := valid
		badFormat.Format = 2
		if _, err := badFormat.Typed(); err == nil {
			t.Error("Typed accepted format=2")
		}

		badDigest := valid
		badDigest.SHA256 = "not-hex"
		if _, err := badDigest.Typed(); err == nil {
			t.Error("Typed accepted non-hex keyset digest")
		}

		tampered := valid
		tampered.SHA256 = strings.Repeat("a", 64)
		if _, err := tampered.Typed(); err == nil {
			t.Error("Typed accepted mismatched keyset digest")
		}

		badPub := valid
		badPub.Keys = append([]KeyFingerprint(nil), valid.Keys...)
		badPub.Keys[1].PublicSHA256 = "short"
		if _, err := badPub.Typed(); err == nil {
			t.Error("Typed accepted malformed public key digest")
		}
	})
}

func TestKeysetEmptyAndMarshalJSON(t *testing.T) {
	t.Parallel()

	var zero Keyset
	if !zero.empty() {
		t.Fatal("zero Keyset.empty() = false, want true")
	}
	raw, err := json.Marshal(zero)
	if err != nil {
		t.Fatalf("Marshal(zero) error = %v", err)
	}
	if string(raw) != "null" {
		t.Fatalf("Marshal(zero) = %s, want null", raw)
	}

	ks, err := NewKeyset([]SelectedKey{
		{Purpose: KeyAudit, Source: CustodyLocal, PublicSHA256: testFingerprint(t, 1)},
		{Purpose: KeyCatalog, Source: CustodyBYOKFile, PublicSHA256: testFingerprint(t, 2)},
		{Purpose: KeyPolicy, Source: CustodyCMEK, PublicSHA256: testFingerprint(t, 3)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ks.empty() {
		t.Fatal("non-zero Keyset.empty() = true, want false")
	}
	encoded, err := json.Marshal(ks)
	if err != nil {
		t.Fatalf("Marshal(non-zero) error = %v", err)
	}
	if string(encoded) == "null" {
		t.Fatal("Marshal(non-zero) unexpectedly returned null")
	}
	var decoded Keyset
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal error = %v", err)
	}
	if _, err := decoded.Typed(); err != nil {
		t.Fatalf("decoded.Typed() error = %v", err)
	}
}
