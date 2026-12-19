// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ssf

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61SSFSink struct {
	obs []model.Observation
	err error
}

func (s *p61SSFSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

type p61Doer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (d p61Doer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

func p61GenRSAKey(t *testing.T, kid string) (jose.JSONWebKey, jose.JSONWebKeySet) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	privJWK := jose.JSONWebKey{Key: priv, KeyID: kid, Algorithm: string(jose.RS256), Use: "sig"}
	pubSet := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &priv.PublicKey, KeyID: kid, Algorithm: string(jose.RS256), Use: "sig"}}}
	return privJWK, pubSet
}

func p61SignRawSET(t *testing.T, key jose.JSONWebKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("secevent+jwt").WithHeader("kid", key.KeyID),
	)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("Marshal claims: %v", err)
	}
	obj, err := signer.Sign(payload)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		t.Fatalf("CompactSerialize: %v", err)
	}
	return s
}

func TestSubjectIDRefAndDecodeCAEPEventP61(t *testing.T) {
	var nilSub *subjectID
	if nilSub.ref() != "" {
		t.Fatal("nil subjectID ref should be empty")
	}
	if (&subjectID{ID: " id-1 ", Email: "a@b.example"}).ref() != "id-1" {
		t.Error("ID should take priority over Email")
	}
	if (&subjectID{Email: " a@b.example ", URI: "urn:u"}).ref() != "a@b.example" {
		t.Error("Email should take priority over URI")
	}
	if (&subjectID{URI: " urn:u ", Sub: "sub-1"}).ref() != "urn:u" {
		t.Error("URI should take priority over Sub")
	}
	if (&subjectID{Sub: " sub-1 "}).ref() != "sub-1" {
		t.Error("Sub fallback failed")
	}
	if (&subjectID{}).ref() != "" {
		t.Error("empty subjectID should return empty ref")
	}

	if ev, err := decodeCAEPEvent(nil); err != nil || ev.EventTimestamp != 0 {
		t.Fatalf("decodeCAEPEvent(nil) = (%+v, %v)", ev, err)
	}
	if _, err := decodeCAEPEvent(json.RawMessage(`{invalid`)); err == nil {
		t.Fatal("expected error for malformed CAEP event JSON")
	}
	if !isRevocation("revoke") || !isRevocation(" DELETE ") || isRevocation("update") || isRevocation("") {
		t.Fatal("unexpected isRevocation results")
	}
	if slug(evtSessionRevoked) != "session-revoked" {
		t.Errorf("slug = %q, want session-revoked", slug(evtSessionRevoked))
	}
}

func TestClassifyAndDeriveFindingAllCAEPTypesP61(t *testing.T) {
	fallback := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)
	setSub := &subjectID{Email: "agent@corp.example"}

	cases := []struct {
		etype   string
		ev      caepEvent
		wantK   string
		wantSev model.Severity
	}{
		{evtSessionRevoked, caepEvent{}, "caep_session_revoked", model.SeverityHigh},
		{evtCredentialChange, caepEvent{ChangeType: "revoke"}, "caep_credential_revoked", model.SeverityHigh},
		{evtCredentialChange, caepEvent{ChangeType: "update"}, "caep_credential_change", model.SeverityMedium},
		{evtTokenClaimsChange, caepEvent{}, "caep_token_claims_change", model.SeverityMedium},
		{evtAssuranceLevelChange, caepEvent{}, "caep_assurance_change", model.SeverityMedium},
		{evtDeviceComplianceChange, caepEvent{}, "caep_device_compliance_change", model.SeverityMedium},
		{evtRiskLevelChange, caepEvent{}, "caep_risk_level_change", model.SeverityMedium},
		{evtSessionEstablished, caepEvent{EventTimestamp: 1780000100}, "caep_session_event", model.SeverityInfo},
		{evtSessionPresented, caepEvent{}, "caep_session_event", model.SeverityInfo},
	}
	for _, tc := range cases {
		f, ok := deriveFinding(tc.etype, tc.ev, setSub, "https://idp.example", "jti-1", fallback)
		if !ok {
			t.Fatalf("deriveFinding(%s) returned false", tc.etype)
		}
		if f.Kind != tc.wantK || f.Severity != tc.wantSev || f.SubjectRef != "agent@corp.example" {
			t.Errorf("deriveFinding(%s) = (%q, %s, %q), want (%q, %s, agent@corp.example)", tc.etype, f.Kind, f.Severity, f.SubjectRef, tc.wantK, tc.wantSev)
		}
		if tc.ev.EventTimestamp > 0 && f.OccurredAt.Unix() != tc.ev.EventTimestamp {
			t.Errorf("OccurredAt = %d, want %d", f.OccurredAt.Unix(), tc.ev.EventTimestamp)
		}
		if tc.ev.EventTimestamp == 0 && !f.OccurredAt.Equal(fallback) {
			t.Errorf("OccurredAt = %v, want fallback %v", f.OccurredAt, fallback)
		}
	}

	if _, ok := deriveFinding("https://schemas.openid.net/secevent/risc/event-type/unknown", caepEvent{}, setSub, "iss", "jti", fallback); ok {
		t.Fatal("expected unknown event type to return ok=false")
	}
}

