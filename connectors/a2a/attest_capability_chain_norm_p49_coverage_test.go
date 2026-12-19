// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package a2a

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	jose "github.com/go-jose/go-jose/v4"
	jwt "github.com/go-jose/go-jose/v4/jwt"
)

func TestAttestHeaderAndTypHelpersP49(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://webhook.example.test/push", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := exactlyOneHeader(req, attestationHeader); err == nil {
		t.Fatalf("expected error when header is missing")
	}
	req.Header.Add(attestationHeader, "   ")
	if _, err := exactlyOneHeader(req, attestationHeader); err == nil {
		t.Fatalf("expected error when header is blank")
	}
	req.Header.Set(attestationHeader, "  tok-1  ")
	got, err := exactlyOneHeader(req, attestationHeader)
	if err != nil || got != "tok-1" {
		t.Fatalf("exactlyOneHeader single = (%q, %v), want (tok-1, nil)", got, err)
	}
	req.Header.Add(attestationHeader, "tok-2")
	if _, err := exactlyOneHeader(req, attestationHeader); err == nil {
		t.Fatalf("expected error on duplicate header")
	}

	emptyTok := &jwt.JSONWebToken{}
	if err := requireTyp(emptyTok, attestationTyp); err == nil {
		t.Fatalf("expected error on token with no JOSE headers")
	}
	badTypTok := &jwt.JSONWebToken{
		Headers: []jose.Header{{ExtraHeaders: map[jose.HeaderKey]any{jose.HeaderType: "JWT"}}},
	}
	if err := requireTyp(badTypTok, attestationTyp); err == nil {
		t.Fatalf("expected error on mismatched typ")
	}
	goodTypTok := &jwt.JSONWebToken{
		Headers: []jose.Header{{ExtraHeaders: map[jose.HeaderKey]any{jose.HeaderType: "OAUTH-CLIENT-ATTESTATION+JWT"}}},
	}
	if err := requireTyp(goodTypTok, attestationTyp); err != nil {
		t.Fatalf("expected case-insensitive typ match, got %v", err)
	}

	v := &attestVerifier{
		anchor: &jose.JSONWebKeySet{
			Keys: []jose.JSONWebKey{{KeyID: "kid-1"}, {KeyID: "kid-2"}},
		},
	}
	if _, err := v.anchorKey(&jwt.JSONWebToken{}); err == nil {
		t.Fatalf("expected error when token has no headers")
	}
	if _, err := v.anchorKey(&jwt.JSONWebToken{Headers: []jose.Header{{KeyID: "missing"}}}); err == nil {
		t.Fatalf("expected error when kid not in anchor")
	}
	if k, err := v.anchorKey(&jwt.JSONWebToken{Headers: []jose.Header{{KeyID: "kid-1"}}}); err != nil || k.KeyID != "kid-1" {
		t.Fatalf("anchorKey(kid-1) = (%+v, %v)", k, err)
	}
}

