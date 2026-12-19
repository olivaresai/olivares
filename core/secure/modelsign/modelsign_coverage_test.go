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
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestVerifySignatureAlgorithms(t *testing.T) {
	msg := []byte("modelsign-test-preimage")

	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edSig := ed25519.Sign(edPriv, msg)

	p256Priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p256Sum := sha256.Sum256(msg)
	p256Sig, err := ecdsa.SignASN1(rand.Reader, p256Priv, p256Sum[:])
	if err != nil {
		t.Fatal(err)
	}

	p384Priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p384Sum := sha512.Sum384(msg)
	p384Sig, err := ecdsa.SignASN1(rand.Reader, p384Priv, p384Sum[:])
	if err != nil {
		t.Fatal(err)
	}

	p521Priv, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p521Sum := sha512.Sum512(msg)
	p521Sig, err := ecdsa.SignASN1(rand.Reader, p521Priv, p521Sum[:])
	if err != nil {
		t.Fatal(err)
	}

	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaSum := sha256.Sum256(msg)
	rsaPKCS1Sig, err := rsa.SignPKCS1v15(rand.Reader, rsaPriv, crypto.SHA256, rsaSum[:])
	if err != nil {
		t.Fatal(err)
	}
	rsaPSSSig, err := rsa.SignPSS(rand.Reader, rsaPriv, crypto.SHA256, rsaSum[:], nil)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		pub     crypto.PublicKey
		msg     []byte
		sig     []byte
		wantErr bool
	}{
		{name: "ed25519 valid", pub: edPub, msg: msg, sig: edSig},
		{name: "ed25519 tampered", pub: edPub, msg: []byte("other"), sig: edSig, wantErr: true},
		{name: "ecdsa P-256 valid", pub: &p256Priv.PublicKey, msg: msg, sig: p256Sig},
		{name: "ecdsa P-256 tampered", pub: &p256Priv.PublicKey, msg: []byte("other"), sig: p256Sig, wantErr: true},
		{name: "ecdsa P-384 valid", pub: &p384Priv.PublicKey, msg: msg, sig: p384Sig},
		{name: "ecdsa P-521 valid", pub: &p521Priv.PublicKey, msg: msg, sig: p521Sig},
		{name: "rsa PKCS1v15 valid", pub: &rsaPriv.PublicKey, msg: msg, sig: rsaPKCS1Sig},
		{name: "rsa PSS valid", pub: &rsaPriv.PublicKey, msg: msg, sig: rsaPSSSig},
		{name: "rsa tampered", pub: &rsaPriv.PublicKey, msg: []byte("other"), sig: rsaPSSSig, wantErr: true},
		{name: "unsupported key type", pub: "not-a-key", msg: msg, sig: edSig, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifySignature(tc.pub, tc.msg, tc.sig)
			if (err != nil) != tc.wantErr {
				t.Fatalf("verifySignature err = %v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestHashForCurveSizes(t *testing.T) {
	cases := []struct {
		bits     int
		wantSize int
	}{
		{bits: 256, wantSize: sha256.Size},
		{bits: 384, wantSize: sha512.Size384},
		{bits: 521, wantSize: sha512.Size},
	}
	for _, tc := range cases {
		if got := hashFor(tc.bits).Size(); got != tc.wantSize {
			t.Errorf("hashFor(%d).Size() = %d, want %d", tc.bits, got, tc.wantSize)
		}
	}
}

func TestCheckManifestMatrix(t *testing.T) {
	cases := []struct {
		name      string
		resources []resourceDescriptor
		resolved  map[string]string
		wantSub   string
	}{
		{
			name:      "empty resources succeeds",
			resources: nil,
			resolved:  map[string]string{},
		},
		{
			name:      "exact match succeeds",
			resources: []resourceDescriptor{{Name: "weights.bin", Digest: "abcdef"}},
			resolved:  map[string]string{"weights.bin": "abcdef"},
		},
		{
			name:      "case-insensitive trimmed match succeeds",
			resources: []resourceDescriptor{{Name: "weights.bin", Digest: "ABCDEF"}},
			resolved:  map[string]string{"weights.bin": "  abcdef  "},
		},
		{
			name:      "missing file fails",
			resources: []resourceDescriptor{{Name: "missing.bin", Digest: "abcdef"}},
			resolved:  map[string]string{"other.bin": "abcdef"},
			wantSub:   "no resolved digest supplied",
		},
		{
			name:      "digest mismatch fails",
			resources: []resourceDescriptor{{Name: "weights.bin", Digest: "abcdef"}},
			resolved:  map[string]string{"weights.bin": "123456"},
			wantSub:   "digest mismatch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := checkManifest(tc.resources, tc.resolved)
			if tc.wantSub == "" {
				if got != "" {
					t.Fatalf("checkManifest = %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("checkManifest = %q, want substring %q", got, tc.wantSub)
			}
		})
	}
}

func TestCertSANsAndCertIssuer(t *testing.T) {
	u, err := url.Parse("https://github.com/org/repo/.github/workflows/release.yml@refs/tags/v1")
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		URIs:           []*url.URL{u},
		EmailAddresses: []string{"builder@example.test"},
		DNSNames:       []string{"release.example.test"},
	}
	sans := certSANs(cert)
	if len(sans) != 3 || sans[0] != u.String() || sans[1] != "builder@example.test" || sans[2] != "release.example.test" {
		t.Fatalf("certSANs = %v", sans)
	}

	v2DER, err := asn1.Marshal("https://token.actions.githubusercontent.com")
	if err != nil {
		t.Fatal(err)
	}
	issuerCases := []struct {
		name string
		exts []pkix.Extension
		want string
	}{
		{name: "no extensions", exts: nil, want: ""},
		{
			name: "v1 raw issuer",
			exts: []pkix.Extension{{Id: oidFulcioIssuerV1, Value: []byte("https://accounts.google.com")}},
			want: "https://accounts.google.com",
		},
		{
			name: "v2 DER issuer preferred over v1",
			exts: []pkix.Extension{
				{Id: oidFulcioIssuerV1, Value: []byte("https://old.example.test")},
				{Id: oidFulcioIssuerV2, Value: v2DER},
			},
			want: "https://token.actions.githubusercontent.com",
		},
		{
			name: "invalid v2 DER falls back to v1",
			exts: []pkix.Extension{
				{Id: oidFulcioIssuerV2, Value: []byte{0xff, 0xff}},
				{Id: oidFulcioIssuerV1, Value: []byte("https://fallback.example.test")},
			},
			want: "https://fallback.example.test",
		},
	}
	for _, tc := range issuerCases {
		t.Run(tc.name, func(t *testing.T) {
			c := &x509.Certificate{Extensions: tc.exts}
			if got := certIssuer(c); got != tc.want {
				t.Fatalf("certIssuer = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMatchIdentityAndContains(t *testing.T) {
	idCases := []struct {
		name    string
		allowed []string
		sans    []string
		wantID  string
		wantOK  bool
	}{
		{name: "empty allowed denies", allowed: nil, sans: []string{"alice@example.test"}, wantOK: false},
		{name: "invalid regexp skipped safely", allowed: []string{"[unclosed", `^alice@example\.test$`}, sans: []string{"alice@example.test"}, wantID: "alice@example.test", wantOK: true},
		{name: "no SAN matches", allowed: []string{`^bob@`}, sans: []string{"alice@example.test"}, wantOK: false},
	}
	for _, tc := range idCases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := matchIdentity(tc.allowed, tc.sans)
			if ok != tc.wantOK || got != tc.wantID {
				t.Fatalf("matchIdentity = (%q, %v), want (%q, %v)", got, ok, tc.wantID, tc.wantOK)
			}
		})
	}

	if !contains([]string{"a", "b"}, "b") || contains([]string{"a", "b"}, "c") || contains(nil, "a") {
		t.Fatal("contains returned unexpected result")
	}
}

func selfSignedCertPEM(t *testing.T, cn string) (string, *x509.Certificate) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return string(pemBytes), cert
}

func TestParsePublicKeyFingerprintAndPolicyRoots(t *testing.T) {
	if _, err := parsePublicKey("not a pem"); err == nil {
		t.Fatal("parsePublicKey accepted non-PEM")
	}
	badDER := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("corrupt")}))
	if _, err := parsePublicKey(badDER); err == nil {
		t.Fatal("parsePublicKey accepted corrupt DER")
	}

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkixDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER}))
	if _, err := parsePublicKey(pubPEM); err != nil {
		t.Fatalf("parsePublicKey valid PEM: %v", err)
	}

	if fp := keyFingerprint(pubPEM); len(fp) != 64 {
		t.Fatalf("PEM keyFingerprint len = %d, want 64", len(fp))
	}
	if fp := keyFingerprint("raw-non-pem"); len(fp) != 64 {
		t.Fatalf("non-PEM keyFingerprint len = %d, want 64", len(fp))
	}

	pem1, cert1 := selfSignedCertPEM(t, "root-1")
	pem2, cert2 := selfSignedCertPEM(t, "root-2")
	nonCert := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER}))
	corruptCert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("bad")}))
	bundle := pem1 + nonCert + corruptCert + pem2

	markers := policyTrustedRootMarkers([]string{bundle, "trailing-garbage"})
	if len(markers) != 2 {
		t.Fatalf("policyTrustedRootMarkers len = %d, want 2", len(markers))
	}
	if _, ok := markers[rootMarker(cert1)]; !ok {
		t.Errorf("missing root1 marker")
	}
	if _, ok := markers[rootMarker(cert2)]; !ok {
		t.Errorf("missing root2 marker")
	}
}

