// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcpaudit

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

type roundTripFuncP48 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP48) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func generateTestRSAKeyP48(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	pkcs8Bytes, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Bytes}))
	pkcs1PEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	return key, pkcs8PEM, pkcs1PEM
}

func TestParseRSAPrivateKeyAndHelpersP48(t *testing.T) {
	key, pkcs8PEM, pkcs1PEM := generateTestRSAKeyP48(t)

	got8, err := parseRSAPrivateKey(pkcs8PEM)
	if err != nil || got8.N.Cmp(key.N) != 0 {
		t.Fatalf("parseRSAPrivateKey(pkcs8) = (%v, %v), want matching RSA key", got8, err)
	}
	got1, err := parseRSAPrivateKey(pkcs1PEM)
	if err != nil || got1.N.Cmp(key.N) != 0 {
		t.Fatalf("parseRSAPrivateKey(pkcs1) = (%v, %v), want matching RSA key", got1, err)
	}

	if _, err := parseRSAPrivateKey("not-a-pem"); err == nil || !strings.Contains(err.Error(), "not valid PEM") {
		t.Fatalf("parseRSAPrivateKey(invalid pem) err = %v, want not valid PEM", err)
	}

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey(ec): %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))
	if _, err := parseRSAPrivateKey(ecPEM); err == nil || !strings.Contains(err.Error(), "not an RSA key") {
		t.Fatalf("parseRSAPrivateKey(ec) err = %v, want not an RSA key", err)
	}

	badDER := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("corrupt")}))
	if _, err := parseRSAPrivateKey(badDER); err == nil || !strings.Contains(err.Error(), "parse private_key") {
		t.Fatalf("parseRSAPrivateKey(bad der) err = %v, want parse private_key", err)
	}

	if got := b64url([]byte{0xfb, 0xff}); got != "-_8" {
		t.Fatalf("b64url = %q, want -_8", got)
	}
	if got := firstNonEmpty("", "", "chosen", "later"); got != "chosen" {
		t.Fatalf("firstNonEmpty = %q, want chosen", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty(all empty) = %q, want empty", got)
	}
}

func TestNewSATokenSourceAndAssertionP48(t *testing.T) {
	key, pkcs8PEM, _ := generateTestRSAKeyP48(t)

	if _, err := newSATokenSource([]byte("{bad-json"), http.DefaultClient, ""); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("newSATokenSource(bad json) err = %v, want static not valid JSON", err)
	}
	if _, err := newSATokenSource([]byte(`{"client_email":"a@b.iam.gserviceaccount.com"}`), http.DefaultClient, ""); err == nil || !strings.Contains(err.Error(), "client_email and private_key") {
		t.Fatalf("newSATokenSource(missing key) err = %v", err)
	}

	saBytes, err := json.Marshal(serviceAccount{
		ClientEmail:  "reader@demo.iam.gserviceaccount.com",
		PrivateKey:   pkcs8PEM,
		PrivateKeyID: "kid-48",
		TokenURI:     "https://token.example.com/oauth2",
	})
	if err != nil {
		t.Fatalf("marshal serviceAccount: %v", err)
	}

	ts, err := newSATokenSource(saBytes, http.DefaultClient, "https://override.example.com/token")
	if err != nil {
		t.Fatalf("newSATokenSource(override): %v", err)
	}
	if ts.tokenURI != "https://override.example.com/token" {
		t.Fatalf("tokenURI = %q, want override", ts.tokenURI)
	}

	fixedNow := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ts.now = func() time.Time { return fixedNow }

	jwtStr, err := ts.assertion()
	if err != nil {
		t.Fatalf("assertion(): %v", err)
	}
	parts := strings.Split(jwtStr, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT parts = %d, want 3", len(parts))
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode header: %v", err)
	}
	var hdr map[string]string
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		t.Fatalf("unmarshal header: %v", err)
	}
	if hdr["alg"] != "RS256" || hdr["typ"] != "JWT" || hdr["kid"] != "kid-48" {
		t.Fatalf("header = %+v, want RS256/JWT/kid-48", hdr)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("VerifyPKCS1v15 failed: %v", err)
	}
}

