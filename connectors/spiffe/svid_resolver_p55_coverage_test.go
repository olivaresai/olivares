// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package spiffe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/spiffe/go-spiffe/v2/bundle/spiffebundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
)

func genECKeyP55(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate EC key: %v", err)
	}
	return k
}

func TestNewVerifierValidationP55(t *testing.T) {
	badConfigs := []struct {
		name string
		cfg  VerifierConfig
	}{
		{"no trust source", VerifierConfig{}},
		{"malformed inline jwks", VerifierConfig{JWKS: "{bad"}},
		{"invalid inline bundle domain", VerifierConfig{InlineBundles: map[string]string{"bad domain!": "{}"}}},
		{"malformed inline bundle json", VerifierConfig{InlineBundles: map[string]string{"corp.example": "{bad"}}},
		{"federation invalid domain", VerifierConfig{Federations: []FederationEndpoint{{TrustDomain: "bad domain!", BundleEndpointURL: "https://b.example"}}}},
		{"federation missing url", VerifierConfig{Federations: []FederationEndpoint{{TrustDomain: "corp.example"}}}},
		{"https_spiffe missing endpoint id", VerifierConfig{Federations: []FederationEndpoint{{TrustDomain: "corp.example", BundleEndpointURL: "https://b.example", Profile: ProfileHTTPSSpiffe}}}},
		{"https_spiffe invalid endpoint id", VerifierConfig{Federations: []FederationEndpoint{{TrustDomain: "corp.example", BundleEndpointURL: "https://b.example", Profile: ProfileHTTPSSpiffe, EndpointSpiffeID: "not-a-spiffe-id"}}}},
		{"unknown profile", VerifierConfig{Federations: []FederationEndpoint{{TrustDomain: "corp.example", BundleEndpointURL: "https://b.example", Profile: "mtls_custom"}}}},
	}
	for _, tc := range badConfigs {
		if _, err := NewVerifier(tc.cfg, nil); err == nil {
			t.Errorf("%s: expected NewVerifier error, got nil", tc.name)
		}
	}

	v, err := NewVerifier(VerifierConfig{
		Federations: []FederationEndpoint{{
			TrustDomain:       "spiffe://partner.example",
			BundleEndpointURL: "https://bundle.partner.example",
		}},
	}, nil)
	if err != nil {
		t.Fatalf("valid federation NewVerifier error = %v", err)
	}
	td := spiffeid.RequireTrustDomainFromString("partner.example")
	if ep, ok := v.endpoints[td]; !ok || ep.Profile != ProfileHTTPSWeb {
		t.Fatalf("expected default ProfileHTTPSWeb for partner.example, got (%+v, %v)", ep, ok)
	}
}

func TestLookupKeyTimeOfAndVerifiedSVIDMethodsP55(t *testing.T) {
	k1 := genECKeyP55(t)
	k2 := genECKeyP55(t)
	jwk1 := jose.JSONWebKey{Key: k1.Public(), KeyID: "kid-1"}
	jwk2 := jose.JSONWebKey{Key: k2.Public(), KeyID: "kid-2"}

	if lookupKey(nil, "kid-1") != nil {
		t.Fatal("expected nil for nil keyset")
	}
	single := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwk1}}
	if got := lookupKey(single, "kid-1"); got == nil || got.KeyID != "kid-1" {
		t.Fatalf("lookupKey exact hit = %+v", got)
	}
	if got := lookupKey(single, "kid-miss"); got != nil {
		t.Fatalf("lookupKey miss = %+v, want nil", got)
	}
	if got := lookupKey(single, ""); got == nil || got.KeyID != "kid-1" {
		t.Fatalf("lookupKey single fallback = %+v", got)
	}
	multi := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwk1, jwk2}}
	if got := lookupKey(multi, ""); got != nil {
		t.Fatalf("lookupKey empty kid on multi-key set = %+v, want nil", got)
	}

	if !timeOf(nil).IsZero() {
		t.Fatal("expected zero time for nil NumericDate")
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if got := timeOf(jwt.NewNumericDate(now)); !got.Equal(now) {
		t.Fatalf("timeOf() = %v, want %v", got, now)
	}

	svid := VerifiedSVID{SpiffeID: "spiffe://corp.example/ns/app/sa/web", assertion: "raw.jwt.token"}
	if svid.Assertion() != "raw.jwt.token" || svid.RosterRef() != svid.SpiffeID {
		t.Fatalf("unexpected VerifiedSVID accessors: assertion=%q ref=%q", svid.Assertion(), svid.RosterRef())
	}
}

