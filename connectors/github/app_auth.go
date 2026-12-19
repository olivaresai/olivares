// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/connectors/internal/redact"
)

const (
	// defaultHTTPTimeout bounds all GitHub REST and App token exchange calls.
	defaultHTTPTimeout = 30 * time.Second
	// appTokenRefreshSkew triggers proactive refresh before an installation
	// access token expires.
	appTokenRefreshSkew = 2 * time.Minute
	// defaultAppTokenTTL is used only if the server omits expires_at.
	defaultAppTokenTTL = 50 * time.Minute
	// maxTokenResponseBytes bounds the installation token exchange response.
	maxTokenResponseBytes = 64 << 10
	// minRSABits enforces the minimum RSA key strength accepted for GitHub App auth.
	minRSABits = 2048
)

var validInstallIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// validateInstallID rejects empty or path-unsafe installation IDs.
func validateInstallID(id string) error {
	if !validInstallIDRe.MatchString(id) {
		return fmt.Errorf("github: invalid installation_id %q", id)
	}
	return nil
}

// parseRSAPrivateKeyPEM parses a PEM-encoded PKCS#1 or PKCS#8 RSA private key.
// It fails closed on malformed PEM, non-RSA keys, or keys smaller than 2048 bits.
func parseRSAPrivateKeyPEM(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(raw)))
	if block == nil {
		return nil, errors.New("github: private_key is not valid PEM")
	}

	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("github: parse PKCS#1 private_key: %w", err)
		}
		key = k
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("github: parse PKCS#8 private_key: %w", err)
		}
		k, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("github: private_key must be an RSA key for RS256 JWT signing")
		}
		key = k
	default:
		return nil, fmt.Errorf("github: unsupported PEM block type %q (expected RSA PRIVATE KEY or PRIVATE KEY)", block.Type)
	}

	if err := key.Validate(); err != nil {
		return nil, fmt.Errorf("github: invalid RSA private_key: %w", err)
	}
	if key.N.BitLen() < minRSABits {
		return nil, fmt.Errorf("github: RSA private_key must be at least %d bits", minRSABits)
	}
	return key, nil
}

// signAppJWT signs a short-lived RS256 GitHub App JWT carrying iat, exp, and
// iss per GitHub's App authentication specification (iat backdated 60s for
// clock drift, exp 9 minutes ahead, within the 10-minute maximum).
func signAppJWT(appID string, key *rsa.PrivateKey, now time.Time) (string, error) {
	if appID == "" || key == nil {
		return "", errors.New("github: app_id and RSA private key are required for JWT signing")
	}
	headerJSON, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}{
		Alg: "RS256",
		Typ: "JWT",
	})
	if err != nil {
		return "", fmt.Errorf("github: marshal JWT header: %w", err)
	}
	claimsJSON, err := json.Marshal(struct {
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
		Iss string `json:"iss"`
	}{
		Iat: now.Add(-60 * time.Second).Unix(),
		Exp: now.Add(9 * time.Minute).Unix(),
		Iss: appID,
	})
	if err != nil {
		return "", fmt.Errorf("github: marshal JWT claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("github: sign RS256 JWT: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

type installTokenResponse struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

// bearerToken returns the Bearer token to attach to GitHub REST API requests.
// In PAT mode it returns the static PAT. In GitHub App mode it returns a cached
// installation access token, minting a fresh RS256 App JWT and exchanging it at
// POST /app/installations/{installation_id}/access_tokens whenever the cached
// token is absent or within appTokenRefreshSkew of expiry. The RSA private key
// PEM is never returned or sent as a Bearer token.
func (s *Source) bearerToken(ctx context.Context) (string, error) {
	if !s.useAppAuth {
		return s.token, nil
	}

	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()

	now := s.clock()
	if s.installToken != "" && now.Add(appTokenRefreshSkew).Before(s.tokenExpiry) {
		return s.installToken, nil
	}

	jwtToken, err := signAppJWT(s.appID, s.appKey, now)
	if err != nil {
		return "", err
	}

	exchangeCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		exchangeCtx, cancel = context.WithTimeout(ctx, defaultHTTPTimeout)
		defer cancel()
	}

	tokenURL := fmt.Sprintf("%s/app/installations/%s/access_tokens", s.apiBase, url.PathEscape(s.installID))
	req, err := http.NewRequestWithContext(exchangeCtx, http.MethodPost, tokenURL, nil)
	if err != nil {
		return "", fmt.Errorf("github: build installation token request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+jwtToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("github: exchange installation token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body := redact.ReadHTTPError(resp.Body, 1024, req, jwtToken)
		return "", fmt.Errorf("github: installation token exchange failed: HTTP %d %s", resp.StatusCode, body)
	}

	var parsed installTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxTokenResponseBytes)).Decode(&parsed); err != nil {
		return "", fmt.Errorf("github: decode installation token response: %w", err)
	}
	tok := strings.TrimSpace(parsed.Token)
	if tok == "" {
		return "", errors.New("github: installation token response contained empty token")
	}
	if strings.Contains(tok, "PRIVATE KEY") {
		return "", errors.New("github: refusing unexpected private key material as installation token")
	}

	expiry := now.Add(defaultAppTokenTTL)
	if parsed.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(parsed.ExpiresAt)); err == nil {
			expiry = t.UTC()
		}
	}

	s.installToken = tok
	s.tokenExpiry = expiry
	return s.installToken, nil
}

func (s *Source) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func (s *Source) httpClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	return content.NewLiveHTTPClient(defaultHTTPTimeout)
}
