// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func edgeEncodePKIXPEM(t *testing.T, pub crypto.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestCheckIssuerAudienceTimeAndMatchingEdges(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	nowTS := model.NewTimestamp(now)

	basePub := SETPublisher{
		Enabled:   true,
		Issuer:    "https://idp.example.test",
		Audiences: []string{"https://rp-a.example.test", "https://rp-b.example.test"},
	}
	baseEnv := SETEnvelope{
		Typ:      "secevent+jwt",
		Issuer:   basePub.Issuer,
		Audience: []string{"https://rp-b.example.test"},
		JTI:      "jti-123",
		IssuedAt: now.Unix(),
	}

	cases := []struct {
		name    string
		modPub  func(*SETPublisher)
		modEnv  func(*SETEnvelope)
		wantErr error
	}{
		{
			name: "second audience matches",
		},
		{
			name:   "mixed-case typ without prefix accepted",
			modEnv: func(e *SETEnvelope) { e.Typ = "SecEvent+JWT" },
		},
		{
			name:    "issuer mismatch rejected",
			modEnv:  func(e *SETEnvelope) { e.Issuer = "https://other.example.test" },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:    "disjoint audiences rejected",
			modEnv:  func(e *SETEnvelope) { e.Audience = []string{"https://wrong.example.test"} },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:    "empty envelope audience rejected",
			modEnv:  func(e *SETEnvelope) { e.Audience = nil },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:   "default skew +120s boundary accepted",
			modEnv: func(e *SETEnvelope) { e.IssuedAt = now.Add(120 * time.Second).Unix() },
		},
		{
			name:    "default skew +121s rejected as future iat",
			modEnv:  func(e *SETEnvelope) { e.IssuedAt = now.Add(121 * time.Second).Unix() },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:   "custom skew allows +300s",
			modPub: func(p *SETPublisher) { p.MaxClockSkewSeconds = 300 },
			modEnv: func(e *SETEnvelope) { e.IssuedAt = now.Add(300 * time.Second).Unix() },
		},
		{
			name:    "custom skew rejects +301s",
			modPub:  func(p *SETPublisher) { p.MaxClockSkewSeconds = 300 },
			modEnv:  func(e *SETEnvelope) { e.IssuedAt = now.Add(301 * time.Second).Unix() },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:   "default max age -3600s boundary accepted",
			modEnv: func(e *SETEnvelope) { e.IssuedAt = now.Add(-3600 * time.Second).Unix() },
		},
		{
			name:    "default max age -3601s rejected as stale",
			modEnv:  func(e *SETEnvelope) { e.IssuedAt = now.Add(-3601 * time.Second).Unix() },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:    "custom max age rejects older iat",
			modPub:  func(p *SETPublisher) { p.MaxAgeSeconds = 60 },
			modEnv:  func(e *SETEnvelope) { e.IssuedAt = now.Add(-61 * time.Second).Unix() },
			wantErr: ErrSCIMSetIssuer,
		},
		{
			name:    "exp at now-skew boundary rejected",
			modEnv:  func(e *SETEnvelope) { e.ExpiresAt = now.Add(-120 * time.Second).Unix() },
			wantErr: ErrSETClaims,
		},
		{
			name:   "exp inside skew grace accepted",
			modEnv: func(e *SETEnvelope) { e.ExpiresAt = now.Add(-119 * time.Second).Unix() },
		},
		{
			name:    "negative iat rejected",
			modEnv:  func(e *SETEnvelope) { e.IssuedAt = -1 },
			wantErr: ErrSETClaims,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pub := basePub
			env := baseEnv
			if tc.modPub != nil {
				tc.modPub(&pub)
			}
			if tc.modEnv != nil {
				tc.modEnv(&env)
			}
			err := checkIssuerAudience(pub, env, nowTS)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("checkIssuerAudience() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("checkIssuerAudience() = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestVerifySETSignatureAllAlgorithmsAndKidStrictness(t *testing.T) {
	input := []byte("eyJhbG" + "ciOiJFUzI1NiJ9.eyJqdGkiOiIxIn0")

	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA: %v", err)
	}
	rsaPEM := edgeEncodePKIXPEM(t, &rsaPriv.PublicKey)

	p256Priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256: %v", err)
	}
	p256PEM := edgeEncodePKIXPEM(t, &p256Priv.PublicKey)

	p384Priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-384: %v", err)
	}
	p384PEM := edgeEncodePKIXPEM(t, &p384Priv.PublicKey)

	p521Priv, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-521: %v", err)
	}
	p521PEM := edgeEncodePKIXPEM(t, &p521Priv.PublicKey)

	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519: %v", err)
	}
	edPEM := edgeEncodePKIXPEM(t, edPub)

	signECDSA := func(t *testing.T, alg string, priv *ecdsa.PrivateKey) []byte {
		t.Helper()
		_, hashed := digest(alg, input)
		r, s, err := ecdsa.Sign(rand.Reader, priv, hashed)
		if err != nil {
			t.Fatalf("ecdsa.Sign(%s): %v", alg, err)
		}
		n := (priv.Curve.Params().BitSize + 7) / 8
		sig := make([]byte, 2*n)
		r.FillBytes(sig[:n])
		s.FillBytes(sig[n:])
		return sig
	}
	signRS := func(t *testing.T, alg string) []byte {
		t.Helper()
		ch, hashed := digest(alg, input)
		sig, err := rsa.SignPKCS1v15(rand.Reader, rsaPriv, ch, hashed)
		if err != nil {
			t.Fatalf("rsa.SignPKCS1v15(%s): %v", alg, err)
		}
		return sig
	}
	signPS := func(t *testing.T, alg string) []byte {
		t.Helper()
		ch, hashed := digest(alg, input)
		sig, err := rsa.SignPSS(rand.Reader, rsaPriv, ch, hashed, &rsa.PSSOptions{
			SaltLength: rsa.PSSSaltLengthEqualsHash,
			Hash:       ch,
		})
		if err != nil {
			t.Fatalf("rsa.SignPSS(%s): %v", alg, err)
		}
		return sig
	}

	algCases := []struct {
		alg string
		pem string
		sig []byte
	}{
		{alg: "RS256", pem: rsaPEM, sig: signRS(t, "RS256")},
		{alg: "RS384", pem: rsaPEM, sig: signRS(t, "RS384")},
		{alg: "RS512", pem: rsaPEM, sig: signRS(t, "RS512")},
		{alg: "PS256", pem: rsaPEM, sig: signPS(t, "PS256")},
		{alg: "PS384", pem: rsaPEM, sig: signPS(t, "PS384")},
		{alg: "PS512", pem: rsaPEM, sig: signPS(t, "PS512")},
		{alg: "ES256", pem: p256PEM, sig: signECDSA(t, "ES256", p256Priv)},
		{alg: "ES384", pem: p384PEM, sig: signECDSA(t, "ES384", p384Priv)},
		{alg: "ES512", pem: p521PEM, sig: signECDSA(t, "ES512", p521Priv)},
		{alg: "EdDSA", pem: edPEM, sig: ed25519.Sign(edPriv, input)},
	}

	for _, tc := range algCases {
		t.Run("accept "+tc.alg, func(t *testing.T) {
			pub := SETPublisher{Keys: []SETVerificationKey{{Kid: "k1", Alg: tc.alg, PEM: tc.pem}}}
			env := SETEnvelope{Alg: tc.alg, Kid: "k1", SigningInput: input, Signature: tc.sig}
			if err := verifySETSignature(pub, env); err != nil {
				t.Fatalf("verifySETSignature(%s) = %v, want nil", tc.alg, err)
			}

			// Tampered payload must fail.
			bad := env
			bad.SigningInput = append(append([]byte(nil), input...), 'x')
			if err := verifySETSignature(pub, bad); !errors.Is(err, ErrSCIMSetSignature) {
				t.Fatalf("tampered verifySETSignature(%s) = %v, want ErrSCIMSetSignature", tc.alg, err)
			}
		})
	}

	edSig := ed25519.Sign(edPriv, input)
	es256Sig := signECDSA(t, "ES256", p256Priv)

	edgeCases := []struct {
		name    string
		pub     SETPublisher
		env     SETEnvelope
		wantErr error
	}{
		{
			name:    "kid-bearing SET never falls back to keyless key",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Kid: "", Alg: "EdDSA", PEM: edPEM}}},
			env:     SETEnvelope{Alg: "EdDSA", Kid: "k-other", SigningInput: input, Signature: edSig},
			wantErr: ErrSCIMSetSignature,
		},
		{
			name: "kidless SET tries keyed candidates with matching alg",
			pub: SETPublisher{Keys: []SETVerificationKey{
				{Kid: "bad-pem", Alg: "EdDSA", PEM: "not-a-pem"},
				{Kid: "k-ed", Alg: "EdDSA", PEM: edPEM},
			}},
			env: SETEnvelope{Alg: "EdDSA", Kid: "", SigningInput: input, Signature: edSig},
		},
		{
			name:    "algorithm none is rejected",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Alg: "none", PEM: edPEM}}},
			env:     SETEnvelope{Alg: "none", SigningInput: input, Signature: nil},
			wantErr: ErrSCIMSetSignature,
		},
		{
			name:    "symmetric HS256 is rejected",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Alg: "HS256", PEM: edPEM}}},
			env:     SETEnvelope{Alg: "HS256", SigningInput: input, Signature: []byte("hmac")},
			wantErr: ErrSCIMSetSignature,
		},
		{
			name:    "key algorithm mismatch rejected",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Kid: "k1", Alg: "ES256", PEM: edPEM}}},
			env:     SETEnvelope{Alg: "EdDSA", Kid: "k1", SigningInput: input, Signature: edSig},
			wantErr: ErrSCIMSetSignature,
		},
		{
			name:    "wrong key type for RS256 rejected",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Kid: "k1", Alg: "RS256", PEM: edPEM}}},
			env:     SETEnvelope{Alg: "RS256", Kid: "k1", SigningInput: input, Signature: edSig},
			wantErr: ErrSCIMSetSignature,
		},
		{
			name:    "wrong key type for EdDSA rejected",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Kid: "k1", Alg: "EdDSA", PEM: rsaPEM}}},
			env:     SETEnvelope{Alg: "EdDSA", Kid: "k1", SigningInput: input, Signature: edSig},
			wantErr: ErrSCIMSetSignature,
		},
		{
			name:    "truncated ES256 raw R||S length rejected",
			pub:     SETPublisher{Keys: []SETVerificationKey{{Kid: "k1", Alg: "ES256", PEM: p256PEM}}},
			env:     SETEnvelope{Alg: "ES256", Kid: "k1", SigningInput: input, Signature: es256Sig[:63]},
			wantErr: ErrSCIMSetSignature,
		},
	}

	for _, tc := range edgeCases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifySETSignature(tc.pub, tc.env)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("verifySETSignature() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("verifySETSignature() = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidatePublisherKeys(t *testing.T) {
	edPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edPEM := edgeEncodePKIXPEM(t, edPub)
	badDERPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("corrupt")}))

	cases := []struct {
		name    string
		keys    []SETVerificationKey
		wantErr error
	}{
		{name: "empty key slice accepted", keys: nil},
		{name: "valid EdDSA key accepted", keys: []SETVerificationKey{{Kid: "k1", Alg: "EdDSA", PEM: edPEM}}},
		{name: "rejected none algorithm", keys: []SETVerificationKey{{Alg: "none", PEM: edPEM}}, wantErr: ErrSCIMSetSignature},
		{name: "rejected HS256 algorithm", keys: []SETVerificationKey{{Alg: "HS256", PEM: edPEM}}, wantErr: ErrSCIMSetSignature},
		{name: "non-PEM string rejected", keys: []SETVerificationKey{{Alg: "EdDSA", PEM: "not-a-pem"}}, wantErr: ErrSCIMSetSignature},
		{name: "corrupt DER inside PEM rejected", keys: []SETVerificationKey{{Alg: "EdDSA", PEM: badDERPEM}}, wantErr: ErrSCIMSetSignature},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePublisherKeys(SETPublisher{Keys: tc.keys})
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidatePublisherKeys() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidatePublisherKeys() = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
