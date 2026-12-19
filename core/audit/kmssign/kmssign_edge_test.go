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

	"github.com/olivaresai/olivares/core/audit"
)

type edgeDoerFunc func(*http.Request) (*http.Response, error)

func (f edgeDoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func edgeHTTPResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{},
	}
}

func edgeJSONResp(v any) *http.Response {
	b, _ := json.Marshal(v)
	return edgeHTTPResp(http.StatusOK, string(b))
}

func TestNewBackendConfigValidation(t *testing.T) {
	t.Run("AWS config validation and defaults", func(t *testing.T) {
		cases := []struct {
			name    string
			cfg     AWSConfig
			wantErr string
			wantAlg audit.SigAlg
		}{
			{
				name:    "whitespace region rejected",
				cfg:     AWSConfig{Region: "   ", KeyID: "k"},
				wantErr: "aws region is required",
			},
			{
				name:    "whitespace key id rejected",
				cfg:     AWSConfig{Region: "eu-west-1", KeyID: "\t"},
				wantErr: "aws key id is required",
			},
			{
				name:    "unsupported signing algorithm rejected",
				cfg:     AWSConfig{Region: "eu-west-1", KeyID: "k", SigningAlgorithm: "RSASSA_PKCS1_V1_5_SHA_256"},
				wantErr: "unsupported AWS KMS SigningAlgorithm",
			},
			{
				name:    "empty signing algorithm defaults to ECDSA P-256",
				cfg:     AWSConfig{Region: "eu-west-1", KeyID: "arn:aws:kms:eu-west-1:0:key/1"},
				wantAlg: audit.AlgECDSAP256SHA256,
			},
			{
				name:    "ECDSA_SHA_384 selects P-384",
				cfg:     AWSConfig{Region: "us-east-1", KeyID: "k384", SigningAlgorithm: "ECDSA_SHA_384"},
				wantAlg: audit.AlgECDSAP384SHA384,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := NewAWS(tc.cfg)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("NewAWS() err = %v, want substring %q", err, tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("NewAWS() unexpected err: %v", err)
				}
				if got.Algorithm() != tc.wantAlg || got.KeyID() != tc.cfg.KeyID {
					t.Fatalf("AWS = (alg=%q keyID=%q), want (%q, %q)", got.Algorithm(), got.KeyID(), tc.wantAlg, tc.cfg.KeyID)
				}
			})
		}
	})

	t.Run("GCP config validation and defaults", func(t *testing.T) {
		cases := []struct {
			name    string
			cfg     GCPConfig
			wantErr string
			wantAlg audit.SigAlg
		}{
			{
				name:    "blank key version rejected",
				cfg:     GCPConfig{KeyVersionName: " ", Token: StaticToken("t")},
				wantErr: "gcp key version name is required",
			},
			{
				name:    "nil token source rejected",
				cfg:     GCPConfig{KeyVersionName: "proj" + "ects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1"},
				wantErr: "gcp token source is required",
			},
			{
				name:    "unsupported algorithm rejected",
				cfg:     GCPConfig{KeyVersionName: "k", Token: StaticToken("t"), Algorithm: audit.AlgEd25519},
				wantErr: "unsupported GCP algorithm",
			},
			{
				name:    "empty algorithm defaults to P-256",
				cfg:     GCPConfig{KeyVersionName: "k1", Token: StaticToken("t"), BaseURL: "https://kms.example.test/v1/"},
				wantAlg: audit.AlgECDSAP256SHA256,
			},
			{
				name:    "P-384 accepted",
				cfg:     GCPConfig{KeyVersionName: "k2", Token: StaticToken("t"), Algorithm: audit.AlgECDSAP384SHA384},
				wantAlg: audit.AlgECDSAP384SHA384,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := NewGCP(tc.cfg)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("NewGCP() err = %v, want substring %q", err, tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("NewGCP() unexpected err: %v", err)
				}
				if got.Algorithm() != tc.wantAlg || got.KeyID() != tc.cfg.KeyVersionName {
					t.Fatalf("GCP = (alg=%q keyID=%q)", got.Algorithm(), got.KeyID())
				}
			})
		}
	})

	t.Run("Azure config validation, trailing slash, and KeyID formatting", func(t *testing.T) {
		cases := []struct {
			name      string
			cfg       AzureConfig
			wantErr   string
			wantAlg   audit.SigAlg
			wantKeyID string
		}{
			{
				name:    "missing vault url rejected",
				cfg:     AzureConfig{KeyName: "k", Token: StaticToken("t")},
				wantErr: "azure vault url and key name are required",
			},
			{
				name:    "missing key name rejected",
				cfg:     AzureConfig{VaultURL: "https://v.vault.azure.net", Token: StaticToken("t")},
				wantErr: "azure vault url and key name are required",
			},
			{
				name:    "missing token rejected",
				cfg:     AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "k"},
				wantErr: "azure token source is required",
			},
			{
				name:    "unsupported algorithm rejected",
				cfg:     AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "k", Token: StaticToken("t"), Algorithm: audit.AlgRSAPSSSHA256},
				wantErr: "unsupported Azure algorithm",
			},
			{
				name:      "trailing slash trimmed and versionless KeyID formatted",
				cfg:       AzureConfig{VaultURL: "https://v.vault.azure.net/", KeyName: "ledger", Token: StaticToken("t")},
				wantAlg:   audit.AlgECDSAP256SHA256,
				wantKeyID: "https://v.vault.azure.net/keys/ledger",
			},
			{
				name:      "versioned KeyID and P-384 accepted",
				cfg:       AzureConfig{VaultURL: "https://v.vault.azure.net", KeyName: "ledger", KeyVersion: "v1", Token: StaticToken("t"), Algorithm: audit.AlgECDSAP384SHA384},
				wantAlg:   audit.AlgECDSAP384SHA384,
				wantKeyID: "https://v.vault.azure.net/keys/ledger/v1",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := NewAzure(tc.cfg)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("NewAzure() err = %v, want substring %q", err, tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("NewAzure() unexpected err: %v", err)
				}
				if got.Algorithm() != tc.wantAlg || got.KeyID() != tc.wantKeyID {
					t.Fatalf("Azure = (alg=%q keyID=%q), want (%q, %q)", got.Algorithm(), got.KeyID(), tc.wantAlg, tc.wantKeyID)
				}
			})
		}
	})
}