func TestAudienceJSONAndLookupKeyP61(t *testing.T) {
	var aOne audience
	if err := json.Unmarshal([]byte(`"https://recv.example"`), &aOne); err != nil || !aOne.contains("https://recv.example") {
		t.Fatalf("single audience unmarshal: err=%v aud=%v", err, aOne)
	}
	var aMany audience
	if err := json.Unmarshal([]byte(`["a","b"]`), &aMany); err != nil || !aMany.contains("b") || aMany.contains("c") {
		t.Fatalf("array audience unmarshal: err=%v aud=%v", err, aMany)
	}
	var aBad audience
	if err := json.Unmarshal([]byte(`123`), &aBad); err == nil {
		t.Fatal("expected error unmarshaling number into audience")
	}
	raw, err := json.Marshal(aMany)
	if err != nil || string(raw) != `["a","b"]` {
		t.Fatalf("audience MarshalJSON = (%q, %v)", string(raw), err)
	}

	if lookupKey(nil, "k1") != nil {
		t.Fatal("lookupKey(nil) must return nil")
	}
	_, ks1 := p61GenRSAKey(t, "k1")
	if lookupKey(&ks1, "") == nil {
		t.Fatal("lookupKey with empty kid and 1 key should return sole key")
	}
	if lookupKey(&ks1, "missing") != nil {
		t.Fatal("lookupKey with missing kid should return nil")
	}
	ks2 := jose.JSONWebKeySet{Keys: append(ks1.Keys, ks1.Keys[0])}
	if lookupKey(&ks2, "") != nil {
		t.Fatal("lookupKey with empty kid and 2 keys should return nil")
	}
	if firstNonEmpty("", "x", "y") != "x" || firstNonEmpty("", "") != "" {
		t.Fatal("unexpected firstNonEmpty result")
	}
}

func TestTransmitterValidationAndVerifySETErrorsP61(t *testing.T) {
	now := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)
	privJWK, pubSet := p61GenRSAKey(t, "k1")

	if _, err := (Transmitter{Audience: "aud", Key: privJWK}).RevokeSession(subjectID{ID: "u1"}, now, "j1"); err == nil {
		t.Fatal("expected error for missing transmitter issuer")
	}
	if _, err := (Transmitter{Issuer: "iss", Audience: "aud", Key: jose.JSONWebKey{Key: privJWK.Key}}).RevokeSession(subjectID{ID: "u1"}, now, "j1"); err == nil {
		t.Fatal("expected error for missing signing key algorithm")
	}

	s := &Source{
		audience: "https://recv.example",
		issuer:   "https://idp.example",
		keyset:   &pubSet,
		now:      func() time.Time { return now },
	}

	if _, err := s.verifySET(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty SET")
	}
	if _, err := s.verifySET(context.Background(), "not-a-jws"); err == nil {
		t.Fatal("expected error for malformed JWS")
	}

	// Wrong audience, wrong issuer, future iat, expired exp, empty events.
	badTokens := []struct {
		name   string
		claims map[string]any
	}{
		{"wrong_aud", map[string]any{"iss": "https://idp.example", "aud": "other", "iat": now.Unix(), "events": map[string]any{evtSessionRevoked: map[string]any{}}}},
		{"wrong_iss", map[string]any{"iss": "https://wrong.example", "aud": "https://recv.example", "iat": now.Unix(), "events": map[string]any{evtSessionRevoked: map[string]any{}}}},
		{"future_iat", map[string]any{"iss": "https://idp.example", "aud": "https://recv.example", "iat": now.Add(10 * time.Minute).Unix(), "events": map[string]any{evtSessionRevoked: map[string]any{}}}},
		{"expired_exp", map[string]any{"iss": "https://idp.example", "aud": "https://recv.example", "iat": now.Add(-20 * time.Minute).Unix(), "exp": now.Add(-10 * time.Minute).Unix(), "events": map[string]any{evtSessionRevoked: map[string]any{}}}},
		{"no_events", map[string]any{"iss": "https://idp.example", "aud": "https://recv.example", "iat": now.Unix(), "events": map[string]any{}}},
	}
	for _, tc := range badTokens {
		tok := p61SignRawSET(t, privJWK, tc.claims)
		if _, err := s.verifySET(context.Background(), tok); err == nil {
			t.Errorf("verifySET(%s) succeeded, want error", tc.name)
		}
	}
}

