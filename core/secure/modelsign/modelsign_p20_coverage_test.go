// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package modelsign

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

func p20GenerateEd25519(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(ed25519): %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	return pub, priv, pubPEM
}

func p20MakeBareKeyBundle(t *testing.T, priv ed25519.PrivateKey, stmt statement, withTLog bool) []byte {
	t.Helper()
	payload, err := json.Marshal(stmt)
	if err != nil {
		t.Fatalf("marshal statement: %v", err)
	}
	preimage := pae(dssePayloadTypeInToto, payload)
	sig := ed25519.Sign(priv, preimage)
	b := bundle{
		MediaType: "application/vnd.dev.sigstore.bundle+json;version=0.2",
		DSSEEnvelope: &dsseEnvelope{
			Payload:     base64.StdEncoding.EncodeToString(payload),
			PayloadType: dssePayloadTypeInToto,
			Signatures:  []dsseSignature{{Sig: base64.StdEncoding.EncodeToString(sig)}},
		},
	}
	if withTLog {
		b.VerificationMaterial.TLogEntries = []json.RawMessage{json.RawMessage(`{"logIndex":"1"}`)}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	return raw
}

func p20MakeSelfSignedRoot(t *testing.T, cn string) (*x509.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(ecdsa): %v", err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return cert, certPEM
}

func TestNormalizeSHA256AndSubjectsCoverP20(t *testing.T) {
	t.Parallel()

	goodHex := strings.Repeat("a1", 32)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "bare hex", in: goodHex, want: goodHex},
		{name: "prefixed uppercase trimmed", in: "  SHA256:" + strings.ToUpper(goodHex) + "\n", want: goodHex},
		{name: "too short", in: "abcdef", want: ""},
		{name: "non hex char", in: strings.Repeat("z", 64), want: ""},
		{name: "empty", in: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := normalizeSHA256(tc.in); got != tc.want {
				t.Fatalf("normalizeSHA256(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	subs := []subject{
		{Name: "first", Digest: map[string]string{"sha256": strings.Repeat("1", 64)}},
		{Name: "second", Digest: map[string]string{"sha256": "SHA256:" + strings.ToUpper(goodHex)}},
	}
	matched, ok := subjectsCover(subs, goodHex)
	if !ok || matched.Name != "second" {
		t.Fatalf("subjectsCover matched = (%+v, %v), want second", matched, ok)
	}
	if _, ok := subjectsCover(subs, strings.Repeat("f", 64)); ok {
		t.Fatal("subjectsCover should return false when no digest matches")
	}
}

func TestPAEAndHashForAndVerifySignatureP20(t *testing.T) {
	t.Parallel()

	gotPAE := string(pae("text/plain", []byte("hello")))
	wantPAE := "DSSEv1 10 text/plain 5 hello"
	if gotPAE != wantPAE {
		t.Fatalf("pae = %q, want %q", gotPAE, wantPAE)
	}

	if hashFor(256).Size() != 32 || hashFor(384).Size() != 48 || hashFor(521).Size() != 64 {
		t.Fatal("hashFor returned unexpected digest sizes")
	}

	msg := []byte("modelsign-p20-message")

	// Ed25519
	edPub, edPriv, _ := p20GenerateEd25519(t)
	edSig := ed25519.Sign(edPriv, msg)
	if err := verifySignature(edPub, msg, edSig); err != nil {
		t.Fatalf("verifySignature(ed25519) failed: %v", err)
	}
	if err := verifySignature(edPub, []byte("other"), edSig); err == nil {
		t.Fatal("verifySignature(ed25519) accepted tampered message")
	}

	// ECDSA P-256 and P-384
	for _, curve := range []elliptic.Curve{elliptic.P256(), elliptic.P384()} {
		ecKey, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			t.Fatalf("GenerateKey(ecdsa): %v", err)
		}
		h := hashFor(curve.Params().BitSize)
		h.Write(msg)
		ecSig, err := ecdsa.SignASN1(rand.Reader, ecKey, h.Sum(nil))
		if err != nil {
			t.Fatalf("SignASN1: %v", err)
		}
		if err := verifySignature(&ecKey.PublicKey, msg, ecSig); err != nil {
			t.Fatalf("verifySignature(ecdsa-%d) failed: %v", curve.Params().BitSize, err)
		}
		if err := verifySignature(&ecKey.PublicKey, []byte("tampered"), ecSig); err == nil {
			t.Fatalf("verifySignature(ecdsa-%d) accepted tampered message", curve.Params().BitSize)
		}
	}

	// RSA PKCS1v15 and PSS
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("GenerateKey(rsa): %v", err)
	}
	sum := sha256.Sum256(msg)
	sigPKCS, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("SignPKCS1v15: %v", err)
	}
	if err := verifySignature(&rsaKey.PublicKey, msg, sigPKCS); err != nil {
		t.Fatalf("verifySignature(rsa-pkcs1v15) failed: %v", err)
	}
	sigPSS, err := rsa.SignPSS(rand.Reader, rsaKey, crypto.SHA256, sum[:], nil)
	if err != nil {
		t.Fatalf("SignPSS: %v", err)
	}
	if err := verifySignature(&rsaKey.PublicKey, msg, sigPSS); err != nil {
		t.Fatalf("verifySignature(rsa-pss) failed: %v", err)
	}
	if err := verifySignature(&rsaKey.PublicKey, []byte("tampered"), sigPSS); err == nil {
		t.Fatal("verifySignature(rsa) accepted tampered message")
	}

	if err := verifySignature("not-a-key", msg, []byte("sig")); err == nil {
		t.Fatal("verifySignature should reject unsupported public key type")
	}
}

