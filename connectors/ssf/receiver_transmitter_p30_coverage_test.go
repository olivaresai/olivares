// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ssf

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p30Sink struct {
	items []model.Observation
	err   error
}

func (s *p30Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.items = append(s.items, obs)
	return nil
}

func p30GenerateECKey(t *testing.T, kid string) (priv jose.JSONWebKey, pub jose.JSONWebKey) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	priv = jose.JSONWebKey{
		Key:       k,
		KeyID:     kid,
		Algorithm: string(jose.ES256),
		Use:       "sig",
	}
	pub = priv.Public()
	return priv, pub
}

func TestTransmitterAndVerifySETP30(t *testing.T) {
	priv, pub := p30GenerateECKey(t, "key-1")
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	tx := Transmitter{
		Issuer:   "https://idp.example.com",
		Audience: "https://olivares.example.com/ssf",
		Key:      priv,
	}

	tok, err := tx.RevokeSession(subjectID{Format: "opaque", ID: "agent-42"}, now, "jti-1")
	if err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}

	src := &Source{
		audience: "https://olivares.example.com/ssf",
		issuer:   "https://idp.example.com",
		keyset:   &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub}},
		now:      func() time.Time { return now },
	}

	set, err := src.verifySET(context.Background(), tok)
	if err != nil {
		t.Fatalf("verifySET valid token: %v", err)
	}
	if set.Iss != tx.Issuer || set.Jti != "jti-1" || set.SubID == nil || set.SubID.ID != "agent-42" {
		t.Fatalf("unexpected decoded SET: %+v", set)
	}

	t.Run("transmitter validation errors", func(t *testing.T) {
		if _, err := (Transmitter{Audience: "a", Key: priv}).RevokeSession(subjectID{ID: "u"}, now, "j"); err == nil {
			t.Error("expected error when issuer is empty")
		}
		if _, err := (Transmitter{Issuer: "i", Key: priv}).RevokeSession(subjectID{ID: "u"}, now, "j"); err == nil {
			t.Error("expected error when audience is empty")
		}
		noAlg := priv
		noAlg.Algorithm = ""
		if _, err := (Transmitter{Issuer: "i", Audience: "a", Key: noAlg}).RevokeSession(subjectID{ID: "u"}, now, "j"); err == nil {
			t.Error("expected error when signing key has no algorithm")
		}
	})

	t.Run("verifySET rejections", func(t *testing.T) {
		if _, err := src.verifySET(context.Background(), ""); err == nil {
			t.Error("expected error on empty SET")
		}
		if _, err := src.verifySET(context.Background(), "not.a.jws"); err == nil {
			t.Error("expected error on malformed SET")
		}

		// Wrong audience.
		origAud := src.audience
		src.audience = "https://other-receiver.example.com"
		if _, err := src.verifySET(context.Background(), tok); err == nil {
			t.Error("expected error on audience mismatch")
		}
		src.audience = origAud

		// Wrong issuer.
		origIss := src.issuer
		src.issuer = "https://other-idp.example.com"
		if _, err := src.verifySET(context.Background(), tok); err == nil {
			t.Error("expected error on issuer mismatch")
		}
		src.issuer = origIss

		// Future iat beyond leeway.
		futureTok, err := tx.RevokeSession(subjectID{ID: "u"}, now.Add(setLeeway+time.Minute), "jti-future")
		if err != nil {
			t.Fatalf("build future SET: %v", err)
		}
		if _, err := src.verifySET(context.Background(), futureTok); err == nil {
			t.Error("expected error on future iat")
		}

		// Expired exp beyond leeway + empty events.
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: priv}, (&jose.SignerOptions{}).WithHeader("kid", "key-1"))
		if err != nil {
			t.Fatalf("NewSigner: %v", err)
		}
		expPayload, _ := json.Marshal(setToken{
			Iss:    tx.Issuer,
			Aud:    audience{tx.Audience},
			Iat:    now.Add(-2 * time.Hour).Unix(),
			Exp:    now.Add(-setLeeway - time.Minute).Unix(),
			Jti:    "jti-exp",
			Events: map[string]json.RawMessage{evtSessionRevoked: json.RawMessage(`{}`)},
		})
		expObj, _ := signer.Sign(expPayload)
		expCompact, _ := expObj.CompactSerialize()
		if _, err := src.verifySET(context.Background(), expCompact); err == nil {
			t.Error("expected error on expired SET")
		}

		emptyEvPayload, _ := json.Marshal(setToken{
			Iss:    tx.Issuer,
			Aud:    audience{tx.Audience},
			Iat:    now.Unix(),
			Jti:    "jti-empty",
			Events: map[string]json.RawMessage{},
		})
		emptyEvObj, _ := signer.Sign(emptyEvPayload)
		emptyEvCompact, _ := emptyEvObj.CompactSerialize()
		if _, err := src.verifySET(context.Background(), emptyEvCompact); err == nil {
			t.Error("expected error on SET with no events")
		}

		// Symmetric HS256 rejected by asymmetric allow-list.
		hsSigner, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte("0123456789abcdef0123456789abcdef")}, nil)
		if err != nil {
			t.Fatalf("HS256 signer: %v", err)
		}
		hsObj, _ := hsSigner.Sign(expPayload)
		hsCompact, _ := hsObj.CompactSerialize()
		if _, err := src.verifySET(context.Background(), hsCompact); err == nil {
			t.Error("expected HS256 SET to be rejected")
		}
	})
}

