// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"sync"
	"testing"
)

func buildStatementPayloadP57(t *testing.T, predType string, subjects []map[string]any) []byte {
	t.Helper()
	statement := map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       subjects,
		"predicateType": predType,
		"predicate":     map[string]any{"buildType": "fabworks-offline-smoke"},
	}
	payload, err := json.Marshal(statement)
	if err != nil {
		t.Fatalf("marshal statement: %v", err)
	}
	return payload
}

func buildSignedBundleP57(t *testing.T, priv ed25519.PrivateKey, pType string, payload []byte) []byte {
	t.Helper()
	pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len(pType), pType, len(payload), payload)
	sig := ed25519.Sign(priv, []byte(pae))
	bundle := map[string]any{
		"mediaType":            "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{"publicKey": map[string]string{"hint": "fabworks-smoke-key"}},
		"dsseEnvelope": map[string]any{
			"payload":     base64.StdEncoding.EncodeToString(payload),
			"payloadType": pType,
			"signatures":  []map[string]string{{"sig": base64.StdEncoding.EncodeToString(sig)}},
		},
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	return raw
}

func TestVerifyValidBundleP57(t *testing.T) {
	must(nil)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	sum := sha256.Sum256([]byte("fabworks-connector-binary-bytes"))
	digest := hex.EncodeToString(sum[:])

	payload := buildStatementPayloadP57(t, predicateType, []map[string]any{
		{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
	})
	bundleJSON := buildSignedBundleP57(t, priv, payloadType, payload)

	if !verify(bundleJSON, pub, digest) {
		t.Fatalf("expected valid signed bundle to verify")
	}

	// Multiple signatures: first signature valid should still verify.
	pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload)
	sig := ed25519.Sign(priv, []byte(pae))
	multiSigBundle, err := json.Marshal(map[string]any{
		"dsseEnvelope": map[string]any{
			"payload":     base64.StdEncoding.EncodeToString(payload),
			"payloadType": payloadType,
			"signatures": []map[string]string{
				{"sig": base64.StdEncoding.EncodeToString(sig)},
				{"sig": base64.StdEncoding.EncodeToString([]byte("ignored-second-sig"))},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal multi-sig bundle: %v", err)
	}
	if !verify(multiSigBundle, pub, digest) {
		t.Fatalf("expected bundle with valid first signature to verify")
	}
}

func TestVerifyDenyClosedAndWrongKeyP57(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key 1: %v", err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key 2: %v", err)
	}

	sum := sha256.Sum256([]byte("artifact-payload"))
	digest := hex.EncodeToString(sum[:])
	payload := buildStatementPayloadP57(t, predicateType, []map[string]any{
		{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
	})
	bundleJSON := buildSignedBundleP57(t, priv, payloadType, payload)

	if verify(bundleJSON, nil, digest) {
		t.Fatalf("expected nil trusted key to be rejected")
	}
	if verify(bundleJSON, ed25519.PublicKey{}, digest) {
		t.Fatalf("expected empty trusted key to be rejected")
	}
	if verify(bundleJSON, otherPub, digest) {
		t.Fatalf("expected wrong trusted key to be rejected")
	}

	// Tampered signature must be rejected.
	pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload)
	sig := ed25519.Sign(priv, []byte(pae))
	sig[0] ^= 0xff
	tamperedSigBundle, err := json.Marshal(map[string]any{
		"dsseEnvelope": map[string]any{
			"payload":     base64.StdEncoding.EncodeToString(payload),
			"payloadType": payloadType,
			"signatures":  []map[string]string{{"sig": base64.StdEncoding.EncodeToString(sig)}},
		},
	})
	if err != nil {
		t.Fatalf("marshal tampered sig bundle: %v", err)
	}
	if verify(tamperedSigBundle, pub, digest) {
		t.Fatalf("expected tampered signature to be rejected")
	}

	// Tampered payload with original signature must be rejected.
	origSig := ed25519.Sign(priv, []byte(pae))
	otherPayload := buildStatementPayloadP57(t, predicateType, []map[string]any{
		{"name": "fabworks-connector", "digest": map[string]string{"sha256": "0000"}},
	})
	tamperedPayloadBundle, err := json.Marshal(map[string]any{
		"dsseEnvelope": map[string]any{
			"payload":     base64.StdEncoding.EncodeToString(otherPayload),
			"payloadType": payloadType,
			"signatures":  []map[string]string{{"sig": base64.StdEncoding.EncodeToString(origSig)}},
		},
	})
	if err != nil {
		t.Fatalf("marshal tampered payload bundle: %v", err)
	}
	if verify(tamperedPayloadBundle, pub, "0000") {
		t.Fatalf("expected tampered payload to be rejected")
	}
}

func TestVerifyMalformedBundleAndEncodingP57(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	digest := "abcdef0123456789"
	validPayload := buildStatementPayloadP57(t, predicateType, []map[string]any{
		{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
	})
	wrongTypeBundle := buildSignedBundleP57(t, priv, "application/json", validPayload)
	nonJSONPayloadBundle := buildSignedBundleP57(t, priv, payloadType, []byte("{not-valid-json"))

	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "nil input", raw: nil},
		{name: "empty input", raw: []byte{}},
		{name: "invalid json", raw: []byte("{invalid")},
		{name: "empty object", raw: []byte("{}")},
		{name: "wrong payload type", raw: wrongTypeBundle},
		{
			name: "no signatures",
			raw:  []byte(`{"dsseEnvelope":{"payload":"e30=","payloadType":"application/vnd.in-toto+json","signatures":[]}}`),
		},
		{
			name: "invalid payload base64",
			raw:  []byte(`{"dsseEnvelope":{"payload":"!!!not-base64!!!","payloadType":"application/vnd.in-toto+json","signatures":[{"sig":"AAAA"}]}}`),
		},
		{
			name: "invalid signature base64",
			raw:  []byte(`{"dsseEnvelope":{"payload":"e30=","payloadType":"application/vnd.in-toto+json","signatures":[{"sig":"!!!not-base64!!!"}]}}`),
		},
		{name: "signed non-json payload", raw: nonJSONPayloadBundle},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if verify(tc.raw, pub, digest) {
				t.Fatalf("expected %s to fail verification", tc.name)
			}
		})
	}
}