func TestCheckManifestAndMatchIdentityP20(t *testing.T) {
	t.Parallel()

	resources := []resourceDescriptor{
		{Name: "weights.safetensors", Digest: "abcd1234", Algorithm: "sha256"},
		{Name: "config.json", Digest: "ef567890", Algorithm: "sha256"},
	}

	if reason := checkManifest(resources, map[string]string{
		"weights.safetensors": " ABCD1234 ",
		"config.json":         "ef567890",
	}); reason != "" {
		t.Fatalf("checkManifest valid = %q, want empty", reason)
	}
	if reason := checkManifest(resources, map[string]string{"weights.safetensors": "abcd1234"}); !strings.Contains(reason, "config.json") {
		t.Fatalf("checkManifest missing = %q, want mention of config.json", reason)
	}
	if reason := checkManifest(resources, map[string]string{
		"weights.safetensors": "0000",
		"config.json":         "ef567890",
	}); !strings.Contains(reason, "digest mismatch") {
		t.Fatalf("checkManifest mismatch = %q, want digest mismatch", reason)
	}

	if id, ok := matchIdentity([]string{"[invalid-regex", `^https://github\.com/olivaresai/`}, []string{"https://github.com/olivaresai/model"}); !ok || id != "https://github.com/olivaresai/model" {
		t.Fatalf("matchIdentity = (%q, %v)", id, ok)
	}
	if _, ok := matchIdentity(nil, []string{"user@example.com"}); ok {
		t.Fatal("matchIdentity with empty allow-list should be false")
	}
}

