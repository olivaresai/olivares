// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigbundle

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"
)

func testZIPKeypair(t *testing.T, seed byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	var s [ed25519.SeedSize]byte
	for i := range s {
		s[i] = seed + byte(i)
	}
	priv := ed25519.NewKeyFromSeed(s[:])
	return priv.Public().(ed25519.PublicKey), priv
}

func TestSignedZIPRoundTripAndDeterminism(t *testing.T) {
	pub, priv := testZIPKeypair(t, 0x10)
	signer, err := NewEd25519ZIPSigner(priv, "key-2026-01")
	if err != nil {
		t.Fatalf("NewEd25519ZIPSigner: %v", err)
	}
	fixedTime := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	opts := ZIPOptions{
		Tag:        TagComplianceBundle,
		Kind:       "dora-roi-esa-zip",
		CreatedAt:  fixedTime,
		Disclaimer: "Technical compliance evidence; not legal certification.",
		LedgerAnchor: &ZIPLedgerAnchor{
			Seq:        42,
			Hash:       strings.Repeat("a", 64),
			VerifiedAt: fixedTime.Format(time.RFC3339),
		},
	}
	payloadsA := []Payload{
		{Name: "reports/b_01.01.csv", Body: []byte("c0010,c0020\nLEI123,Acme\n")},
		{Name: "META-INF/reportPackage.json", Body: []byte(`{"documentInfo":{"documentType":"https://xbrl.org/2021/xbrl-csv"}}`)},
	}
	payloadsB := []Payload{payloadsA[1], payloadsA[0]}

	zipA, manifestA, err := BuildSignedZIP(opts, payloadsA, signer)
	if err != nil {
		t.Fatalf("BuildSignedZIP A: %v", err)
	}
	zipB, manifestB, err := BuildSignedZIP(opts, payloadsB, signer)
	if err != nil {
		t.Fatalf("BuildSignedZIP B: %v", err)
	}
	if !bytes.Equal(manifestA, manifestB) {
		t.Fatalf("manifest bytes differ across input ordering")
	}
	if !bytes.Equal(zipA, zipB) {
		t.Fatalf("signed ZIP bytes are not deterministic across input ordering")
	}

	opened, err := VerifySignedZIP(zipA, TagComplianceBundle, pub)
	if err != nil {
		t.Fatalf("VerifySignedZIP: %v", err)
	}
	if opened.Manifest.Kind != opts.Kind {
		t.Errorf("Kind = %q, want %q", opened.Manifest.Kind, opts.Kind)
	}
	if opened.Manifest.KeyID != "key-2026-01" {
		t.Errorf("KeyID = %q, want key-2026-01", opened.Manifest.KeyID)
	}
	if opened.Manifest.LedgerAnchor == nil || opened.Manifest.LedgerAnchor.Seq != 42 {
		t.Errorf("LedgerAnchor = %+v, want seq 42", opened.Manifest.LedgerAnchor)
	}
	if len(opened.Payloads) != 2 {
		t.Fatalf("len(Payloads) = %d, want 2", len(opened.Payloads))
	}
	if got := string(opened.Payloads["reports/b_01.01.csv"]); got != string(payloadsA[0].Body) {
		t.Errorf("payload mismatch: got %q", got)
	}
}

func TestVerifySignedZIPTamperDetection(t *testing.T) {
	pub, priv := testZIPKeypair(t, 0x20)
	otherPub, _ := testZIPKeypair(t, 0x30)
	signer, err := NewEd25519ZIPSigner(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	opts := ZIPOptions{
		Tag:       TagComplianceBundle,
		Kind:      "gdpr-dsar",
		CreatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
	zipBytes, _, err := BuildSignedZIP(opts, []Payload{
		{Name: "subject.json", Body: []byte(`{"subject_id":"u-1","sessions":3}`)},
		{Name: "redaction_report.json", Body: []byte(`{"secrets_excluded":2}`)},
	}, signer)
	if err != nil {
		t.Fatal(err)
	}

	// Wrong public key fails closed.
	if _, err := VerifySignedZIP(zipBytes, TagComplianceBundle, otherPub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("wrong pubkey err = %v, want ErrBadSignature", err)
	}

	// Wrong domain tag fails closed (prevents cross-domain replay).
	if _, err := VerifySignedZIP(zipBytes, TagReporting, pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("wrong tag err = %v, want ErrBadSignature", err)
	}

	// Nil public key fails closed with ErrNoKey.
	if _, err := VerifySignedZIP(zipBytes, TagComplianceBundle, nil); !errors.Is(err, ErrNoKey) {
		t.Errorf("nil pubkey err = %v, want ErrNoKey", err)
	}

	// Helper to rewrite entries in the ZIP while keeping manifest.json and manifest.sig intact.
	rewriteZIP := func(mut func(entries map[string][]byte)) []byte {
		t.Helper()
		zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string][]byte{}
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			_ = rc.Close()
			entries[f.Name] = b.Bytes()
		}
		mut(entries)
		var out bytes.Buffer
		zw := zip.NewWriter(&out)
		for name, body := range entries {
			fw, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fw.Write(body)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}

	// 1-byte mutation in a payload entry (same length!) must fail SHA-256 verification.
	mutatedPayload := rewriteZIP(func(entries map[string][]byte) {
		entries["subject.json"] = []byte(`{"subject_id":"u-2","sessions":3}`)
	})
	if _, err := VerifySignedZIP(mutatedPayload, TagComplianceBundle, pub); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("1-byte payload mutation err = %v, want sha256 mismatch", err)
	}

	// 1-byte mutation in manifest.json must fail signature verification.
	mutatedManifest := rewriteZIP(func(entries map[string][]byte) {
		b := append([]byte(nil), entries[ZIPManifestName]...)
		b[len(b)-2] = ' '
		entries[ZIPManifestName] = b
	})
	if _, err := VerifySignedZIP(mutatedManifest, TagComplianceBundle, pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("manifest mutation err = %v, want ErrBadSignature", err)
	}

	// Extra unmanifested file must be rejected.
	extraEntry := rewriteZIP(func(entries map[string][]byte) {
		entries["smuggled.txt"] = []byte("unlisted")
	})
	if _, err := VerifySignedZIP(extraEntry, TagComplianceBundle, pub); err == nil || !strings.Contains(err.Error(), "unmanifested") {
		t.Errorf("unmanifested entry err = %v, want unmanifested error", err)
	}

	// Missing manifested file must be rejected.
	missingEntry := rewriteZIP(func(entries map[string][]byte) {
		delete(entries, "redaction_report.json")
	})
	if _, err := VerifySignedZIP(missingEntry, TagComplianceBundle, pub); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("missing entry err = %v, want missing error", err)
	}

	// Missing manifest.sig must be rejected.
	missingSig := rewriteZIP(func(entries map[string][]byte) {
		delete(entries, ZIPManifestSigName)
	})
	if _, err := VerifySignedZIP(missingSig, TagComplianceBundle, pub); err == nil || !strings.Contains(err.Error(), ZIPManifestSigName) {
		t.Errorf("missing sig err = %v, want missing manifest.sig", err)
	}
}