func TestSATokenSourceMintAndCacheP48(t *testing.T) {
	_, pkcs8PEM, _ := generateTestRSAKeyP48(t)
	saBytes, _ := json.Marshal(serviceAccount{
		ClientEmail: "reader@demo.iam.gserviceaccount.com",
		PrivateKey:  pkcs8PEM,
	})

	calls := 0
	var lastGrant string
	client := &http.Client{
		Transport: roundTripFuncP48(func(req *http.Request) (*http.Response, error) {
			calls++
			body, _ := io.ReadAll(req.Body)
			vals, _ := url.ParseQuery(string(body))
			lastGrant = vals.Get("grant_type")
			switch calls {
			case 1:
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"access_token":"tok-1","expires_in":30}`)),
				}, nil
			case 2:
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"access_token":"tok-2","expires_in":0}`)),
				}, nil
			case 3:
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"expires_in":3600}`)),
				}, nil
			}
		}),
	}

	ts, err := newSATokenSource(saBytes, client, "")
	if err != nil {
		t.Fatalf("newSATokenSource: %v", err)
	}
	if ts.tokenURI != defaultTokenURI {
		t.Fatalf("default tokenURI = %q, want %q", ts.tokenURI, defaultTokenURI)
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ts.now = func() time.Time { return now }

	tok, err := ts.token(context.Background())
	if err != nil || tok != "tok-1" || calls != 1 || lastGrant != jwtBearerGrant {
		t.Fatalf("first token = (%q, %v) calls=%d grant=%q", tok, err, calls, lastGrant)
	}
	// Still cached within half-TTL (15s for 30s token).
	now = now.Add(10 * time.Second)
	tok, err = ts.token(context.Background())
	if err != nil || tok != "tok-1" || calls != 1 {
		t.Fatalf("cached token = (%q, %v) calls=%d, want cached tok-1", tok, err, calls)
	}
	// Past expiry -> refreshes and defaults expires_in=0 to 1h.
	now = now.Add(10 * time.Second)
	tok, err = ts.token(context.Background())
	if err != nil || tok != "tok-2" || calls != 2 {
		t.Fatalf("refreshed token = (%q, %v) calls=%d, want tok-2", tok, err, calls)
	}

	// Non-2xx and missing access_token from mint directly.
	if _, _, err := ts.mint(context.Background()); err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("mint(401) err = %v, want status 401", err)
	}
	if _, _, err := ts.mint(context.Background()); err == nil || !strings.Contains(err.Error(), "no access_token") {
		t.Fatalf("mint(no access_token) err = %v, want no access_token", err)
	}
}

func TestDescriptorScopeRefAndResolveTokenSourceP48(t *testing.T) {
	desc := descriptor()
	if desc.Name != Name || desc.Version != version || desc.Type != sdk.TypeSource {
		t.Fatalf("descriptor() = %+v", desc)
	}
	secretKeys := map[string]bool{}
	for _, f := range desc.ConfigFields {
		if f.Secret {
			secretKeys[f.Key] = true
		}
	}
	if !secretKeys[cfgCredentialsJSON] || !secretKeys[cfgAccessToken] {
		t.Fatalf("expected secret flags on credentials_json and access_token, got %+v", secretKeys)
	}

	if got := (config{orgID: "123", projects: []string{"p1"}}).scopeRef(); got != "organizations/123" {
		t.Fatalf("scopeRef(org) = %q", got)
	}
	if got := (config{projects: []string{"p1", "p2"}}).scopeRef(); got != "projects/p1" {
		t.Fatalf("scopeRef(project) = %q", got)
	}
	if got := (config{}).scopeRef(); got != "gcp" {
		t.Fatalf("scopeRef(empty) = %q", got)
	}

	src := New()
	if hc := src.httpClient(); hc == nil || hc.Timeout != defaultTimeout {
		t.Fatalf("httpClient() nil fallback = %+v", hc)
	}
	custom := &http.Client{Timeout: 5 * time.Second}
	src.client = custom
	if src.httpClient() != custom {
		t.Fatalf("httpClient() did not return configured client")
	}

	// Offline when all credential keys empty.
	ts, err := resolveTokenSource(sdk.Config{}, custom)
	if err != nil || ts != nil {
		t.Fatalf("resolveTokenSource(empty) = (%v, %v), want (nil, nil)", ts, err)
	}
	// Static access_token takes precedence.
	ts, err = resolveTokenSource(sdk.Config{Settings: map[string]string{cfgAccessToken: "  static-tok  "}}, custom)
	if err != nil || ts == nil {
		t.Fatalf("resolveTokenSource(access_token) = (%v, %v)", ts, err)
	}
	if got, _ := ts.token(context.Background()); got != "static-tok" {
		t.Fatalf("static token = %q, want static-tok", got)
	}
	// Unreadable credentials_file errors.
	if _, err := resolveTokenSource(sdk.Config{Settings: map[string]string{cfgCredentialsFile: filepath.Join(t.TempDir(), "missing.json")}}, custom); err == nil || !strings.Contains(err.Error(), "read credentials_file") {
		t.Fatalf("resolveTokenSource(missing file) err = %v", err)
	}
	// Readable credentials_file parses SA key.
	_, pkcs8PEM, _ := generateTestRSAKeyP48(t)
	saBytes, _ := json.Marshal(serviceAccount{
		ClientEmail: "file@demo.iam.gserviceaccount.com",
		PrivateKey:  pkcs8PEM,
	})
	credPath := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(credPath, saBytes, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ts, err = resolveTokenSource(sdk.Config{Settings: map[string]string{cfgCredentialsFile: credPath}}, custom)
	if err != nil || ts == nil {
		t.Fatalf("resolveTokenSource(file) = (%v, %v)", ts, err)
	}
}
