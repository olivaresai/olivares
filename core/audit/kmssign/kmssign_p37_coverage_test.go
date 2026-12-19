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
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"
)

type p37DoerFunc func(*http.Request) (*http.Response, error)

func (f p37DoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func p37JSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestConstructorsValidationP37(t *testing.T) {
	if _, err := NewAWS(AWSConfig{KeyID: "k1"}); err == nil {
		t.Error("NewAWS without Region succeeded")
	}
	if _, err := NewAWS(AWSConfig{Region: "us-east-1"}); err == nil {
		t.Error("NewAWS without KeyID succeeded")
	}
	if _, err := NewAWS(AWSConfig{Region: "us-east-1", KeyID: "k1", SigningAlgorithm: "RSASSA_PSS_SHA_256"}); err == nil {
		t.Error("NewAWS with unsupported SigningAlgorithm succeeded")
	}
	aws384, err := NewAWS(AWSConfig{Region: "eu-west-1", KeyID: "arn:aws:kms:eu-west-1:123:key/abc", SigningAlgorithm: "ECDSA_SHA_384"})
	if err != nil {
		t.Fatalf("NewAWS P-384 failed: %v", err)
	}
	if aws384.Algorithm() != audit.AlgECDSAP384SHA384 || aws384.KeyID() != "arn:aws:kms:eu-west-1:123:key/abc" {
		t.Errorf("aws384 metadata = (%q, %q)", aws384.Algorithm(), aws384.KeyID())
	}

	if _, err := NewGCP(GCPConfig{Token: StaticToken("tok")}); err == nil {
		t.Error("NewGCP without KeyVersionName succeeded")
	}
	if _, err := NewGCP(GCPConfig{KeyVersionName: "proj" + "ects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1"}); err == nil {
		t.Error("NewGCP without Token succeeded")
	}
	if _, err := NewGCP(GCPConfig{KeyVersionName: "k", Token: StaticToken("tok"), Algorithm: audit.AlgEd25519}); err == nil {
		t.Error("NewGCP with unsupported Algorithm succeeded")
	}

	if _, err := NewAzure(AzureConfig{KeyName: "k", Token: StaticToken("tok")}); err == nil {
		t.Error("NewAzure without VaultURL succeeded")
	}
	if _, err := NewAzure(AzureConfig{VaultURL: "https://v.vault.azure.net", Token: StaticToken("tok")}); err == nil {
		t.Error("NewAzure without KeyName succeeded")
	}
	if _, err := NewAzure(AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "k"}); err == nil {
		t.Error("NewAzure without Token succeeded")
	}
	if _, err := NewAzure(AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "k", Token: StaticToken("tok"), Algorithm: audit.AlgEd25519}); err == nil {
		t.Error("NewAzure with unsupported Algorithm succeeded")
	}
}

func TestAWSSignAndPublicKeyCachingP37(t *testing.T) {
	fixedTime := time.Date(2026, 6, 1, 15, 0, 0, 0, time.UTC)
	wantSig := []byte("aws-der-signature")
	wantPub := []byte("aws-spki-der")
	pubCalls := 0

	doer := p37DoerFunc(func(req *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Errorf("missing SigV4 Authorization header: %q", req.Header.Get("Authorization"))
		}
		if req.Header.Get("X-Amz-Security-Token") != "sess-tok" {
			t.Errorf("X-Amz-Security-Token = %q, want sess-tok", req.Header.Get("X-Amz-Security-Token"))
		}
		switch req.Header.Get("X-Amz-Target") {
		case "TrentService.Sign":
			var body map[string]string
			raw, _ := io.ReadAll(req.Body)
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("unmarshal AWS request: %v", err)
			}
			if body["MessageType"] != "DIGEST" || body["SigningAlgorithm"] != "ECDSA_SHA_256" {
				t.Errorf("unexpected AWS Sign body: %+v", body)
			}
			return p37JSONResp(http.StatusOK, `{"Signature":"`+base64.StdEncoding.EncodeToString(wantSig)+`"}`), nil
		case "TrentService.GetPublicKey":
			pubCalls++
			return p37JSONResp(http.StatusOK, `{"PublicKey":"`+base64.StdEncoding.EncodeToString(wantPub)+`"}`), nil
		default:
			return p37JSONResp(http.StatusBadRequest, `{}`), nil
		}
	})

	a, err := NewAWS(AWSConfig{
		Region:   "us-west-2",
		KeyID:    "key-123",
		Creds:    AWSCreds{AccessKeyID: "AKIAEXAMPLE", SecretAccessKey: "secret", SessionToken: "sess-tok"},
		Doer:     doer,
		Endpoint: "https://kms.local.test/",
		Now:      func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("NewAWS: %v", err)
	}

	sig, err := a.SignCheckpoint(context.Background(), []byte("checkpoint-preimage"))
	if err != nil || !bytes.Equal(sig, wantSig) {
		t.Fatalf("SignCheckpoint = (%q, %v), want %q", sig, err, wantSig)
	}

	pub1, err := a.PublicKey(context.Background())
	if err != nil || !bytes.Equal(pub1, wantPub) {
		t.Fatalf("PublicKey(1) = (%q, %v)", pub1, err)
	}
	pub2, err := a.PublicKey(context.Background())
	if err != nil || !bytes.Equal(pub2, wantPub) || pubCalls != 1 {
		t.Fatalf("PublicKey(2) = (%q, %v), pubCalls=%d want 1", pub2, err, pubCalls)
	}

	// Empty signature is rejected.
	emptyAWS, _ := NewAWS(AWSConfig{
		Region:   "us-west-2",
		KeyID:    "key-123",
		Endpoint: "https://kms.local.test/",
		Doer: p37DoerFunc(func(*http.Request) (*http.Response, error) {
			return p37JSONResp(http.StatusOK, `{"Signature":""}`), nil
		}),
	})
	if _, err := emptyAWS.SignCheckpoint(context.Background(), []byte("x")); err == nil {
		t.Error("empty AWS signature succeeded, want error")
	}
}

