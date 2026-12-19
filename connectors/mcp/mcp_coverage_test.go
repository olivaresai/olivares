// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	jwt "github.com/go-jose/go-jose/v4/jwt"
)

func covGenerateECJWK(t *testing.T, alg string) jose.JSONWebKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	return jose.JSONWebKey{
		Key:       priv,
		KeyID:     "cov-key-1",
		Algorithm: alg,
		Use:       "sig",
	}
}

func TestCovMCPIssuerCredentialStoreIsolation(t *testing.T) {
	store := newIssuerCredentialStore()

	if _, ok := store.registrationFor("https://as-a.example.com"); ok {
		t.Fatal("expected empty registration lookup")
	}
	if _, ok := store.refreshTokenFor("https://as-a.example.com"); ok {
		t.Fatal("expected empty refresh token lookup")
	}

	idA := clientIdentity{method: identityDCR, clientID: "client-a", clientSecret: "secret-a"}
	store.putRegistration("https://as-a.example.com", idA)
	store.putRefreshToken("https://as-a.example.com", "rt-a")

	gotID, ok := store.registrationFor("https://as-a.example.com")
	if !ok || gotID.clientID != "client-a" || gotID.clientSecret != "secret-a" {
		t.Fatalf("registrationFor(as-a) = (%+v, %v)", gotID, ok)
	}
	if _, ok := store.registrationFor("https://as-b.example.com"); ok {
		t.Fatal("cross-issuer registration lookup must not succeed")
	}

	gotRT, ok := store.refreshTokenFor("https://as-a.example.com")
	if !ok || gotRT != "rt-a" {
		t.Fatalf("refreshTokenFor(as-a) = (%q, %v)", gotRT, ok)
	}
	if _, ok := store.refreshTokenFor("https://as-b.example.com"); ok {
		t.Fatal("cross-issuer refresh token lookup must not succeed")
	}

	// Rotation overwrites the stored refresh token for the same issuer.
	store.putRefreshToken("https://as-a.example.com", "rt-a-rotated")
	if got, _ := store.refreshTokenFor("https://as-a.example.com"); got != "rt-a-rotated" {
		t.Fatalf("rotated refresh token = %q, want rt-a-rotated", got)
	}
}

func TestCovMCPAvailabilityHelpersAndServerAuthConfigured(t *testing.T) {
	// cimdAvailability
	if got := cimdAvailability(authServerMetadata{ClientIDMetadataSupported: false}, &serverAuth{}); !strings.Contains(got, "not advertised") {
		t.Fatalf("cimdAvailability(not advertised) = %q", got)
	}
	if got := cimdAvailability(authServerMetadata{ClientIDMetadataSupported: true}, &serverAuth{}); !strings.Contains(got, "no client_id_metadata_url") {
		t.Fatalf("cimdAvailability(no url) = %q", got)
	}
	if got := cimdAvailability(authServerMetadata{ClientIDMetadataSupported: true}, &serverAuth{ClientIDMetadataURL: "https://client.example.com/meta.json"}); got != "available" {
		t.Fatalf("cimdAvailability(available) = %q, want available", got)
	}

	// dcrAvailability
	if got := dcrAvailability(authServerMetadata{}, &serverAuth{}); !strings.Contains(got, "no registration_endpoint") {
		t.Fatalf("dcrAvailability(no endpoint) = %q", got)
	}
	if got := dcrAvailability(authServerMetadata{RegistrationEndpoint: "https://as.example.com/register"}, &serverAuth{}); !strings.Contains(got, "not opted in") {
		t.Fatalf("dcrAvailability(not opted in) = %q", got)
	}
	if got := dcrAvailability(authServerMetadata{RegistrationEndpoint: "https://as.example.com/register"}, &serverAuth{DynamicRegistration: true}); got != "available" {
		t.Fatalf("dcrAvailability(available) = %q, want available", got)
	}

	// serverAuth.configured
	var nilAuth *serverAuth
	if nilAuth.configured() {
		t.Fatal("nil serverAuth.configured() = true, want false")
	}
	if (&serverAuth{}).configured() {
		t.Fatal("empty serverAuth.configured() = true, want false")
	}
	for _, a := range []*serverAuth{
		{BearerToken: "tok"},
		{ClientID: "cid"},
		{TokenURL: "https://as.example.com/token"},
		{ClientIDMetadataURL: "https://client.example.com/meta.json"},
		{DynamicRegistration: true},
	} {
		if !a.configured() {
			t.Fatalf("serverAuth%+v.configured() = false, want true", *a)
		}
	}

	// oauthRequiredError.Error
	if msg := (&oauthRequiredError{attempted: false}).Error(); !strings.Contains(msg, "no token binding configured") {
		t.Fatalf("oauthRequiredError(unattempted) = %q", msg)
	}
	if msg := (&oauthRequiredError{attempted: true}).Error(); !strings.Contains(msg, "token binding attempted") {
		t.Fatalf("oauthRequiredError(attempted) = %q", msg)
	}
}