func TestVerifyAndVerifyAttestationBareKeyP20(t *testing.T) {
	t.Parallel()

	_, priv, pubPEM := p20GenerateEd25519(t)
	policy := TrustPolicy{Keys: []string{pubPEM}}
	digest := strings.Repeat("b2", 32)

	// Malformed bundles
	for name, raw := range map[string][]byte{
		"invalid json":       []byte("{"),
		"missing envelope":   []byte(`{"mediaType":"x"}`),
		"wrong payload type": []byte(`{"dsseEnvelope":{"payload":"e30=","payloadType":"text/plain","signatures":[{"sig":"AA=="}]}}`),
		"bad payload b64":    []byte(`{"dsseEnvelope":{"payload":"!!!","payloadType":"application/vnd.in-toto+json","signatures":[{"sig":"AA=="}]}}`),
		"bad sig b64":        []byte(`{"dsseEnvelope":{"payload":"e30=","payloadType":"application/vnd.in-toto+json","signatures":[{"sig":"!!!"}]}}`),
	} {
		t.Run("malformed/"+name, func(t *testing.T) {
			t.Parallel()
			if _, err := Verify(raw, policy, nil); !errors.Is(err, ErrMalformedBundle) {
				t.Fatalf("Verify(%s) err = %v, want ErrMalformedBundle", name, err)
			}
		})
	}

	// Valid OMS bundle
	predJSON, _ := json.Marshal(omsPredicate{
		Resources:     []resourceDescriptor{{Name: "model.bin", Digest: digest, Algorithm: "sha256"}},
		Serialization: serialization{Method: "files", HashType: "sha256"},
	})
	omsStmt := statement{
		Type:          statementTypeInToto,
		Subject:       []subject{{Name: "my-model", Digest: map[string]string{"sha256": digest}}},
		PredicateType: PredicateTypeOMSv1,
		Predicate:     predJSON,
	}
	omsBundle := p20MakeBareKeyBundle(t, priv, omsStmt, true)

	// Empty policy denies closed
	vEmpty, err := Verify(omsBundle, TrustPolicy{}, nil)
	if err != nil || vEmpty.Verified || !vEmpty.TransparencyLogPresent || vEmpty.TransparencyLogVerified {
		t.Fatalf("Verify(empty policy) = (%+v, %v)", vEmpty, err)
	}

	// Valid without resolved digests
	vNoHash, err := Verify(omsBundle, policy, nil)
	if err != nil || !vNoHash.Verified || vNoHash.ArtifactVerified || vNoHash.Method != MethodBareKey || vNoHash.ResourceCount != 1 {
		t.Fatalf("Verify(no resolved) = (%+v, %v)", vNoHash, err)
	}

	// Valid with matching resolved digests
	vMatch, err := Verify(omsBundle, policy, map[string]string{"model.bin": digest})
	if err != nil || !vMatch.Verified || !vMatch.ArtifactVerified {
		t.Fatalf("Verify(matching resolved) = (%+v, %v)", vMatch, err)
	}

	// Valid signature with mismatching resolved digest
	vDiff, err := Verify(omsBundle, policy, map[string]string{"model.bin": strings.Repeat("00", 32)})
	if err != nil || !vDiff.Verified || vDiff.ArtifactVerified {
		t.Fatalf("Verify(mismatch resolved) = (%+v, %v)", vDiff, err)
	}

	// VerifyAttestation paths
	attStmt := statement{
		Type:          statementTypeInToto,
		Subject:       []subject{{Name: "oci://example/img", Digest: map[string]string{"sha256": digest}}},
		PredicateType: PredicateTypeSLSAProvenanceV1,
		Predicate:     json.RawMessage(`{"buildDefinition":{}}`),
	}
	attBundle := p20MakeBareKeyBundle(t, priv, attStmt, false)

	if v, err := VerifyAttestation(attBundle, policy, nil, ""); err != nil || v.Verified {
		t.Fatalf("VerifyAttestation(empty allow-list) = (%+v, %v), want deny-closed", v, err)
	}
	if v, err := VerifyAttestation(attBundle, policy, []string{PredicateTypeSPDX}, ""); err != nil || v.Verified {
		t.Fatalf("VerifyAttestation(wrong predicate) = (%+v, %v), want deny-closed", v, err)
	}
	if v, err := VerifyAttestation(attBundle, policy, []string{PredicateTypeSLSAProvenanceV1}, "not-hex"); err != nil || v.Verified {
		t.Fatalf("VerifyAttestation(unusable pin) = (%+v, %v), want deny-closed", v, err)
	}
	if v, err := VerifyAttestation(attBundle, policy, []string{PredicateTypeSLSAProvenanceV1}, strings.Repeat("ff", 32)); err != nil || v.Verified {
		t.Fatalf("VerifyAttestation(wrong digest) = (%+v, %v), want deny-closed", v, err)
	}
	if v, err := VerifyAttestation(attBundle, policy, []string{PredicateTypeSLSAProvenanceV1}, "sha256:"+digest); err != nil || !v.Verified || !v.ArtifactVerified {
		t.Fatalf("VerifyAttestation(matching pin) = (%+v, %v), want verified", v, err)
	}
	if v, err := VerifyAttestation(attBundle, policy, []string{PredicateTypeSLSAProvenanceV1}, ""); err != nil || !v.Verified || v.ArtifactVerified {
		t.Fatalf("VerifyAttestation(unbound) = (%+v, %v), want verified without artifact binding", v, err)
	}
}