func TestGCPSignAndPublicKeyValidationP37(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	wantSig := []byte("gcp-der-sig")
	pubCalls := 0

	doer := p37DoerFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer gcp-tok" {
			t.Errorf("Authorization = %q, want Bearer gcp-tok", req.Header.Get("Authorization"))
		}
		if strings.HasSuffix(req.URL.Path, ":asymmetricSign") {
			raw, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(raw), `"sha384"`) {
				t.Errorf("expected sha384 digest field in %s", string(raw))
			}
			return p37JSONResp(http.StatusOK, `{"signature":"`+base64.StdEncoding.EncodeToString(wantSig)+`"}`), nil
		}
		pubCalls++
		payload, _ := json.Marshal(map[string]string{"pem": string(pemBytes)})
		return p37JSONResp(http.StatusOK, string(payload)), nil
	})

	g, err := NewGCP(GCPConfig{
		KeyVersionName: "proj" + "ects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1",
		Token:          StaticToken("gcp-tok"),
		Algorithm:      audit.AlgECDSAP384SHA384,
		Doer:           doer,
		BaseURL:        "https://kms.local.test/v1",
	})
	if err != nil {
		t.Fatalf("NewGCP: %v", err)
	}
	if g.Algorithm() != audit.AlgECDSAP384SHA384 {
		t.Errorf("Algorithm() = %q", g.Algorithm())
	}

	sig, err := g.SignCheckpoint(context.Background(), []byte("preimage"))
	if err != nil || !bytes.Equal(sig, wantSig) {
		t.Fatalf("SignCheckpoint = (%q, %v)", sig, err)
	}
	pub, err := g.PublicKey(context.Background())
	if err != nil || !bytes.Equal(pub, der) {
		t.Fatalf("PublicKey = (%d bytes, %v)", len(pub), err)
	}
	if _, err := g.PublicKey(context.Background()); err != nil || pubCalls != 1 {
		t.Fatalf("PublicKey cache miss: pubCalls=%d err=%v", pubCalls, err)
	}

	// Token error and invalid PEM error paths.
	tokErrGCP, _ := NewGCP(GCPConfig{
		KeyVersionName: "k/1",
		Token:          func(context.Context) (string, error) { return "", errors.New("no token") },
		Doer:           doer,
	})
	if _, err := tokErrGCP.SignCheckpoint(context.Background(), []byte("x")); err == nil || !strings.Contains(err.Error(), "gcp token") {
		t.Errorf("token error = %v, want gcp token error", err)
	}

	badPEMGCP, _ := NewGCP(GCPConfig{
		KeyVersionName: "k/1",
		Token:          StaticToken("tok"),
		BaseURL:        "https://kms.local.test/v1/",
		Doer: p37DoerFunc(func(*http.Request) (*http.Response, error) {
			return p37JSONResp(http.StatusOK, `{"pem":"not-a-pem"}`), nil
		}),
	})
	if _, err := badPEMGCP.PublicKey(context.Background()); err == nil || !strings.Contains(err.Error(), "not valid PEM") {
		t.Errorf("bad PEM error = %v", err)
	}
}

