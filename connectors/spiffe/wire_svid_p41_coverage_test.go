// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package spiffe

import (
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func TestParseSpiffeAndFromPartsP41(t *testing.T) {
	if got := parseSpiffe("   "); got != (spiffeID{}) {
		t.Fatalf("empty parseSpiffe = %+v, want zero", got)
	}

	full := parseSpiffe("  spiffe://corp.example/ns/prod/sa/web  ")
	if full.trustDomain() != "corp.example" || full.pth != "/ns/prod/sa/web" || full.full != "spiffe://corp.example/ns/prod/sa/web" {
		t.Fatalf("parseSpiffe full = %+v", full)
	}

	bare := parseSpiffe("spiffe://corp.example")
	if bare.trustDomain() != "corp.example" || bare.pth != "" || bare.full != "spiffe://corp.example" {
		t.Fatalf("parseSpiffe bare = %+v", bare)
	}

	noScheme := parseSpiffe("corp.example/workload/a")
	if noScheme.trustDomain() != "corp.example" || noScheme.pth != "/workload/a" || noScheme.full != "spiffe://corp.example/workload/a" {
		t.Fatalf("parseSpiffe no scheme = %+v", noScheme)
	}

	// fromParts normalizes missing leading slash and strips embedded scheme+td from path.
	p1 := fromParts("spiffe://corp.example", "ns/dev/sa/api")
	if p1.td != "corp.example" || p1.pth != "/ns/dev/sa/api" || p1.full != "spiffe://corp.example/ns/dev/sa/api" {
		t.Fatalf("fromParts leading slash = %+v", p1)
	}
	p2 := fromParts("corp.example", "spiffe://corp.example/ns/dev")
	if p2.pth != "/ns/dev" || p2.full != "spiffe://corp.example/ns/dev" {
		t.Fatalf("fromParts strip embedded td = %+v", p2)
	}
	if empty := fromParts(" ", " "); empty != (spiffeID{}) {
		t.Fatalf("fromParts empty = %+v, want zero", empty)
	}
}

func TestLookupKeyAndTimeOfP41(t *testing.T) {
	if k := lookupKey(nil, "k1"); k != nil {
		t.Fatalf("nil keyset should return nil")
	}

	single := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{KeyID: "k1"}}}
	if k := lookupKey(single, "k1"); k == nil || k.KeyID != "k1" {
		t.Errorf("exact kid hit failed: %+v", k)
	}
	if k := lookupKey(single, "missing"); k != nil {
		t.Errorf("missing kid should return nil, got %+v", k)
	}
	if k := lookupKey(single, ""); k == nil || k.KeyID != "k1" {
		t.Errorf("empty kid with single key should fall back to sole key: %+v", k)
	}

	multi := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{KeyID: "k1"}, {KeyID: "k2"}}}
	if k := lookupKey(multi, ""); k != nil {
		t.Errorf("empty kid with multiple keys must return nil, got %+v", k)
	}

	// timeOf handles nil and non-nil NumericDate.
	if got := timeOf(nil); !got.IsZero() {
		t.Errorf("timeOf(nil) = %v, want zero", got)
	}
	ref := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if got := timeOf(jwt.NewNumericDate(ref)); !got.Equal(ref) {
		t.Errorf("timeOf(ref) = %v, want %v", got, ref)
	}
}