func TestFederatedAuthorityStoreBundleAndRefreshIfStaleP55(t *testing.T) {
	td := spiffeid.RequireTrustDomainFromString("partner.example")
	k1 := genECKeyP55(t)
	k2 := genECKeyP55(t)

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	v, err := NewVerifier(VerifierConfig{
		Federations: []FederationEndpoint{{
			TrustDomain:       "partner.example",
			BundleEndpointURL: "https://bundle.partner.example",
		}},
	}, nil)
	if err != nil {
		t.Fatalf("NewVerifier error = %v", err)
	}
	v.now = func() time.Time { return now }

	if _, ok := v.federatedAuthority(td, "k1"); ok {
		t.Fatal("expected false before any bundle stored")
	}

	b1 := spiffebundle.New(td)
	b1.SetRefreshHint(5 * time.Minute)
	if err := b1.AddJWTAuthority("k1", k1.Public()); err != nil {
		t.Fatalf("add jwt authority k1: %v", err)
	}
	v.storeBundle(td, b1)

	if _, ok := v.federatedAuthority(td, "k1"); !ok {
		t.Fatal("expected k1 to resolve after storeBundle")
	}
	if _, ok := v.federatedAuthority(td, ""); !ok {
		t.Fatal("expected empty kid to fall back to sole authority")
	}

	// Still fresh -> refreshIfStale must not call fetch.
	fetchCalls := 0
	v.fetch = func(context.Context, FederationEndpoint) (*spiffebundle.Bundle, error) {
		fetchCalls++
		b2 := spiffebundle.New(td)
		b2.SetRefreshHint(5 * time.Minute)
		_ = b2.AddJWTAuthority("k2", k2.Public())
		return b2, nil
	}
	v.refreshIfStale(context.Background(), td)
	if fetchCalls != 0 {
		t.Fatalf("expected 0 fetches while fresh, got %d", fetchCalls)
	}

	// Advance past refresh hint -> refreshIfStale fetches and replaces bundle.
	now = now.Add(6 * time.Minute)
	v.refreshIfStale(context.Background(), td)
	if fetchCalls != 1 {
		t.Fatalf("expected 1 fetch after refresh hint, got %d", fetchCalls)
	}
	if _, ok := v.federatedAuthority(td, "k2"); !ok {
		t.Fatal("expected k2 after stale refresh")
	}

	// Fetch failure on next stale refresh preserves cached k2.
	v.fetch = func(context.Context, FederationEndpoint) (*spiffebundle.Bundle, error) {
		return nil, errors.New("upstream down")
	}
	now = now.Add(6 * time.Minute)
	v.refreshIfStale(context.Background(), td)
	if _, ok := v.federatedAuthority(td, "k2"); !ok {
		t.Fatal("expected cached k2 to be preserved on refresh error")
	}
}

func TestResolveKeyAndValidateClaimsP55(t *testing.T) {
	td := spiffeid.RequireTrustDomainFromString("partner.example")
	kFed := genECKeyP55(t)
	kLegacy := genECKeyP55(t)

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	v := &Verifier{
		trustDomain: "corp.example",
		audience:    "https://api.example.com",
		endpoints: map[spiffeid.TrustDomain]FederationEndpoint{
			td: {TrustDomain: td.String(), BundleEndpointURL: "https://bundle.partner.example", Profile: ProfileHTTPSWeb},
		},
		fed:       spiffebundle.NewSet(),
		bootstrap: spiffebundle.NewSet(),
		fetchedAt: map[spiffeid.TrustDomain]time.Time{},
		keyset:    &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: kLegacy.Public(), KeyID: "legacy-1"}}},
		now:       func() time.Time { return now },
		fetch: func(context.Context, FederationEndpoint) (*spiffebundle.Bundle, error) {
			b := spiffebundle.New(td)
			_ = b.AddJWTAuthority("fed-1", kFed.Public())
			return b, nil
		},
	}

	key, federated, err := v.resolveKey(context.Background(), "partner.example", "fed-1")
	if err != nil || !federated || key == nil {
		t.Fatalf("resolveKey federated = (%v, %v, %v), want non-nil/true/nil", key, federated, err)
	}
	key, federated, err = v.resolveKey(context.Background(), "corp.example", "legacy-1")
	if err != nil || federated || key == nil {
		t.Fatalf("resolveKey legacy = (%v, %v, %v), want non-nil/false/nil", key, federated, err)
	}
	if _, _, err := v.resolveKey(context.Background(), "corp.example", "missing"); err == nil {
		t.Fatal("expected deny-closed error for missing legacy kid")
	}

	validClaims := jwt.Claims{
		Subject:   "spiffe://corp.example/workload/a",
		Audience:  jwt.Audience{"https://api.example.com"},
		Expiry:    jwt.NewNumericDate(now.Add(5 * time.Minute)),
		NotBefore: jwt.NewNumericDate(now.Add(-time.Minute)),
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
	}
	if err := v.validateClaims(validClaims, "corp.example"); err != nil {
		t.Fatalf("validClaims error = %v", err)
	}

	badClaims := []struct {
		name string
		mod  func(jwt.Claims) jwt.Claims
	}{
		{"non-spiffe subject", func(c jwt.Claims) jwt.Claims { c.Subject = "https://not-spiffe"; return c }},
		{"wrong trust domain", func(c jwt.Claims) jwt.Claims { c.Subject = "spiffe://other.example/w"; return c }},
		{"wrong audience", func(c jwt.Claims) jwt.Claims { c.Audience = jwt.Audience{"https://wrong"}; return c }},
		{"missing exp", func(c jwt.Claims) jwt.Claims { c.Expiry = nil; return c }},
		{"expired", func(c jwt.Claims) jwt.Claims {
			c.Expiry = jwt.NewNumericDate(now.Add(-svidLeeway - time.Second))
			return c
		}},
		{"not yet valid", func(c jwt.Claims) jwt.Claims {
			c.NotBefore = jwt.NewNumericDate(now.Add(svidLeeway + time.Second))
			return c
		}},
		{"issued in future", func(c jwt.Claims) jwt.Claims {
			c.IssuedAt = jwt.NewNumericDate(now.Add(svidLeeway + time.Second))
			return c
		}},
	}
	for _, tc := range badClaims {
		if err := v.validateClaims(tc.mod(validClaims), "corp.example"); err == nil {
			t.Errorf("%s: expected validateClaims error, got nil", tc.name)
		}
	}
}