func TestAzureSignDERConversionAndPublicKeyP37(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	preimage := []byte("azure-checkpoint-preimage")
	digest := sha256.Sum256(preimage)
	rVal, sVal, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("ecdsa.Sign: %v", err)
	}
	rawRS := make([]byte, 64)
	rVal.FillBytes(rawRS[:32])
	sVal.FillBytes(rawRS[32:])

	pubBytes, err := priv.PublicKey.Bytes()
	if err != nil {
		t.Fatalf("PublicKey.Bytes: %v", err)
	}
	xBytes := pubBytes[1:33]
	yBytes := pubBytes[33:65]

	doer := p37DoerFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return p37JSONResp(http.StatusOK, `{"value":"`+base64.RawURLEncoding.EncodeToString(rawRS)+`"}`), nil
		}
		jwk, _ := json.Marshal(map[string]any{
			"key": map[string]string{
				"kty": "EC",
				"crv": "P-256",
				"x":   base64.RawURLEncoding.EncodeToString(xBytes),
				"y":   base64.RawURLEncoding.EncodeToString(yBytes),
			},
		})
		return p37JSONResp(http.StatusOK, string(jwk)), nil
	})

	az, err := NewAzure(AzureConfig{
		VaultURL:   "https://myvault.vault.azure.net/",
		KeyName:    "audit-key",
		KeyVersion: "v1",
		Token:      StaticToken("az-tok"),
		Doer:       doer,
	})
	if err != nil {
		t.Fatalf("NewAzure: %v", err)
	}
	if az.KeyID() != "https://myvault.vault.azure.net/keys/audit-key/v1" {
		t.Errorf("KeyID() = %q", az.KeyID())
	}

	derSig, err := az.SignCheckpoint(context.Background(), preimage)
	if err != nil {
		t.Fatalf("SignCheckpoint: %v", err)
	}
	if !ecdsa.VerifyASN1(&priv.PublicKey, digest[:], derSig) {
		t.Fatalf("converted Azure ASN.1-DER signature failed ecdsa.VerifyASN1")
	}

	pubDER, err := az.PublicKey(context.Background())
	if err != nil {
		t.Fatalf("PublicKey: %v", err)
	}
	parsedPub, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	ecPub, ok := parsedPub.(*ecdsa.PublicKey)
	if !ok || !ecPub.Equal(&priv.PublicKey) {
		t.Fatalf("parsed Azure public key mismatch")
	}

	// Wrong signature length and non-EC key type errors.
	shortSigAz, _ := NewAzure(AzureConfig{
		VaultURL: "https://myvault.vault.azure.net",
		KeyName:  "audit-key",
		Token:    StaticToken("az-tok"),
		Doer: p37DoerFunc(func(*http.Request) (*http.Response, error) {
			return p37JSONResp(http.StatusOK, `{"value":"AAAA"}`), nil
		}),
	})
	if shortSigAz.KeyID() != "https://myvault.vault.azure.net/keys/audit-key" {
		t.Errorf("unversioned KeyID() = %q", shortSigAz.KeyID())
	}
	if _, err := shortSigAz.SignCheckpoint(context.Background(), preimage); err == nil || !strings.Contains(err.Error(), "want 64") {
		t.Errorf("short Azure sig error = %v", err)
	}

	rsaAz, _ := NewAzure(AzureConfig{
		VaultURL: "https://myvault.vault.azure.net",
		KeyName:  "audit-key",
		Token:    StaticToken("az-tok"),
		Doer: p37DoerFunc(func(*http.Request) (*http.Response, error) {
			return p37JSONResp(http.StatusOK, `{"key":{"kty":"RSA"}}`), nil
		}),
	})
	if _, err := rsaAz.PublicKey(context.Background()); err == nil || !strings.Contains(err.Error(), "is not EC") {
		t.Errorf("non-EC Azure key error = %v", err)
	}
}

func TestDoJSONAndHashForP37(t *testing.T) {
	msg := []byte("deterministic-preimage")
	want256 := sha256.Sum256(msg)
	if got := hashFor(audit.AlgECDSAP256SHA256, msg); !bytes.Equal(got, want256[:]) {
		t.Errorf("hashFor(P256) mismatch")
	}
	want384 := sha512.Sum384(msg)
	if got := hashFor(audit.AlgECDSAP384SHA384, msg); !bytes.Equal(got, want384[:]) {
		t.Errorf("hashFor(P384) mismatch")
	}

	// Non-2xx status error must not echo response body.
	req, _, err := newJSONPost("https://kms.local.test/op", "application/json", []byte(`{}`))
	if err != nil {
		t.Fatalf("newJSONPost: %v", err)
	}
	err = doJSON(context.Background(), p37DoerFunc(func(*http.Request) (*http.Response, error) {
		return p37JSONResp(http.StatusForbidden, `{"secret":"do-not-leak"}`), nil
	}), req, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "do-not-leak") {
		t.Errorf("doJSON 403 error = %v", err)
	}

	// Invalid JSON body when out != nil returns decode error.
	req2, _, _ := newJSONPost("https://kms.local.test/op", "application/json", []byte(`{}`))
	var dst map[string]string
	err = doJSON(context.Background(), p37DoerFunc(func(*http.Request) (*http.Response, error) {
		return p37JSONResp(http.StatusOK, `not-json`), nil
	}), req2, &dst)
	if err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Errorf("doJSON invalid JSON error = %v", err)
	}

	// out == nil succeeds on 200.
	req3, _, _ := newJSONPost("https://kms.local.test/op", "application/json", []byte(`{}`))
	err = doJSON(context.Background(), p37DoerFunc(func(*http.Request) (*http.Response, error) {
		return p37JSONResp(http.StatusOK, `{}`), nil
	}), req3, nil)
	if err != nil {
		t.Errorf("doJSON nil out error = %v", err)
	}
}