func TestVerifyStatementValidationEdgeCasesP57(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	digest := "deadbeef00112233445566778899aabb"

	cases := []struct {
		name           string
		predType       string
		subjects       []map[string]any
		expectedDigest string
	}{
		{
			name:     "wrong predicate type",
			predType: "https://example.com/predicate/v1",
			subjects: []map[string]any{
				{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
			},
			expectedDigest: digest,
		},
		{
			name:           "empty subjects",
			predType:       predicateType,
			subjects:       []map[string]any{},
			expectedDigest: digest,
		},
		{
			name:     "multiple subjects rejected",
			predType: predicateType,
			subjects: []map[string]any{
				{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
				{"name": "extra-subject", "digest": map[string]string{"sha256": digest}},
			},
			expectedDigest: digest,
		},
		{
			name:     "missing sha256 digest key",
			predType: predicateType,
			subjects: []map[string]any{
				{"name": "fabworks-connector", "digest": map[string]string{"sha512": digest}},
			},
			expectedDigest: digest,
		},
		{
			name:     "digest mismatch",
			predType: predicateType,
			subjects: []map[string]any{
				{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
			},
			expectedDigest: "ffffffffffffffffffffffffffffffff",
		},
		{
			name:     "empty expected digest with non-empty subject digest",
			predType: predicateType,
			subjects: []map[string]any{
				{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
			},
			expectedDigest: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := buildStatementPayloadP57(t, tc.predType, tc.subjects)
			bundleJSON := buildSignedBundleP57(t, priv, payloadType, payload)
			if verify(bundleJSON, pub, tc.expectedDigest) {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
		})
	}
}

func TestVerifyDeterministicAndConcurrentP57(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	sum := sha256.Sum256([]byte("deterministic-binary"))
	digest := hex.EncodeToString(sum[:])
	payload := buildStatementPayloadP57(t, predicateType, []map[string]any{
		{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
	})
	bundleJSON := buildSignedBundleP57(t, priv, payloadType, payload)

	// Verify deterministic behavior across repeated and concurrent invocations.
	const workers = 16
	var wg sync.WaitGroup
	errCh := make(chan string, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !verify(bundleJSON, pub, digest) {
				errCh <- "valid bundle failed concurrent verification"
			}
			if verify(bundleJSON, pub, "wrong-digest") {
				errCh <- "wrong digest unexpectedly passed concurrent verification"
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}
}

func TestVerifyConstantsAndPKIXRoundTripP57(t *testing.T) {
	if payloadType != "application/vnd.in-toto+json" {
		t.Fatalf("unexpected payloadType: %q", payloadType)
	}
	if predicateType != "https://slsa.dev/provenance/v1" {
		t.Fatalf("unexpected predicateType: %q", predicateType)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("marshal PKIX public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	block, _ := pem.Decode(pubPEM)
	if block == nil || block.Type != "PUBLIC KEY" {
		t.Fatalf("failed to decode PEM public key")
	}
	parsedAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse PKIX public key: %v", err)
	}
	parsedPub, ok := parsedAny.(ed25519.PublicKey)
	if !ok {
		t.Fatalf("expected ed25519.PublicKey, got %T", parsedAny)
	}

	sum := sha256.Sum256([]byte("pkix-roundtrip-binary"))
	digest := hex.EncodeToString(sum[:])
	payload := buildStatementPayloadP57(t, predicateType, []map[string]any{
		{"name": "fabworks-connector", "digest": map[string]string{"sha256": digest}},
	})
	bundleJSON := buildSignedBundleP57(t, priv, payloadType, payload)

	if !verify(bundleJSON, parsedPub, digest) {
		t.Fatalf("expected PEM round-tripped public key to verify signed bundle")
	}
}
