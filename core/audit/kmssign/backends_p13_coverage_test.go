// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package kmssign

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"
)

type p13DoerFunc func(*http.Request) (*http.Response, error)

func (f p13DoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func p13JSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestHashForAndNowOrP13(t *testing.T) {
	t.Parallel()

	msg := []byte("checkpoint-preimage")
	want256 := sha256.Sum256(msg)
	if got := hashFor(audit.AlgECDSAP256SHA256, msg); !bytes.Equal(got, want256[:]) {
		t.Fatalf("hashFor(P256) mismatch")
	}
	want384 := sha512.Sum384(msg)
	if got := hashFor(audit.AlgECDSAP384SHA384, msg); !bytes.Equal(got, want384[:]) {
		t.Fatalf("hashFor(P384) mismatch")
	}

	fixed := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if got := nowOr(func() time.Time { return fixed }); !got.Equal(fixed) {
		t.Fatalf("nowOr(custom) = %v, want %v", got, fixed)
	}
	if got := nowOr(nil); got.IsZero() {
		t.Fatalf("nowOr(nil) returned zero time")
	}
}

func TestNewAWSValidationAndSignP13(t *testing.T) {
	t.Parallel()

	if _, err := NewAWS(AWSConfig{KeyID: "k"}); err == nil {
		t.Fatalf("NewAWS without region should fail")
	}
	if _, err := NewAWS(AWSConfig{Region: "us-east-1"}); err == nil {
		t.Fatalf("NewAWS without key id should fail")
	}
	if _, err := NewAWS(AWSConfig{Region: "us-east-1", KeyID: "k", SigningAlgorithm: "RSASSA_PSS_SHA_256"}); err == nil {
		t.Fatalf("NewAWS with unsupported algorithm should fail")
	}

	var calls int
	wantSig := []byte{0x30, 0x06, 0x02, 0x01, 0x01, 0x02, 0x01, 0x02}
	wantPub := []byte("fake-spki-der")

	doer := p13DoerFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Authorization") == "" || req.Header.Get("X-Amz-Date") == "" {
			t.Errorf("AWS request missing SigV4 headers")
		}
		switch req.Header.Get("X-Amz-Target") {
		case "TrentService.Sign":
			return p13JSONResp(http.StatusOK, `{"Signature":"`+base64.StdEncoding.EncodeToString(wantSig)+`"}`), nil
		case "TrentService.GetPublicKey":
			return p13JSONResp(http.StatusOK, `{"PublicKey":"`+base64.StdEncoding.EncodeToString(wantPub)+`"}`), nil
		default:
			return p13JSONResp(http.StatusBadRequest, `{}`), nil
		}
	})

	signer, err := NewAWS(AWSConfig{
		Region: "eu-west-1",
		KeyID:  "arn:aws:kms:eu-west-1:123456789012:key/test",
		Creds:  AWSCreds{AccessKeyID: "AKIA" + "IOSFODNN7EXAMPLE", SecretAccessKey: "secret-key-for-unit-test"},
		Doer:   doer,
		Now:    func() time.Time { return time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("NewAWS unexpected error: %v", err)
	}
	if signer.Algorithm() != audit.AlgECDSAP256SHA256 {
		t.Fatalf("Algorithm() = %q, want %q", signer.Algorithm(), audit.AlgECDSAP256SHA256)
	}
	if signer.KeyID() != "arn:aws:kms:eu-west-1:123456789012:key/test" {
		t.Fatalf("KeyID() = %q", signer.KeyID())
	}

	ctx := context.Background()
	sig, err := signer.SignCheckpoint(ctx, []byte("hello"))
	if err != nil || !bytes.Equal(sig, wantSig) {
		t.Fatalf("SignCheckpoint = (%x, %v), want (%x, nil)", sig, err, wantSig)
	}
	pub1, err := signer.PublicKey(ctx)
	if err != nil || !bytes.Equal(pub1, wantPub) {
		t.Fatalf("PublicKey(1) = (%x, %v)", pub1, err)
	}
	pub2, err := signer.PublicKey(ctx)
	if err != nil || !bytes.Equal(pub2, wantPub) {
		t.Fatalf("PublicKey(2) = (%x, %v)", pub2, err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (PublicKey should be cached)", calls)
	}

	// Empty signature error path.
	emptySigner, err := NewAWS(AWSConfig{
		Region:           "us-east-1",
		KeyID:            "k",
		SigningAlgorithm: "ECDSA_SHA_384",
		Doer: p13DoerFunc(func(*http.Request) (*http.Response, error) {
			return p13JSONResp(http.StatusOK, `{"Signature":""}`), nil
		}),
	})
	if err != nil {
		t.Fatalf("NewAWS(P384) unexpected error: %v", err)
	}
	if emptySigner.Algorithm() != audit.AlgECDSAP384SHA384 {
		t.Fatalf("Algorithm() = %q, want P384", emptySigner.Algorithm())
	}
	if _, err := emptySigner.SignCheckpoint(ctx, []byte("x")); err == nil {
		t.Fatalf("empty AWS signature should return error")
	}
}

func TestNewGCPValidationAndSignP13(t *testing.T) {
	t.Parallel()

	if _, err := NewGCP(GCPConfig{Token: StaticToken("tok")}); err == nil {
		t.Fatalf("NewGCP without KeyVersionName should fail")
	}
	if _, err := NewGCP(GCPConfig{KeyVersionName: "proj" + "ects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1"}); err == nil {
		t.Fatalf("NewGCP without Token should fail")
	}
	if _, err := NewGCP(GCPConfig{KeyVersionName: "k", Token: StaticToken("t"), Algorithm: "UNKNOWN"}); err == nil {
		t.Fatalf("NewGCP with unsupported algorithm should fail")
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	wantSig := []byte{0x30, 0x06, 0x02, 0x01, 0x05, 0x02, 0x01, 0x06}

	var calls int
	doer := p13DoerFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Authorization") != "Bearer gcp-tok" {
			t.Errorf("unexpected Authorization header: %q", req.Header.Get("Authorization"))
		}
		if strings.HasSuffix(req.URL.Path, ":asymmetricSign") {
			return p13JSONResp(http.StatusOK, `{"signature":"`+base64.StdEncoding.EncodeToString(wantSig)+`"}`), nil
		}
		if strings.HasSuffix(req.URL.Path, "/publicKey") {
			return p13JSONResp(http.StatusOK, string(mustJSON(map[string]string{"pem": pubPEM}))), nil
		}
		return p13JSONResp(http.StatusNotFound, `{}`), nil
	})

	const keyName = "proj" + "ects/p/locations/global/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1"
	signer, err := NewGCP(GCPConfig{
		KeyVersionName: keyName,
		Token:          StaticToken("gcp-tok"),
		Doer:           doer,
		BaseURL:        "https://kms.example.test/v1",
	})
	if err != nil {
		t.Fatalf("NewGCP unexpected error: %v", err)
	}
	if signer.KeyID() != keyName || signer.Algorithm() != audit.AlgECDSAP256SHA256 {
		t.Fatalf("unexpected GCP metadata: key=%q alg=%q", signer.KeyID(), signer.Algorithm())
	}

	ctx := context.Background()
	sig, err := signer.SignCheckpoint(ctx, []byte("preimage"))
	if err != nil || !bytes.Equal(sig, wantSig) {
		t.Fatalf("SignCheckpoint = (%x, %v)", sig, err)
	}
	gotPub, err := signer.PublicKey(ctx)
	if err != nil || !bytes.Equal(gotPub, pubDER) {
		t.Fatalf("PublicKey = (%x, %v)", gotPub, err)
	}
	// Cached call should not hit doer again.
	if _, err := signer.PublicKey(ctx); err != nil {
		t.Fatalf("cached PublicKey error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}

	// Token source failure path.
	tokErrSigner, err := NewGCP(GCPConfig{
		KeyVersionName: keyName,
		Algorithm:      audit.AlgECDSAP384SHA384,
		Token:          func(context.Context) (string, error) { return "", errors.New("token boom") },
		Doer:           doer,
	})
	if err != nil {
		t.Fatalf("NewGCP(P384) unexpected error: %v", err)
	}
	if _, err := tokErrSigner.SignCheckpoint(ctx, []byte("x")); err == nil || !strings.Contains(err.Error(), "token boom") {
		t.Fatalf("expected token error, got %v", err)
	}
}

func TestNewAzureValidationAndSignP13(t *testing.T) {
	t.Parallel()

	if _, err := NewAzure(AzureConfig{KeyName: "k", Token: StaticToken("t")}); err == nil {
		t.Fatalf("NewAzure without VaultURL should fail")
	}
	if _, err := NewAzure(AzureConfig{VaultURL: "https://v.vault.azure.net", Token: StaticToken("t")}); err == nil {
		t.Fatalf("NewAzure without KeyName should fail")
	}
	if _, err := NewAzure(AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "k"}); err == nil {
		t.Fatalf("NewAzure without Token should fail")
	}
	if _, err := NewAzure(AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "k", Token: StaticToken("t"), Algorithm: "BAD"}); err == nil {
		t.Fatalf("NewAzure with unsupported algorithm should fail")
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	rawRS := make([]byte, 64)
	rawRS[31] = 7
	rawRS[63] = 9
	pubBytes, err := priv.PublicKey.Bytes()
	if err != nil {
		t.Fatalf("PublicKey.Bytes: %v", err)
	}
	xBytes := pubBytes[1:33]
	yBytes := pubBytes[33:65]

	var calls int
	doer := p13DoerFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method == http.MethodPost && strings.Contains(req.URL.Path, "/sign") {
			return p13JSONResp(http.StatusOK, `{"value":"`+base64.RawURLEncoding.EncodeToString(rawRS)+`"}`), nil
		}
		if req.Method == http.MethodGet {
			return p13JSONResp(http.StatusOK, string(mustJSON(map[string]any{
				"key": map[string]string{
					"kty": "EC",
					"crv": "P-256",
					"x":   base64.RawURLEncoding.EncodeToString(xBytes),
					"y":   base64.RawURLEncoding.EncodeToString(yBytes),
				},
			}))), nil
		}
		return p13JSONResp(http.StatusInternalServerError, `{}`), nil
	})

	az, err := NewAzure(AzureConfig{
		VaultURL:   "https://myvault.vault.azure.net/",
		KeyName:    "ledger-key",
		KeyVersion: "v1",
		Token:      StaticToken("az-tok"),
		Doer:       doer,
	})
	if err != nil {
		t.Fatalf("NewAzure unexpected error: %v", err)
	}
	if az.KeyID() != "https://myvault.vault.azure.net/keys/ledger-key/v1" {
		t.Fatalf("KeyID() = %q", az.KeyID())
	}
	if az.Algorithm() != audit.AlgECDSAP256SHA256 {
		t.Fatalf("Algorithm() = %q", az.Algorithm())
	}

	ctx := context.Background()
	derSig, err := az.SignCheckpoint(ctx, []byte("preimage"))
	if err != nil {
		t.Fatalf("SignCheckpoint unexpected error: %v", err)
	}
	var parsed struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(derSig, &parsed); err != nil {
		t.Fatalf("ASN.1 unmarshal Azure DER sig: %v", err)
	}
	if parsed.R.Int64() != 7 || parsed.S.Int64() != 9 {
		t.Fatalf("decoded (R,S) = (%v,%v), want (7,9)", parsed.R, parsed.S)
	}

	pubDER, err := az.PublicKey(ctx)
	if err != nil || len(pubDER) == 0 {
		t.Fatalf("PublicKey = (%d bytes, %v)", len(pubDER), err)
	}
	if _, err := x509.ParsePKIXPublicKey(pubDER); err != nil {
		t.Fatalf("ParsePKIXPublicKey(Azure): %v", err)
	}
	// Cached call should not hit doer again.
	if _, err := az.PublicKey(ctx); err != nil {
		t.Fatalf("cached PublicKey error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}

	// Non-EC key type rejection and KeyID without version.
	badKeyAz, err := NewAzure(AzureConfig{
		VaultURL:  "https://myvault.vault.azure.net",
		KeyName:   "rsa-key",
		Algorithm: audit.AlgECDSAP384SHA384,
		Token:     StaticToken("t"),
		Doer: p13DoerFunc(func(*http.Request) (*http.Response, error) {
			return p13JSONResp(http.StatusOK, `{"key":{"kty":"RSA"}}`), nil
		}),
	})
	if err != nil {
		t.Fatalf("NewAzure(P384) error: %v", err)
	}
	if badKeyAz.KeyID() != "https://myvault.vault.azure.net/keys/rsa-key" {
		t.Fatalf("KeyID() without version = %q", badKeyAz.KeyID())
	}
	if _, err := badKeyAz.PublicKey(ctx); err == nil {
		t.Fatalf("non-EC Azure JWK should fail")
	}
}