func TestSourceOpenErrorsResolveKeyJWKSAndHandlerP61(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) < 7 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("expected error when audience is missing")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"audience": "aud", "jwks": "{bad"}}); err == nil {
		t.Fatal("expected error for invalid inline jwks")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"audience": "aud"}}); err == nil {
		t.Fatal("expected error when neither jwks nor jwks_url is provided")
	}

	// resolveKey fetches rotated JWKS via in-memory httpx.Doer on kid miss.
	now := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)
	privJWK, pubSet := p61GenRSAKey(t, "k-rot")
	pubBytes, err := json.Marshal(pubSet)
	if err != nil {
		t.Fatalf("marshal pubSet: %v", err)
	}
	src := &Source{
		audience: "https://recv.example",
		issuer:   "https://idp.example",
		jwksURL:  "https://idp.example/jwks.json",
		now:      func() time.Time { return now },
		doer: p61Doer{fn: func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewReader(pubBytes)),
			}, nil
		}},
	}

	sink := &p61SSFSink{}
	h := src.handle(context.Background(), sink)

	// Non-POST returns 405.
	rec405 := httptest.NewRecorder()
	h(rec405, httptest.NewRequest(http.MethodGet, defaultPath, nil))
	if rec405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec405.Code)
	}

	// Invalid SET returns 400 with authentication_failed.
	rec400 := httptest.NewRecorder()
	h(rec400, httptest.NewRequest(http.MethodPost, defaultPath, strings.NewReader("garbage")))
	if rec400.Code != http.StatusBadRequest || !strings.Contains(rec400.Body.String(), "authentication_failed") {
		t.Fatalf("invalid SET response = %d %q", rec400.Code, rec400.Body.String())
	}

	// Valid SET triggers JWKS fetch, verifies, emits finding, returns 202.
	tx := Transmitter{Issuer: "https://idp.example", Audience: "https://recv.example", Key: privJWK}
	tok, err := tx.RevokeSession(subjectID{Format: "opaque", ID: "agent-7"}, now, "jti-7")
	if err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	rec202 := httptest.NewRecorder()
	h(rec202, httptest.NewRequest(http.MethodPost, defaultPath, strings.NewReader(tok)))
	if rec202.Code != http.StatusAccepted || len(sink.obs) != 1 {
		t.Fatalf("valid SET response = %d obs=%d", rec202.Code, len(sink.obs))
	}

	// Sink error returns 503 (use a fresh jti so replay protection does not reject with 400 first).
	tokErr, err := tx.RevokeSession(subjectID{Format: "opaque", ID: "agent-7"}, now, "jti-7-err")
	if err != nil {
		t.Fatalf("RevokeSession (err): %v", err)
	}
	errHandler := src.handle(context.Background(), &p61SSFSink{err: errors.New("down")})
	rec503 := httptest.NewRecorder()
	errHandler(rec503, httptest.NewRequest(http.MethodPost, defaultPath, strings.NewReader(tokErr)))
	if rec503.Code != http.StatusServiceUnavailable {
		t.Fatalf("sink error status = %d, want 503", rec503.Code)
	}
}