func TestAnchorStillTrustedAndRootMarkersP20(t *testing.T) {
	t.Parallel()

	_, _, pubPEM := p20GenerateEd25519(t)
	fp := keyFingerprint(pubPEM)

	if !AnchorStillTrusted(TrustPolicy{Keys: []string{pubPEM}}, RecordedAnchor{Method: MethodBareKey, Identity: "key:" + fp}) {
		t.Fatal("AnchorStillTrusted(bare-key retained) should be true")
	}
	if AnchorStillTrusted(TrustPolicy{Keys: []string{pubPEM}}, RecordedAnchor{Method: MethodBareKey, Identity: fp}) {
		t.Fatal("AnchorStillTrusted(bare-key without prefix) should be false")
	}
	if AnchorStillTrusted(TrustPolicy{}, RecordedAnchor{Method: MethodBareKey, Identity: "key:" + fp}) {
		t.Fatal("AnchorStillTrusted(bare-key rotated out) should be false")
	}

	root1, pem1 := p20MakeSelfSignedRoot(t, "Root One")
	root2, pem2 := p20MakeSelfSignedRoot(t, "Root Two")
	nonCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("ignored")}))
	headerPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Headers: map[string]string{"Proc-Type": "4"}, Bytes: root1.Raw}))
	bundlePEM := nonCertPEM + "\n" + headerPEM + "\n" + pem1 + "\n" + pem2

	markers := policyTrustedRootMarkers([]string{bundlePEM})
	if len(markers) != 2 {
		t.Fatalf("policyTrustedRootMarkers count = %d, want 2", len(markers))
	}
	if _, ok := markers[rootMarker(root1)]; !ok {
		t.Fatal("missing root1 marker")
	}
	if _, ok := markers[rootMarker(root2)]; !ok {
		t.Fatal("missing root2 marker")
	}

	keylessPolicy := TrustPolicy{
		Roots:             []string{bundlePEM},
		AllowedIdentities: []string{`^builder@example\.com$`},
		AllowedIssuers:    []string{"https://accounts.example.com"},
	}
	if !AnchorStillTrusted(keylessPolicy, RecordedAnchor{
		Method:   MethodSigstoreKeyless,
		Identity: "builder@example.com",
		Issuer:   "https://accounts.example.com",
		Roots:    []string{rootMarker(root2)},
	}) {
		t.Fatal("AnchorStillTrusted(keyless retained) should be true")
	}
	if AnchorStillTrusted(keylessPolicy, RecordedAnchor{
		Method:   MethodSigstoreKeyless,
		Identity: "builder@example.com",
		Issuer:   "https://accounts.example.com",
		Roots:    nil,
	}) {
		t.Fatal("AnchorStillTrusted(legacy empty roots) should be deny-closed")
	}
	if AnchorStillTrusted(keylessPolicy, RecordedAnchor{
		Method:   MethodSigstoreKeyless,
		Identity: "other@example.com",
		Issuer:   "https://accounts.example.com",
		Roots:    []string{rootMarker(root1)},
	}) {
		t.Fatal("AnchorStillTrusted(mismatched identity) should be false")
	}
	if AnchorStillTrusted(keylessPolicy, RecordedAnchor{
		Method:   MethodSigstoreKeyless,
		Identity: "builder@example.com",
		Issuer:   "https://evil.example.com",
		Roots:    []string{rootMarker(root1)},
	}) {
		t.Fatal("AnchorStillTrusted(mismatched issuer) should be false")
	}
	if AnchorStillTrusted(keylessPolicy, RecordedAnchor{Method: "unknown-method"}) {
		t.Fatal("AnchorStillTrusted(unknown method) should be false")
	}
}