func TestCapabilityGatesAndSchemeCompatibilityP49(t *testing.T) {
	if got := (&CapabilityError{Agent: "agent-a", Skill: "deploy", Reason: "not declared"}).Error(); !strings.Contains(got, "agent agent-a skill deploy") {
		t.Fatalf("CapabilityError(agent+skill) = %q", got)
	}
	if got := (&CapabilityError{Agent: "agent-a", Reason: "no stream"}).Error(); !strings.Contains(got, "agent agent-a: no stream") {
		t.Fatalf("CapabilityError(agent) = %q", got)
	}
	if got := (&CapabilityError{Reason: "generic"}).Error(); got != "a2a: capability denied: generic" {
		t.Fatalf("CapabilityError(default) = %q", got)
	}

	oidcSet := map[string]struct{}{"openIdConnect": {}}
	if !schemeKindCompatible(oidcSet, "oauth2") || !schemeKindCompatible(oidcSet, "openIdConnect") {
		t.Fatalf("expected oauth2 and openIdConnect compatible with openIdConnect scheme")
	}
	if schemeKindCompatible(oidcSet, "http") || schemeKindCompatible(map[string]struct{}{"http": {}}, "oauth2") {
		t.Fatalf("expected http and oauth2 not to cross-match")
	}

	if credentialSchemeKind(map[string]string{"Authorization": "Bearer abc"}) != "oauth2" {
		t.Fatalf("Bearer header should map to oauth2")
	}
	if credentialSchemeKind(map[string]string{"Authorization": "Basic abc"}) != "http" {
		t.Fatalf("Basic header should map to http")
	}
	if credentialSchemeKind(map[string]string{"Authorization": "Digest realm=x"}) != "http" {
		t.Fatalf("Digest header should map to http")
	}
	if credentialSchemeKind(map[string]string{"X-API-Key": "k"}) != "apiKey" {
		t.Fatalf("X-API-Key header should map to apiKey")
	}
	if credentialSchemeKind(map[string]string{"X-Other": "v"}) != "" {
		t.Fatalf("unrelated header should map to empty")
	}

	if err := requireSecurityScheme(AgentCard{}, "agent-a", ""); err == nil {
		t.Fatalf("expected refusal when no security schemes declared")
	}
	unrecognized := AgentCard{SecuritySchemes: map[string]securityScheme{"empty": {}}}
	if err := requireSecurityScheme(unrecognized, "agent-a", ""); err == nil {
		t.Fatalf("expected refusal when no recognized scheme kind")
	}
	oidcCard := AgentCard{
		Capabilities: &AgentCapabilities{Streaming: true, PushNotifications: true, ExtendedAgentCard: true},
		Skills:       []AgentSkill{{ID: "summarize", Name: "Summarize"}},
		SecuritySchemes: map[string]securityScheme{
			"oidc": {OpenIDConnect: &openIDConnectScheme{}},
		},
	}
	if err := requireSecurityScheme(oidcCard, "agent-a", ""); err != nil {
		t.Fatalf("floor-only security scheme check failed: %v", err)
	}
	if err := requireSecurityScheme(oidcCard, "agent-a", "oauth2"); err != nil {
		t.Fatalf("oauth2 credential should match oidc scheme: %v", err)
	}
	if err := requireSecurityScheme(oidcCard, "agent-a", "apiKey"); err == nil {
		t.Fatalf("apiKey credential should be refused against oidc scheme")
	}

	if err := requireDeclaredSkill(oidcCard, "agent-a", "  "); err != nil {
		t.Fatalf("blank skill should pass: %v", err)
	}
	if err := requireDeclaredSkill(oidcCard, "agent-a", "summarize"); err != nil {
		t.Fatalf("declared skill should pass: %v", err)
	}
	if err := requireDeclaredSkill(oidcCard, "agent-a", "deploy"); err == nil {
		t.Fatalf("undeclared skill should fail")
	}
	if err := requireStreaming(oidcCard, "agent-a"); err != nil {
		t.Fatalf("streaming should pass: %v", err)
	}
	if err := requirePushNotifications(oidcCard, "agent-a"); err != nil {
		t.Fatalf("pushNotifications should pass: %v", err)
	}
	if err := requireExtendedCard(oidcCard, "agent-a"); err != nil {
		t.Fatalf("extendedAgentCard should pass: %v", err)
	}
	noCaps := AgentCard{}
	if requireStreaming(noCaps, "agent-a") == nil || requirePushNotifications(noCaps, "agent-a") == nil || requireExtendedCard(noCaps, "agent-a") == nil {
		t.Fatalf("expected nil capabilities card to fail all capability gates")
	}
}