func TestHashForAlgorithms(t *testing.T) {
	msg := []byte("checkpoint-preimage-bytes")
	s256 := sha256.Sum256(msg)
	s384 := sha512.Sum384(msg)

	cases := []struct {
		name string
		alg  audit.SigAlg
		want []byte
	}{
		{name: "P-256 uses SHA-256", alg: audit.AlgECDSAP256SHA256, want: s256[:]},
		{name: "P-384 uses SHA-384", alg: audit.AlgECDSAP384SHA384, want: s384[:]},
		{name: "RSA PKCS1 uses SHA-256", alg: audit.AlgRSAPKCS1SHA256, want: s256[:]},
		{name: "default falls back to SHA-256", alg: audit.SigAlg("other"), want: s256[:]},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hashFor(tc.alg, msg); !bytes.Equal(got, tc.want) {
				t.Fatalf("hashFor(%q) len=%d mismatch", tc.alg, len(got))
			}
		})
	}
}

func TestBackendsP384EndToEndAndPublicKeyCache(t *testing.T) {
	ctx := context.Background()
	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-384: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal P-384: %v", err)
	}
	preimage := []byte("olivares.audit.checkpoint.v1|tenant|99|hash")
	wantDigest := sha512.Sum384(preimage)

	verifyP384 := func(t *testing.T, pubDER, sig []byte) {
		t.Helper()
		parsed, err := x509.ParsePKIXPublicKey(pubDER)
		if err != nil {
			t.Fatalf("ParsePKIXPublicKey: %v", err)
		}
		ecPub, ok := parsed.(*ecdsa.PublicKey)
		if !ok || ecPub.Curve != elliptic.P384() {
			t.Fatalf("parsed key = %T, want P-384 ECDSA", parsed)
		}
		if !ecdsa.VerifyASN1(ecPub, wantDigest[:], sig) {
			t.Fatal("P-384 off-box verification failed")
		}
	}

	t.Run("AWS P-384 and caching", func(t *testing.T) {
		pubCalls := 0
		doer := edgeDoerFunc(func(req *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(req.Body)
			switch req.Header.Get("X-Amz-Target") {
			case "TrentService.Sign":
				var in struct {
					Message          string
					SigningAlgorithm string
				}
				_ = json.Unmarshal(body, &in)
				if in.SigningAlgorithm != "ECDSA_SHA_384" {
					t.Fatalf("SigningAlgorithm = %q, want ECDSA_SHA_384", in.SigningAlgorithm)
				}
				digest, _ := base64.StdEncoding.DecodeString(in.Message)
				sig, _ := ecdsa.SignASN1(rand.Reader, priv, digest)
				return edgeJSONResp(map[string]string{"Signature": base64.StdEncoding.EncodeToString(sig)}), nil
			case "TrentService.GetPublicKey":
				pubCalls++
				return edgeJSONResp(map[string]string{"PublicKey": base64.StdEncoding.EncodeToString(der)}), nil
			default:
				return edgeHTTPResp(http.StatusBadRequest, "{}"), nil
			}
		})
		a, err := NewAWS(AWSConfig{
			Region: "eu-west-1", KeyID: "k384", SigningAlgorithm: "ECDSA_SHA_384",
			Creds: AWSCreds{AccessKeyID: "AKIA", SecretAccessKey: "secret"}, Doer: doer,
		})
		if err != nil {
			t.Fatal(err)
		}
		sig, err := a.SignCheckpoint(ctx, preimage)
		if err != nil {
			t.Fatal(err)
		}
		got1, err := a.PublicKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got2, err := a.PublicKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if pubCalls != 1 || !bytes.Equal(got1, got2) {
			t.Fatalf("AWS PublicKey calls = %d, want 1 (cached)", pubCalls)
		}
		verifyP384(t, got1, sig)
	})

	t.Run("GCP P-384 and caching", func(t *testing.T) {
		pubCalls := 0
		doer := edgeDoerFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/publicKey") {
				pubCalls++
				pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
				return edgeJSONResp(map[string]string{"pem": string(pemBytes)}), nil
			}
			body, _ := io.ReadAll(req.Body)
			var in struct {
				Digest map[string]string `json:"digest"`
			}
			_ = json.Unmarshal(body, &in)
			digest, _ := base64.StdEncoding.DecodeString(in.Digest["sha384"])
			sig, _ := ecdsa.SignASN1(rand.Reader, priv, digest)
			return edgeJSONResp(map[string]string{"signature": base64.StdEncoding.EncodeToString(sig)}), nil
		})
		g, err := NewGCP(GCPConfig{
			KeyVersionName: "proj" + "ects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1",
			Token:          StaticToken("tok"), Algorithm: audit.AlgECDSAP384SHA384, Doer: doer,
		})
		if err != nil {
			t.Fatal(err)
		}
		sig, err := g.SignCheckpoint(ctx, preimage)
		if err != nil {
			t.Fatal(err)
		}
		got1, err := g.PublicKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got2, err := g.PublicKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if pubCalls != 1 || !bytes.Equal(got1, got2) {
			t.Fatalf("GCP PublicKey calls = %d, want 1 (cached)", pubCalls)
		}
		verifyP384(t, got1, sig)
	})

	t.Run("Azure P-384 and caching", func(t *testing.T) {
		pubCalls := 0
		doer := edgeDoerFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet {
				pubCalls++
				ep, err := priv.PublicKey.ECDH()
				if err != nil {
					t.Fatal(err)
				}
				pt := ep.Bytes() // 0x04 || x(48) || y(48)
				return edgeJSONResp(map[string]any{"key": map[string]string{
					"kty": "EC", "crv": "P-384",
					"x": base64.RawURLEncoding.EncodeToString(pt[1:49]),
					"y": base64.RawURLEncoding.EncodeToString(pt[49:97]),
				}}), nil
			}
			body, _ := io.ReadAll(req.Body)
			var in struct {
				Alg   string `json:"alg"`
				Value string `json:"value"`
			}
			_ = json.Unmarshal(body, &in)
			if in.Alg != "ES384" {
				t.Fatalf("Azure alg = %q, want ES384", in.Alg)
			}
			digest, _ := base64.RawURLEncoding.DecodeString(in.Value)
			r, s, _ := ecdsa.Sign(rand.Reader, priv, digest)
			raw := append(r.FillBytes(make([]byte, 48)), s.FillBytes(make([]byte, 48))...)
			return edgeJSONResp(map[string]string{"value": base64.RawURLEncoding.EncodeToString(raw)}), nil
		})
		az, err := NewAzure(AzureConfig{
			VaultURL: "https://v.vault.azure.net", KeyName: "ledger",
			Token: StaticToken("tok"), Algorithm: audit.AlgECDSAP384SHA384, Doer: doer,
		})
		if err != nil {
			t.Fatal(err)
		}
		sig, err := az.SignCheckpoint(ctx, preimage)
		if err != nil {
			t.Fatal(err)
		}
		got1, err := az.PublicKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got2, err := az.PublicKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if pubCalls != 1 || !bytes.Equal(got1, got2) {
			t.Fatalf("Azure PublicKey calls = %d, want 1 (cached)", pubCalls)
		}
		verifyP384(t, got1, sig)
	})
}

func TestBackendErrorAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	preimage := []byte("edge-preimage")
	tokenErr := errors.New("token fetch failed")
	failingToken := TokenSource(func(context.Context) (string, error) { return "", tokenErr })

	t.Run("AWS error edges", func(t *testing.T) {
		cases := []struct {
			name    string
			op      string // "sign" or "pub"
			doer    Doer
			wantErr string
		}{
			{
				name: "HTTP 403 error",
				op:   "sign",
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeHTTPResp(http.StatusForbidden, `{"message":"denied"}`), nil
				}),
				wantErr: "HTTP 403",
			},
			{
				name:    "transport error",
				op:      "sign",
				doer:    edgeDoerFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("dial failed") }),
				wantErr: "dial failed",
			},
			{
				name:    "invalid JSON response",
				op:      "sign",
				doer:    edgeDoerFunc(func(*http.Request) (*http.Response, error) { return edgeHTTPResp(http.StatusOK, "not-json"), nil }),
				wantErr: "decode response",
			},
			{
				name: "empty signature rejected",
				op:   "sign",
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"Signature": ""}), nil
				}),
				wantErr: "empty signature",
			},
			{
				name: "bad base64 signature rejected",
				op:   "sign",
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"Signature": "!!!"}), nil
				}),
				wantErr: "decode AWS signature",
			},
			{
				name: "bad base64 public key rejected",
				op:   "pub",
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"PublicKey": "!!!"}), nil
				}),
				wantErr: "decode AWS public key",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				a, err := NewAWS(AWSConfig{Region: "eu-west-1", KeyID: "k", Doer: tc.doer})
				if err != nil {
					t.Fatal(err)
				}
				if tc.op == "sign" {
					_, err = a.SignCheckpoint(ctx, preimage)
				} else {
					_, err = a.PublicKey(ctx)
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("AWS %s err = %v, want substring %q", tc.op, err, tc.wantErr)
				}
			})
		}
	})

	t.Run("GCP error edges", func(t *testing.T) {
		cases := []struct {
			name    string
			op      string
			token   TokenSource
			doer    Doer
			wantErr string
		}{
			{
				name:    "token source failure",
				op:      "sign",
				token:   failingToken,
				doer:    edgeDoerFunc(func(*http.Request) (*http.Response, error) { return edgeJSONResp(map[string]string{}), nil }),
				wantErr: "gcp token",
			},
			{
				name:  "empty signature rejected",
				op:    "sign",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"signature": ""}), nil
				}),
				wantErr: "empty signature",
			},
			{
				name:  "bad base64 signature rejected",
				op:    "sign",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"signature": "***"}), nil
				}),
				wantErr: "decode GCP signature",
			},
			{
				name:  "non-PEM public key rejected",
				op:    "pub",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"pem": "plain text"}), nil
				}),
				wantErr: "not valid PEM",
			},
			{
				name:  "PEM with corrupt DER rejected",
				op:    "pub",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					badPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("corrupt-der")})
					return edgeJSONResp(map[string]string{"pem": string(badPEM)}), nil
				}),
				wantErr: "not parseable",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				g, err := NewGCP(GCPConfig{KeyVersionName: "k", Token: tc.token, Doer: tc.doer})
				if err != nil {
					t.Fatal(err)
				}
				if tc.op == "sign" {
					_, err = g.SignCheckpoint(ctx, preimage)
				} else {
					_, err = g.PublicKey(ctx)
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("GCP %s err = %v, want substring %q", tc.op, err, tc.wantErr)
				}
			})
		}
	})

	t.Run("Azure standard base64 tolerance and error edges", func(t *testing.T) {
		// Azure tolerates standard-padded base64 for 64-byte raw r||s.
		raw64 := bytes.Repeat([]byte{0x11}, 64)
		padded := base64.StdEncoding.EncodeToString(raw64)
		azOK, err := NewAzure(AzureConfig{
			VaultURL: "https://v.vault.azure.net", KeyName: "ledger", Token: StaticToken("t"),
			Doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
				return edgeJSONResp(map[string]string{"value": padded}), nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		if sig, err := azOK.SignCheckpoint(ctx, preimage); err != nil || len(sig) == 0 {
			t.Fatalf("Azure standard base64 fallback = (len=%d, err=%v), want valid DER", len(sig), err)
		}

		cases := []struct {
			name    string
			op      string
			token   TokenSource
			doer    Doer
			wantErr string
		}{
			{
				name:    "token source failure",
				op:      "sign",
				token:   failingToken,
				doer:    edgeDoerFunc(func(*http.Request) (*http.Response, error) { return edgeJSONResp(map[string]string{}), nil }),
				wantErr: "azure token",
			},
			{
				name:  "bad base64 signature rejected",
				op:    "sign",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"value": "!!!"}), nil
				}),
				wantErr: "decode Azure signature",
			},
			{
				name:  "wrong raw signature length rejected",
				op:    "sign",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]string{"value": base64.RawURLEncoding.EncodeToString(make([]byte, 63))}), nil
				}),
				wantErr: "want 64 (r||s)",
			},
			{
				name:  "non-EC JWK rejected",
				op:    "pub",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]any{"key": map[string]string{"kty": "RSA"}}), nil
				}),
				wantErr: "is not EC",
			},
			{
				name:  "bad base64 JWK x rejected",
				op:    "pub",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]any{"key": map[string]string{"kty": "EC", "x": "!!!", "y": "AA"}}), nil
				}),
				wantErr: "decode Azure key x",
			},
			{
				name:  "bad base64 JWK y rejected",
				op:    "pub",
				token: StaticToken("t"),
				doer: edgeDoerFunc(func(*http.Request) (*http.Response, error) {
					return edgeJSONResp(map[string]any{"key": map[string]string{"kty": "EC", "x": "AA", "y": "!!!"}}), nil
				}),
				wantErr: "decode Azure key y",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				az, err := NewAzure(AzureConfig{
					VaultURL: "https://v.vault.azure.net", KeyName: "ledger", Token: tc.token, Doer: tc.doer,
				})
				if err != nil {
					t.Fatal(err)
				}
				if tc.op == "sign" {
					_, err = az.SignCheckpoint(ctx, preimage)
				} else {
					_, err = az.PublicKey(ctx)
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Azure %s err = %v, want substring %q", tc.op, err, tc.wantErr)
				}
			})
		}
	})
}