func TestCovMCPAssertionKeyAndClientAssertionJWT(t *testing.T) {
	// Empty JWK returns (nil, nil).
	cEmpty := &oauthClient{auth: &serverAuth{ClientAssertionJWK: "   "}}
	if k, err := cEmpty.assertionKey(); err != nil || k != nil {
		t.Fatalf("assertionKey(empty) = (%v, %v), want (nil, nil)", k, err)
	}

	// Unparseable JSON fails.
	cBad := &oauthClient{auth: &serverAuth{ClientAssertionJWK: "{not-json"}}
	if _, err := cBad.assertionKey(); err == nil {
		t.Fatal("assertionKey(bad json) succeeded, want error")
	}

	// Public JWK fails (must be private).
	privJWK := covGenerateECJWK(t, string(jose.ES256))
	pubBytes, err := json.Marshal(privJWK.Public())
	if err != nil {
		t.Fatalf("marshal public JWK: %v", err)
	}
	cPub := &oauthClient{auth: &serverAuth{ClientAssertionJWK: string(pubBytes)}}
	if _, err := cPub.assertionKey(); err == nil {
		t.Fatal("assertionKey(public) succeeded, want error")
	}

	// Valid private JWK parses cleanly.
	privBytes, err := json.Marshal(privJWK)
	if err != nil {
		t.Fatalf("marshal private JWK: %v", err)
	}
	cPriv := &oauthClient{auth: &serverAuth{ClientAssertionJWK: string(privBytes)}}
	parsedKey, err := cPriv.assertionKey()
	if err != nil || parsedKey == nil || parsedKey.IsPublic() {
		t.Fatalf("assertionKey(private) = (%v, %v)", parsedKey, err)
	}

	// clientAssertionJWT requires key.Algorithm.
	noAlg := covGenerateECJWK(t, "")
	if _, err := clientAssertionJWT("cid-1", "https://as.example.com/token", &noAlg, time.Now()); err == nil {
		t.Fatal("clientAssertionJWT(no alg) succeeded, want error")
	}

	// Valid clientAssertionJWT signs and verifies claims.
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	tokenStr, err := clientAssertionJWT("https://client.example.com/meta.json", "https://as.example.com/token", parsedKey, now)
	if err != nil {
		t.Fatalf("clientAssertionJWT() error: %v", err)
	}
	parsedJWT, err := jwt.ParseSigned(tokenStr, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatalf("ParseSigned: %v", err)
	}
	var claims jwt.Claims
	if err := parsedJWT.Claims(parsedKey.Public(), &claims); err != nil {
		t.Fatalf("Claims verify: %v", err)
	}
	if claims.Issuer != "https://client.example.com/meta.json" || claims.Subject != "https://client.example.com/meta.json" {
		t.Fatalf("iss/sub = (%q, %q)", claims.Issuer, claims.Subject)
	}
	if len(claims.Audience) != 1 || claims.Audience[0] != "https://as.example.com/token" {
		t.Fatalf("aud = %v, want [https://as.example.com/token]", claims.Audience)
	}
	if claims.ID == "" || claims.IssuedAt.Time().Unix() != now.Unix() || claims.Expiry.Time().Unix() != now.Add(60*time.Second).Unix() {
		t.Fatalf("unexpected timing/jti claims: %+v", claims)
	}
}