func TestValidateClaimsP41(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	vr := &Verifier{
		audience: "https://api.example",
		now:      func() time.Time { return now },
	}

	validClaims := jwt.Claims{
		Subject:   "spiffe://corp.example/ns/prod/sa/worker",
		Audience:  jwt.Audience{"https://api.example"},
		Expiry:    jwt.NewNumericDate(now.Add(5 * time.Minute)),
		NotBefore: jwt.NewNumericDate(now.Add(-time.Minute)),
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
	}
	if err := vr.validateClaims(validClaims, "corp.example"); err != nil {
		t.Fatalf("valid claims rejected: %v", err)
	}

	// Non-SPIFFE subject.
	badSub := validClaims
	badSub.Subject = "https://corp.example/user"
	if err := vr.validateClaims(badSub, "corp.example"); err == nil {
		t.Errorf("non-SPIFFE subject should fail")
	}

	// Trust domain mismatch.
	if err := vr.validateClaims(validClaims, "other.example"); err == nil {
		t.Errorf("trust domain mismatch should fail")
	}

	// Audience mismatch.
	badAud := validClaims
	badAud.Audience = jwt.Audience{"https://wrong.example"}
	if err := vr.validateClaims(badAud, "corp.example"); err == nil {
		t.Errorf("audience mismatch should fail")
	}

	// Missing exp.
	noExp := validClaims
	noExp.Expiry = nil
	if err := vr.validateClaims(noExp, "corp.example"); err == nil {
		t.Errorf("missing exp should fail")
	}

	// Expired within leeway succeeds; past leeway fails.
	withinLeeway := validClaims
	withinLeeway.Expiry = jwt.NewNumericDate(now.Add(-(svidLeeway - time.Second)))
	if err := vr.validateClaims(withinLeeway, "corp.example"); err != nil {
		t.Errorf("expiry within leeway should pass: %v", err)
	}
	pastLeeway := validClaims
	pastLeeway.Expiry = jwt.NewNumericDate(now.Add(-(svidLeeway + time.Second)))
	if err := vr.validateClaims(pastLeeway, "corp.example"); err == nil {
		t.Errorf("expiry past leeway should fail")
	}

	// NotBefore and IssuedAt past future leeway fail.
	futureNBF := validClaims
	futureNBF.NotBefore = jwt.NewNumericDate(now.Add(svidLeeway + time.Second))
	if err := vr.validateClaims(futureNBF, "corp.example"); err == nil {
		t.Errorf("nbf past leeway should fail")
	}
	futureIAT := validClaims
	futureIAT.IssuedAt = jwt.NewNumericDate(now.Add(svidLeeway + time.Second))
	if err := vr.validateClaims(futureIAT, "corp.example"); err == nil {
		t.Errorf("iat past leeway should fail")
	}
}

func TestNewVerifierConfigValidationP41(t *testing.T) {
	// No trust source configured fails closed.
	if _, err := NewVerifier(VerifierConfig{}, nil); err == nil {
		t.Errorf("empty VerifierConfig should fail")
	}

	// Invalid inline JWKS JSON fails.
	if _, err := NewVerifier(VerifierConfig{JWKS: "{bad"}, nil); err == nil {
		t.Errorf("malformed inline JWKS should fail")
	}

	// Invalid inline bundle JSON fails.
	if _, err := NewVerifier(VerifierConfig{InlineBundles: map[string]string{"corp.example": "{bad"}}, nil); err == nil {
		t.Errorf("malformed inline bundle should fail")
	}

	// Federation missing bundle endpoint URL fails.
	if _, err := NewVerifier(VerifierConfig{
		Federations: []FederationEndpoint{{TrustDomain: "partner.example"}},
	}, nil); err == nil {
		t.Errorf("federation without URL should fail")
	}

	// https_spiffe without EndpointSpiffeID fails closed.
	if _, err := NewVerifier(VerifierConfig{
		Federations: []FederationEndpoint{{
			TrustDomain:       "partner.example",
			BundleEndpointURL: "https://bundle.partner.example",
			Profile:           ProfileHTTPSSpiffe,
		}},
	}, nil); err == nil {
		t.Errorf("https_spiffe without EndpointSpiffeID should fail")
	}

	// Unknown federation profile fails.
	if _, err := NewVerifier(VerifierConfig{
		Federations: []FederationEndpoint{{
			TrustDomain:       "partner.example",
			BundleEndpointURL: "https://bundle.partner.example",
			Profile:           "custom_profile",
		}},
	}, nil); err == nil {
		t.Errorf("unknown federation profile should fail")
	}

	// Valid federation defaults empty profile to ProfileHTTPSWeb.
	vr, err := NewVerifier(VerifierConfig{
		Federations: []FederationEndpoint{{
			TrustDomain:       "spiffe://partner.example",
			BundleEndpointURL: "https://bundle.partner.example",
		}},
	}, nil)
	if err != nil {
		t.Fatalf("valid federation VerifierConfig failed: %v", err)
	}
	if len(vr.endpoints) != 1 {
		t.Fatalf("expected 1 federation endpoint, got %d", len(vr.endpoints))
	}
	for _, ep := range vr.endpoints {
		if ep.Profile != ProfileHTTPSWeb {
			t.Errorf("default profile = %q, want %q", ep.Profile, ProfileHTTPSWeb)
		}
	}
}