func TestResolveKeyAndFetchJWKSP30(t *testing.T) {
	_, pub1 := p30GenerateECKey(t, "k1")
	_, pub2 := p30GenerateECKey(t, "k2")

	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub1, pub2}})
	}))
	defer jwksSrv.Close()

	src := &Source{
		jwksURL: jwksSrv.URL,
		doer:    jwksSrv.Client(),
		keyset:  &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub1}},
	}

	// Cache hit for k1.
	k, err := src.resolveKey(context.Background(), "k1")
	if err != nil || k.KeyID != "k1" {
		t.Fatalf("resolveKey(k1) = (%v, %v)", k, err)
	}
	// Cache miss for k2 triggers JWKS fetch.
	k, err = src.resolveKey(context.Background(), "k2")
	if err != nil || k.KeyID != "k2" {
		t.Fatalf("resolveKey(k2) = (%v, %v)", k, err)
	}
	// Missing kid returns error.
	if _, err := src.resolveKey(context.Background(), "unknown-kid"); err == nil {
		t.Error("expected error for unknown kid")
	}

	// Upstream 500 error propagation.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	srcErr := &Source{jwksURL: errSrv.URL, doer: errSrv.Client()}
	if _, err := srcErr.resolveKey(context.Background(), "k1"); err == nil {
		t.Error("expected error on JWKS HTTP 500")
	}
}

func TestSourceOpenCloseAndHandleP30(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Error("Open without audience succeeded, want error")
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"audience": "a", "jwks": "{bad"}}); err == nil {
		t.Error("Open with invalid inline JWKS succeeded, want error")
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"audience": "a"}}); err == nil {
		t.Error("Open without jwks or jwks_url succeeded, want error")
	}

	priv, pub := p30GenerateECKey(t, "k-open")
	jwksJSON, _ := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub}})

	if err := src.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"listen_addr": "0.0.0.0:0",
			"audience":    "https://olivares.example/ssf",
			"jwks":        string(jwksJSON),
		},
	}); err == nil {
		_ = src.Close(context.Background())
		t.Error("Open on public bind without allow_public_bind succeeded, want error")
	}

	if err := src.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"listen_addr": "127.0.0.1:0",
			"path":        "/custom/ssf",
			"audience":    "https://olivares.example/ssf",
			"issuer":      "https://idp.example",
			"jwks":        string(jwksJSON),
		},
	}); err != nil {
		t.Fatalf("Open loopback failed: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("second Close should swallow net.ErrClosed: %v", err)
	}

	// Test HTTP handler directly.
	now := time.Date(2026, 6, 15, 13, 0, 0, 0, time.UTC)
	src.now = func() time.Time { return now }
	sink := &p30Sink{}
	h := src.handle(context.Background(), sink)

	// Non-POST rejected with 405.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/custom/ssf", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET status=%d Allow=%q, want 405 POST", rec.Code, rec.Header().Get("Allow"))
	}

	// Invalid SET returns 400 with RFC 8935 error JSON.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/custom/ssf", strings.NewReader("garbage")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid SET status=%d, want 400", rec.Code)
	}
	var errBody map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["err"] != "authentication_failed" {
		t.Errorf("unexpected error body: %s", rec.Body.String())
	}

	// Valid SET emits finding and returns 202.
	tx := Transmitter{Issuer: "https://idp.example", Audience: "https://olivares.example/ssf", Key: priv}
	tok, err := tx.RevokeSession(subjectID{Format: "email", Email: "agent@example.com"}, now, "jti-http")
	if err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/custom/ssf", strings.NewReader(tok)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("valid SET status=%d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(sink.items) != 1 {
		t.Fatalf("emitted %d items, want 1", len(sink.items))
	}

	// Sink error returns 503 (use a fresh jti so replay protection does not reject with 400 first).
	tokErr, err := tx.RevokeSession(subjectID{Format: "email", Email: "agent@example.com"}, now, "jti-http-err")
	if err != nil {
		t.Fatalf("RevokeSession (err): %v", err)
	}
	errH := src.handle(context.Background(), &p30Sink{err: errors.New("down")})
	rec = httptest.NewRecorder()
	errH.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/custom/ssf", strings.NewReader(tokErr)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("sink error status=%d, want 503", rec.Code)
	}
}

func TestAudienceJSONAndHelpersP30(t *testing.T) {
	var single audience
	if err := json.Unmarshal([]byte(`"https://recv.example"`), &single); err != nil {
		t.Fatalf("unmarshal string audience: %v", err)
	}
	if !single.contains("https://recv.example") || single.contains("other") {
		t.Errorf("unexpected single audience: %v", single)
	}

	var multi audience
	if err := json.Unmarshal([]byte(`["a","b"]`), &multi); err != nil {
		t.Fatalf("unmarshal array audience: %v", err)
	}
	if !multi.contains("b") {
		t.Errorf("expected multi audience to contain 'b': %v", multi)
	}
	raw, err := json.Marshal(multi)
	if err != nil || string(raw) != `["a","b"]` {
		t.Errorf("MarshalJSON = (%q, %v)", string(raw), err)
	}

	var bad audience
	if err := json.Unmarshal([]byte(`123`), &bad); err == nil {
		t.Error("expected error unmarshaling number as audience")
	}

	_, pub1 := p30GenerateECKey(t, "k1")
	_, pub2 := p30GenerateECKey(t, "k2")
	if lookupKey(nil, "k1") != nil {
		t.Error("lookupKey(nil) should be nil")
	}
	if k := lookupKey(&jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub1}}, ""); k == nil || k.KeyID != "k1" {
		t.Errorf("lookupKey sole key with empty kid = %v", k)
	}
	if k := lookupKey(&jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub1, pub2}}, ""); k != nil {
		t.Errorf("lookupKey multi-key with empty kid should be nil, got %v", k)
	}

	if got := firstNonEmpty("", "", "x", "y"); got != "x" {
		t.Errorf("firstNonEmpty = %q, want x", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty empty = %q, want empty", got)
	}
}