func TestCovMCPClientIdentityForPriorityAndPinning(t *testing.T) {
	ctx := context.Background()

	// 1. Pre-registered with explicit matching issuer succeeds.
	cPinned := &oauthClient{
		auth:  &serverAuth{ClientID: "pre-cid", ClientSecret: "pre-sec", Issuer: "https://as.example.com"},
		store: newIssuerCredentialStore(),
	}
	id, err := cPinned.clientIdentityFor(ctx, authServerMetadata{Issuer: "https://as.example.com"})
	if err != nil || id.method != identityPreRegistered || id.clientID != "pre-cid" {
		t.Fatalf("pinned pre-registered = (%+v, %v)", id, err)
	}
	if obs := cPinned.registrationObservation(); obs == nil || obs.method != identityPreRegistered {
		t.Fatalf("registrationObservation = %+v", obs)
	}

	// Mismatched pinned issuer fails loudly.
	if _, err := cPinned.clientIdentityFor(ctx, authServerMetadata{Issuer: "https://other-as.example.com"}); err == nil {
		t.Fatal("expected error for mismatched pinned issuer")
	}

	// Unpinned pre-registered binds TOFU to first issuer, then refuses second issuer.
	cTOFU := &oauthClient{
		auth:  &serverAuth{ClientID: "tofu-cid", ClientSecret: "tofu-sec"},
		store: newIssuerCredentialStore(),
	}
	if _, err := cTOFU.clientIdentityFor(ctx, authServerMetadata{Issuer: "https://first.example.com"}); err != nil {
		t.Fatalf("TOFU first issuer error: %v", err)
	}
	if _, err := cTOFU.clientIdentityFor(ctx, authServerMetadata{Issuer: "https://second.example.com"}); err == nil {
		t.Fatal("expected TOFU rejection on second issuer")
	}

	// 2. CIMD succeeds for valid HTTPS URL with path, fails for invalid URL.
	cCIMD := &oauthClient{
		auth:  &serverAuth{ClientIDMetadataURL: "https://client.example.com/oauth/client.json"},
		store: newIssuerCredentialStore(),
	}
	asCIMD := authServerMetadata{Issuer: "https://as.example.com", ClientIDMetadataSupported: true}
	idCIMD, err := cCIMD.clientIdentityFor(ctx, asCIMD)
	if err != nil || idCIMD.method != identityCIMD || idCIMD.clientID != "https://client.example.com/oauth/client.json" {
		t.Fatalf("CIMD identity = (%+v, %v)", idCIMD, err)
	}

	cBadCIMD := &oauthClient{
		auth:  &serverAuth{ClientIDMetadataURL: "http://insecure.example.com/client.json"},
		store: newIssuerCredentialStore(),
	}
	if _, err := cBadCIMD.clientIdentityFor(ctx, asCIMD); err == nil {
		t.Fatal("expected error for non-HTTPS CIMD URL")
	}

	// 3. DCR reuses cached registration for the same issuer without network call.
	store := newIssuerCredentialStore()
	store.putRegistration("https://as-dcr.example.com", clientIdentity{method: identityDCR, clientID: "cached-dcr"})
	cDCR := &oauthClient{
		auth:  &serverAuth{DynamicRegistration: true},
		store: store,
	}
	idDCR, err := cDCR.clientIdentityFor(ctx, authServerMetadata{
		Issuer:               "https://as-dcr.example.com",
		RegistrationEndpoint: "https://as-dcr.example.com/register",
	})
	if err != nil || idDCR.method != identityDCR || idDCR.clientID != "cached-dcr" {
		t.Fatalf("cached DCR identity = (%+v, %v)", idDCR, err)
	}

	// 4. Exhausted options returns descriptive error.
	cNone := &oauthClient{auth: &serverAuth{}, store: newIssuerCredentialStore()}
	if _, err := cNone.clientIdentityFor(ctx, authServerMetadata{Issuer: "https://as-none.example.com"}); err == nil || !strings.Contains(err.Error(), "no client identification available") {
		t.Fatalf("exhausted options error = %v", err)
	}
}
