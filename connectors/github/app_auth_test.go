// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package github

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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func generateTestRSAKey(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	pkcs1 := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(priv),
	})
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pkcs8 := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8DER,
	})
	return priv, string(pkcs1), string(pkcs8)
}

func verifyRS256JWT(t *testing.T, token string, pub *rsa.PublicKey, wantAppID string, now time.Time) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT parts = %d, want 3", len(parts))
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode JWT header: %v", err)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		t.Fatalf("unmarshal JWT header: %v", err)
	}
	if hdr.Alg != "RS256" || hdr.Typ != "JWT" {
		t.Fatalf("JWT header = %+v, want alg=RS256 typ=JWT", hdr)
	}

	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode JWT claims: %v", err)
	}
	var claims struct {
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
		Iss string `json:"iss"`
	}
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		t.Fatalf("unmarshal JWT claims: %v", err)
	}
	if claims.Iss != wantAppID {
		t.Fatalf("JWT iss = %q, want %q", claims.Iss, wantAppID)
	}
	if claims.Iat > now.Unix() || claims.Exp <= now.Unix() {
		t.Fatalf("JWT iat/exp = %d/%d invalid for now=%d", claims.Iat, claims.Exp, now.Unix())
	}
	if claims.Exp-claims.Iat > 660 {
		t.Fatalf("JWT lifetime %ds exceeds GitHub 10-minute + 60s drift cap", claims.Exp-claims.Iat)
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode JWT signature: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("RS256 JWT signature verification failed: %v", err)
	}
}

func TestAppAuthExchangesJWTAndNeverSendsPEM(t *testing.T) {
	priv, pkcs1PEM, pkcs8PEM := generateTestRSAKey(t)

	for _, tc := range []struct {
		name string
		pem  string
	}{
		{"pkcs1", pkcs1PEM},
		{"pkcs8", pkcs8PEM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				nowMu        sync.Mutex
				currentNow   = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
				tokenCalls   atomic.Int32
				apiAuthSeen  []string
				apiAuthMu    sync.Mutex
				rawPEMLeaked atomic.Bool
			)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth := r.Header.Get("Authorization")
				if strings.Contains(auth, "PRIVATE KEY") || strings.Contains(auth, "-----BEGIN") {
					rawPEMLeaked.Store(true)
				}
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/app/installations/987654/access_tokens":
					if !strings.HasPrefix(auth, "Bearer ") {
						http.Error(w, "missing bearer JWT", http.StatusUnauthorized)
						return
					}
					nowMu.Lock()
					n := currentNow
					nowMu.Unlock()
					verifyRS256JWT(t, strings.TrimPrefix(auth, "Bearer "), &priv.PublicKey, "424242", n)

					callNum := tokenCalls.Add(1)
					exp := n.Add(1 * time.Hour).Format(time.RFC3339)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusCreated)
					_, _ = fmt.Fprintf(w, `{"token":"ghs_install_tok_%d","expires_at":%q}`, callNum, exp)
				case r.Method == http.MethodGet && r.URL.Path == "/orgs/acme-corp/repos":
					apiAuthMu.Lock()
					apiAuthSeen = append(apiAuthSeen, auth)
					apiAuthMu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`[{"full_name":"acme-corp/app","private":true,"default_branch":"main"}]`))
				default:
					http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
				}
			}))
			defer srv.Close()

			s := New()
			s.now = func() time.Time {
				nowMu.Lock()
				defer nowMu.Unlock()
				return currentNow
			}
			err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"org":             "acme-corp",
				"webhook_secret":  "whsec",
				"app_id":          "424242",
				"installation_id": "987654",
				"private_key":     tc.pem,
				"api_base":        srv.URL,
			}})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			// Raw PEM must never be stored in s.token.
			if s.token != "" {
				t.Fatalf("s.token = %q, want empty in GitHub App mode", s.token)
			}

			// First call exchanges JWT for installation token #1.
			repos, err := s.listRepos(context.Background())
			if err != nil {
				t.Fatalf("listRepos #1: %v", err)
			}
			if len(repos) != 1 || repos[0].FullName != "acme-corp/app" {
				t.Fatalf("repos = %+v", repos)
			}

			// Second call within TTL must reuse cached installation token #1.
			if _, err := s.listRepos(context.Background()); err != nil {
				t.Fatalf("listRepos #2: %v", err)
			}
			if got := tokenCalls.Load(); got != 1 {
				t.Fatalf("token exchange calls = %d, want 1 (cached)", got)
			}

			// Advance clock into refresh skew window (59m after 1h expiry).
			nowMu.Lock()
			currentNow = currentNow.Add(59 * time.Minute)
			nowMu.Unlock()

			// Third call must proactively refresh to installation token #2.
			if _, err := s.listRepos(context.Background()); err != nil {
				t.Fatalf("listRepos #3 (refresh): %v", err)
			}
			if got := tokenCalls.Load(); got != 2 {
				t.Fatalf("token exchange calls after refresh = %d, want 2", got)
			}
			if rawPEMLeaked.Load() {
				t.Fatal("raw RSA private key PEM was transmitted in Authorization header")
			}

			wantAuth := []string{
				"Bearer ghs_install_tok_1",
				"Bearer ghs_install_tok_1",
				"Bearer ghs_install_tok_2",
			}
			apiAuthMu.Lock()
			defer apiAuthMu.Unlock()
			if len(apiAuthSeen) != len(wantAuth) {
				t.Fatalf("apiAuthSeen = %v, want %v", apiAuthSeen, wantAuth)
			}
			for i := range wantAuth {
				if apiAuthSeen[i] != wantAuth[i] {
					t.Errorf("apiAuthSeen[%d] = %q, want %q", i, apiAuthSeen[i], wantAuth[i])
				}
			}
		})
	}
}