func TestDelegationChainEncodeDecodeAndEnforceP49(t *testing.T) {
	base := DelegationChain{Root: "req-1", Principal: "user-1", Hops: []string{"agent-a"}}
	next := base.appendHop("  agent-b  ")
	if !reflect.DeepEqual(base.Hops, []string{"agent-a"}) {
		t.Fatalf("appendHop mutated base chain: %v", base.Hops)
	}
	if !reflect.DeepEqual(next.Hops, []string{"agent-a", "agent-b"}) || next.Root != "req-1" || next.Principal != "user-1" {
		t.Fatalf("unexpected next chain: %+v", next)
	}

	encoded := next.encode()
	decoded := decodeChain(encoded)
	if decoded.Root != "req-1" || decoded.Principal != "user-1" || !reflect.DeepEqual(decoded.Hops, []string{"agent-a", "agent-b"}) {
		t.Fatalf("round-trip decodeChain = %+v, want %+v", decoded, next)
	}

	legacyJSON := `{"root":"leg-1","hops":[" a ",""," b "]}`
	legacyEnc := base64.RawURLEncoding.EncodeToString([]byte(legacyJSON))
	legacyDec := decodeChain(legacyEnc)
	if legacyDec.Root != "leg-1" || !reflect.DeepEqual(legacyDec.Hops, []string{"a", "b"}) {
		t.Fatalf("legacy decodeChain = %+v", legacyDec)
	}

	if got := decodeChain(strings.Repeat("a", maxChainHeaderLen+1)); !got.empty() {
		t.Fatalf("over-long header should decode to empty chain")
	}
	if got := decodeChain("not-valid-base64!!!"); !got.empty() {
		t.Fatalf("bad base64 should decode to empty chain")
	}
	if _, ok := decodeActChain(json.RawMessage(`"not-an-object"`)); ok {
		t.Fatalf("malformed act chain should return ok=false")
	}

	// Cycle check runs before depth check.
	_, err := enforceChain(ChainPolicy{MaxDepth: 1}, DelegationChain{Hops: []string{"agent-a"}}, "agent-a")
	var ce *ChainError
	if !errors.As(err, &ce) || !strings.Contains(ce.Reason, "cycle") {
		t.Fatalf("expected cycle ChainError, got %v", err)
	}
	if got := (&ChainError{Reason: "depth exceeded", Depth: 8}).Error(); !strings.Contains(got, "depth 8") {
		t.Fatalf("ChainError.Error() = %q", got)
	}

	// Depth limit enforcement (default and explicit).
	if (ChainPolicy{}).maxDepth() != defaultMaxDepth {
		t.Fatalf("default maxDepth = %d, want %d", (ChainPolicy{}).maxDepth(), defaultMaxDepth)
	}
	_, err = enforceChain(ChainPolicy{MaxDepth: 2}, DelegationChain{Hops: []string{"a", "b"}}, "c")
	if !errors.As(err, &ce) || !strings.Contains(ce.Reason, "maximum depth") {
		t.Fatalf("expected depth ChainError, got %v", err)
	}

	ctx := withChain(context.Background(), DelegationChain{})
	if got := chainFrom(ctx); !got.empty() {
		t.Fatalf("empty chain should not be stored in context")
	}
	ctx = withChain(context.Background(), next)
	if got := chainFrom(ctx); !reflect.DeepEqual(got, next) {
		t.Fatalf("chainFrom(ctx) = %+v, want %+v", got, next)
	}
}

func TestCardNormAndProtoDefaultsP49(t *testing.T) {
	if !isProtoDefault(nil) || !isProtoDefault("") || !isProtoDefault(false) ||
		!isProtoDefault(float64(0)) || !isProtoDefault(json.Number("0")) ||
		!isProtoDefault([]any{}) || !isProtoDefault(map[string]any{}) {
		t.Fatalf("expected all proto3 defaults to return true")
	}
	if isProtoDefault("x") || isProtoDefault(true) || isProtoDefault(float64(1)) ||
		isProtoDefault(json.Number("2.5")) || isProtoDefault([]any{"a"}) ||
		isProtoDefault(map[string]any{"k": "v"}) || isProtoDefault(42) {
		t.Fatalf("expected non-default values to return false")
	}

	raw := map[string]any{
		"name":        "agent-one",
		"description": "",      // REQUIRED: kept even when empty
		"skills":      []any{}, // REQUIRED: kept even when empty
		"version":     "1.0.0",
		"iconUrl":     "", // explicit-presence optional: kept
		"capabilities": map[string]any{
			"streaming":  false,   // explicit-presence optional: kept
			"extensions": []any{}, // implicit-presence repeated: stripped
		},
		"supportedInterfaces": []any{
			map[string]any{
				"url":             "https://agent.example.test",
				"protocolBinding": "JSONRPC",
				"protocolVersion": "1.0",
				"tenant":          "", // implicit-presence scalar: stripped
			},
		},
		"customExtension": "", // unknown property: kept verbatim
	}

	norm := normalizeCard(raw)
	if _, ok := norm["description"]; !ok {
		t.Fatalf("required field description must be kept")
	}
	if _, ok := norm["skills"]; !ok {
		t.Fatalf("required field skills must be kept")
	}
	if _, ok := norm["iconUrl"]; !ok {
		t.Fatalf("explicit field iconUrl must be kept")
	}
	if norm["customExtension"] != "" {
		t.Fatalf("unknown property customExtension must be kept verbatim")
	}
	caps := norm["capabilities"].(map[string]any)
	if _, ok := caps["streaming"]; !ok {
		t.Fatalf("explicit field capabilities.streaming must be kept")
	}
	if _, ok := caps["extensions"]; ok {
		t.Fatalf("implicit default capabilities.extensions must be stripped")
	}
	iface := norm["supportedInterfaces"].([]any)[0].(map[string]any)
	if _, ok := iface["tenant"]; ok {
		t.Fatalf("implicit default supportedInterfaces[0].tenant must be stripped")
	}
	// Verify input map was not mutated.
	origIface := raw["supportedInterfaces"].([]any)[0].(map[string]any)
	if _, ok := origIface["tenant"]; !ok {
		t.Fatalf("normalizeCard must not mutate input map")
	}
}
