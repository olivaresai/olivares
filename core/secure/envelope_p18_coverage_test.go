// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsSealedEnvelopeP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{name: "valid marker v1", data: []byte(`{"olivares_sealed":1,"purpose":"audit-signing-key"}`), want: true},
		{name: "leading whitespace", data: []byte("  \n\t {\"olivares_sealed\": 1} "), want: true},
		{name: "marker version zero", data: []byte(`{"olivares_sealed":0}`), want: false},
		{name: "missing marker", data: []byte(`{"purpose":"audit-signing-key"}`), want: false},
		{name: "empty input", data: nil, want: false},
		{name: "whitespace only", data: []byte("   \n\t"), want: false},
		{name: "json array", data: []byte(`[{"olivares_sealed":1}]`), want: false},
		{name: "pem plaintext key", data: []byte("-----BEGIN " + "PRIVATE KEY-----\n"), want: false},
		{name: "malformed json", data: []byte(`{"olivares_sealed":1`), want: false},
		{name: "wrong type for marker", data: []byte(`{"olivares_sealed":"1"}`), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsSealedEnvelope(tc.data); got != tc.want {
				t.Fatalf("IsSealedEnvelope(%q) = %v, want %v", tc.data, got, tc.want)
			}
		})
	}
}

func TestDecodeSealedEnvelopeP18(t *testing.T) {
	t.Parallel()

	t.Run("decodes valid envelope", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`{
			"olivares_sealed": 1,
			"purpose": "audit-signing-key",
			"provider": "aws-kms",
			"key_id": "arn:aws:kms:us-east-1:111122223333:key/example",
			"context": {"purpose": "audit-signing-key"},
			"wrapped_dek": "AQID",
			"nonce": "BAUG",
			"ciphertext": "BwgJ"
		}`)
		env, err := DecodeSealedEnvelope(raw)
		if err != nil {
			t.Fatalf("DecodeSealedEnvelope: %v", err)
		}
		if env.V != 1 || env.Purpose != PurposeAuditSigningKey || env.Provider != ProviderAWS {
			t.Fatalf("unexpected envelope metadata: %+v", env)
		}
		if !bytes.Equal(env.WrappedDEK, []byte{1, 2, 3}) || !bytes.Equal(env.Nonce, []byte{4, 5, 6}) || !bytes.Equal(env.Ciphertext, []byte{7, 8, 9}) {
			t.Fatalf("unexpected decoded binary fields: %+v", env)
		}
	})

	t.Run("rejects non-envelope", func(t *testing.T) {
		t.Parallel()
		if _, err := DecodeSealedEnvelope([]byte(`{"plain":true}`)); err == nil {
			t.Fatalf("expected error for non-envelope JSON")
		}
	})

	t.Run("rejects envelope with malformed field type", func(t *testing.T) {
		t.Parallel()
		if _, err := DecodeSealedEnvelope([]byte(`{"olivares_sealed":1,"purpose":123}`)); err == nil {
			t.Fatalf("expected parse error for non-string purpose")
		}
	})
}

func TestWriteAndReadSealedFileP18(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "audit.sealed.json")
	now := time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC)

	want := &SealedEnvelope{
		V:               1,
		Purpose:         PurposeCatalogSigningKey,
		Provider:        ProviderGCP,
		KeyID:           "projects/p/locations/global/keyRings/r/cryptoKeys/k",
		Context:         map[string]string{"purpose": PurposeCatalogSigningKey},
		WrappedDEK:      []byte("wrapped-dek-bytes"),
		Nonce:           []byte("12-byte-nonc"),
		Ciphertext:      []byte("ciphertext-bytes"),
		PublicKey:       []byte("pub-key-current"),
		PriorPublicKeys: [][]byte{[]byte("pub-key-old-1"), []byte("pub-key-old-2")},
		CreatedAt:       now,
	}

	if err := WriteSealedFile(path, want); err != nil {
		t.Fatalf("WriteSealedFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat sealed file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("sealed file mode = %04o, want 0600", perm)
	}

	got, err := ReadSealedFile(path)
	if err != nil {
		t.Fatalf("ReadSealedFile: %v", err)
	}
	if got.V != want.V || got.Purpose != want.Purpose || got.Provider != want.Provider || got.KeyID != want.KeyID {
		t.Fatalf("round-trip metadata mismatch: got %+v, want %+v", got, want)
	}
	if !bytes.Equal(got.PublicKey, want.PublicKey) || len(got.PriorPublicKeys) != 2 || !got.CreatedAt.Equal(want.CreatedAt) {
		t.Fatalf("round-trip key/timestamp mismatch: got %+v", got)
	}

	// Group-readable (0440) is accepted by ReadSealedFile (mounted Secret pattern).
	if err := os.Chmod(path, 0o440); err != nil {
		t.Fatalf("chmod 0440: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if _, err := ReadSealedFile(path); err != nil {
		t.Fatalf("ReadSealedFile 0440 failed: %v", err)
	}

	// World-readable (0644) must be refused.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	if _, err := ReadSealedFile(path); err == nil {
		t.Fatalf("ReadSealedFile must refuse world-readable file")
	}

	// Missing file returns error.
	if _, err := ReadSealedFile(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatalf("expected error for missing file")
	}
}