func TestAppAuthOpenRejectsInvalidKeyOrInstallID(t *testing.T) {
	_, pkcs1PEM, _ := generateTestRSAKey(t)

	// Non-RSA (ECDSA) PEM must be rejected.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey(ec): %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))

	cases := []struct {
		name      string
		installID string
		key       string
	}{
		{"garbage_pem", "123", "not-a-pem-key"},
		{"ecdsa_key", "123", ecPEM},
		{"path_traversal_install_id", "../../evil", pkcs1PEM},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"org":             "acme",
				"webhook_secret":  "whsec",
				"app_id":          "42",
				"installation_id": tc.installID,
				"private_key":     tc.key,
			}})
			if err == nil {
				t.Fatalf("expected Open error for %s", tc.name)
			}
			if s.token != "" {
				t.Fatalf("s.token was populated on failed Open: %q", s.token)
			}
		})
	}
}

func TestAppAuthExchangeFailureRedactsJWTAndConcurrentSafe(t *testing.T) {
	_, pkcs1PEM, _ := generateTestRSAKey(t)

	t.Run("redacts_jwt_on_error", func(t *testing.T) {
		var sentJWT string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sentJWT = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			http.Error(w, "rejected token "+sentJWT, http.StatusUnauthorized)
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"org":             "acme",
			"webhook_secret":  "whsec",
			"app_id":          "42",
			"installation_id": "100",
			"private_key":     pkcs1PEM,
			"api_base":        srv.URL,
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		_, err := s.listRepos(context.Background())
		if err == nil {
			t.Fatal("expected error on 401 exchange")
		}
		if sentJWT != "" && strings.Contains(err.Error(), sentJWT) {
			t.Fatalf("JWT leaked in error message: %v", err)
		}
		if strings.Contains(err.Error(), "PRIVATE KEY") {
			t.Fatalf("PEM leaked in error message: %v", err)
		}
	})

	t.Run("concurrent_calls_single_exchange", func(t *testing.T) {
		var exchanges atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			exchanges.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_shared","expires_at":"2099-01-01T00:00:00Z"}`))
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"org":             "acme",
			"webhook_secret":  "whsec",
			"app_id":          "42",
			"installation_id": "100",
			"private_key":     pkcs1PEM,
			"api_base":        srv.URL,
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}

		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				tok, err := s.bearerToken(context.Background())
				if err != nil || tok != "ghs_shared" {
					t.Errorf("bearerToken = (%q, %v), want (ghs_shared, nil)", tok, err)
				}
			}()
		}
		wg.Wait()
		if got := exchanges.Load(); got != 1 {
			t.Fatalf("exchanges = %d, want 1", got)
		}
	})
}

func TestAPIGetRejectsCrossOriginLinkNext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<https://evil.example/steal>; rel="next"`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"org":            "acme",
		"webhook_secret": "whsec",
		"pat":            "ghp_secret",
		"api_base":       srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := s.listRepos(context.Background()); err == nil || !strings.Contains(err.Error(), "unsafe Link next URL") {
		t.Fatalf("expected unsafe Link next URL error, got %v", err)
	}
}