func TestSignedZIPRejectsTraversalAndDuplicates(t *testing.T) {
	_, priv := testZIPKeypair(t, 0x40)
	signer, err := NewEd25519ZIPSigner(priv, "k")
	if err != nil {
		t.Fatal(err)
	}
	opts := ZIPOptions{Tag: TagComplianceBundle, Kind: "test"}
	for _, bad := range []string{"../escape.txt", "/abs.txt", "a\\b.txt", "manifest.json", "manifest.sig", ""} {
		if _, _, err := BuildSignedZIP(opts, []Payload{{Name: bad, Body: []byte("x")}}, signer); err == nil {
			t.Errorf("BuildSignedZIP accepted bad entry name %q", bad)
		}
	}
	if _, _, err := BuildSignedZIP(opts, []Payload{
		{Name: "a.txt", Body: []byte("1")},
		{Name: "a.txt", Body: []byte("2")},
	}, signer); err == nil {
		t.Error("BuildSignedZIP accepted duplicate payload names")
	}
}

func TestParseEd25519PublicKeyFormats(t *testing.T) {
	pub, _ := testZIPKeypair(t, 0x55)
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})

	cases := []struct {
		name string
		raw  []byte
	}{
		{"raw", pub},
		{"hex", []byte(hex.EncodeToString(pub))},
		{"std-base64", []byte(base64.StdEncoding.EncodeToString(pub))},
		{"raw-base64", []byte(base64.RawStdEncoding.EncodeToString(pub))},
		{"pkix-base64", []byte(base64.StdEncoding.EncodeToString(der))},
		{"pem", pemBytes},
	}
	for _, tc := range cases {
		got, err := ParseEd25519PublicKey(tc.raw)
		if err != nil {
			t.Errorf("%s: ParseEd25519PublicKey failed: %v", tc.name, err)
			continue
		}
		if !bytes.Equal(got, pub) {
			t.Errorf("%s: parsed key mismatch", tc.name)
		}
	}
	if _, err := ParseEd25519PublicKey([]byte("not-a-key")); err == nil {
		t.Error("expected error for invalid key")
	}
}

func TestUnsignedZIPIsTheSameArchiveWithoutTheSignatureAndIsRefused(t *testing.T) {
	pub, priv := testZIPKeypair(t, 0x70)
	signer, err := NewEd25519ZIPSigner(priv, "k-unsigned")
	if err != nil {
		t.Fatal(err)
	}
	opts := ZIPOptions{Tag: TagComplianceBundle, Kind: "gdpr-ropa", CreatedAt: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC),
		Disclaimer: "UNSIGNED compliance bundle: no signing key configured."}
	payloads := []Payload{{Name: "ropa.json", Body: []byte(`{"id":"r1"}`)}, {Name: "activities.csv", Body: []byte("a,b\n")}}

	unsigned, manifest, err := BuildUnsignedZIP(opts, payloads)
	if err != nil {
		t.Fatalf("BuildUnsignedZIP: %v", err)
	}
	if bytes.Contains(manifest, []byte(`"key_id"`)) {
		t.Errorf("an unsigned manifest names a key:\n%s", manifest)
	}
	zr, err := zip.NewReader(bytes.NewReader(unsigned), int64(len(unsigned)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "activities.csv,ropa.json,manifest.json" {
		t.Errorf("unsigned entries = %s, want the payloads and manifest.json only", got)
	}
	if _, err := VerifySignedZIP(unsigned, TagComplianceBundle, pub); !errors.Is(err, ErrZIPUnsigned) {
		t.Errorf("verify unsigned = %v, want ErrZIPUnsigned", err)
	}

	// The signed archive of the same input differs only by key_id and manifest.sig.
	signed, _, err := BuildSignedZIP(opts, payloads, signer)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := VerifySignedZIP(signed, TagComplianceBundle, pub)
	if err != nil {
		t.Fatalf("verify signed: %v", err)
	}
	if len(opened.Payloads) != 2 || opened.Manifest.KeyID != "k-unsigned" {
		t.Errorf("signed bundle = %+v", opened.Manifest)
	}
	if _, _, err := BuildSignedZIP(opts, payloads, nil); err == nil {
		t.Error("BuildSignedZIP accepted a nil signer")
	}
}