func TestAnchorStillTrustedEdgeCases(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkixDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER}))
	fp := keyFingerprint(pubPEM)

	rootPEM, rootCert := selfSignedCertPEM(t, "ca-root")
	rm := rootMarker(rootCert)

	cases := []struct {
		name   string
		policy TrustPolicy
		anchor RecordedAnchor
		want   bool
	}{
		{
			name:   "unknown method denied",
			policy: TrustPolicy{Keys: []string{pubPEM}},
			anchor: RecordedAnchor{Method: "unknown", Identity: "key:" + fp},
			want:   false,
		},
		{
			name:   "bare key without prefix denied",
			policy: TrustPolicy{Keys: []string{pubPEM}},
			anchor: RecordedAnchor{Method: MethodBareKey, Identity: fp},
			want:   false,
		},
		{
			name:   "bare key with empty fingerprint denied",
			policy: TrustPolicy{Keys: []string{pubPEM}},
			anchor: RecordedAnchor{Method: MethodBareKey, Identity: "key:"},
			want:   false,
		},
		{
			name:   "bare key present trusted",
			policy: TrustPolicy{Keys: []string{pubPEM}},
			anchor: RecordedAnchor{Method: MethodBareKey, Identity: "key:" + fp},
			want:   true,
		},
		{
			name:   "bare key rotated out denied",
			policy: TrustPolicy{Keys: nil},
			anchor: RecordedAnchor{Method: MethodBareKey, Identity: "key:" + fp},
			want:   false,
		},
		{
			name:   "pki with empty policy roots denied",
			policy: TrustPolicy{},
			anchor: RecordedAnchor{Method: MethodCertificatePKI, Roots: []string{rm}},
			want:   false,
		},
		{
			name:   "pki legacy anchor with no recorded roots denied",
			policy: TrustPolicy{Roots: []string{rootPEM}},
			anchor: RecordedAnchor{Method: MethodCertificatePKI, Roots: nil},
			want:   false,
		},
		{
			name:   "keyless matching root identity and issuer trusted",
			policy: TrustPolicy{Roots: []string{rootPEM}, AllowedIdentities: []string{`^https://github\.com/org/`}, AllowedIssuers: []string{"https://token.actions.githubusercontent.com"}},
			anchor: RecordedAnchor{Method: MethodSigstoreKeyless, Roots: []string{rm}, Identity: "https://github.com/org/repo", Issuer: "https://token.actions.githubusercontent.com"},
			want:   true,
		},
		{
			name:   "keyless identity mismatch denied",
			policy: TrustPolicy{Roots: []string{rootPEM}, AllowedIdentities: []string{`^https://github\.com/other/`}},
			anchor: RecordedAnchor{Method: MethodSigstoreKeyless, Roots: []string{rm}, Identity: "https://github.com/org/repo"},
			want:   false,
		},
		{
			name:   "keyless issuer mismatch denied",
			policy: TrustPolicy{Roots: []string{rootPEM}, AllowedIssuers: []string{"https://accounts.google.com"}},
			anchor: RecordedAnchor{Method: MethodSigstoreKeyless, Roots: []string{rm}, Identity: "https://github.com/org/repo", Issuer: "https://token.actions.githubusercontent.com"},
			want:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AnchorStillTrusted(tc.policy, tc.anchor); got != tc.want {
				t.Fatalf("AnchorStillTrusted = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVerifyAttestationNoSubjectsAndMalformed(t *testing.T) {
	t.Run("malformed bundle returns ErrMalformedBundle", func(t *testing.T) {
		_, err := VerifyAttestation([]byte("{not-json"), TrustPolicy{}, []string{PredicateTypeSPDX}, "")
		if !errors.Is(err, ErrMalformedBundle) {
			t.Fatalf("err = %v, want ErrMalformedBundle", err)
		}
	})

	t.Run("statement with zero subjects is refused", func(t *testing.T) {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		st := statement{
			Type:          statementTypeInToto,
			Subject:       nil,
			PredicateType: PredicateTypeSPDX,
			Predicate:     json.RawMessage(`{}`),
		}
		payload, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		bundleJSON, pubPEM := bareKeyBundle(t, payload, signPAE(t, priv, payload), pub)
		v, err := VerifyAttestation(bundleJSON, TrustPolicy{Keys: []string{pubPEM}}, []string{PredicateTypeSPDX}, "")
		if err != nil || v.Verified {
			t.Fatalf("zero-subject attestation must be refused, got %+v err=%v", v, err)
		}
		if !strings.Contains(v.Reason, "no subjects") {
			t.Fatalf("Reason = %q, want substring %q", v.Reason, "no subjects")
		}
	})
}
