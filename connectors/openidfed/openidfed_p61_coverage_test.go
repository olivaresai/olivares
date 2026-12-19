// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openidfed

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61FedEntity struct {
	id      string
	signJWK jose.JSONWebKey
	pubSet  jose.JSONWebKeySet
}

func p61NewEntity(t *testing.T, id, kid string) p61FedEntity {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	return p61FedEntity{
		id:      id,
		signJWK: jose.JSONWebKey{Key: priv, KeyID: kid, Algorithm: string(jose.RS256), Use: "sig"},
		pubSet:  jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &priv.PublicKey, KeyID: kid, Algorithm: string(jose.RS256), Use: "sig"}}},
	}
}

func (e p61FedEntity) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: e.signJWK},
		(&jose.SignerOptions{}).WithType("entity-statement+jwt").WithHeader("kid", e.signJWK.KeyID),
	)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	b, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("Marshal claims: %v", err)
	}
	obj, err := signer.Sign(b)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		t.Fatalf("CompactSerialize: %v", err)
	}
	return s
}

type p61MemFetcher struct {
	configs map[string]string
	stmts   map[string]string // key: iss + "|" + sub
}

func (f *p61MemFetcher) FetchConfig(_ context.Context, entityID string) (string, error) {
	if s, ok := f.configs[entityID]; ok {
		return s, nil
	}
	return "", errors.New("not found")
}

func (f *p61MemFetcher) FetchStatement(_ context.Context, _, iss, sub string) (string, error) {
	if s, ok := f.stmts[iss+"|"+sub]; ok {
		return s, nil
	}
	return "", errors.New("statement not found")
}

type p61FedDoer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (d p61FedDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type p61FedSink struct {
	obs []model.Observation
}

func (s *p61FedSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestMapAssuranceExplicitAndRawValuesP61(t *testing.T) {
	empty := MapAssurance([]string{"", "   "})
	if empty.HasAny() || empty.RawAssurance != nil {
		t.Fatalf("expected empty Assurance, got %+v", empty)
	}

	a := MapAssurance([]string{
		"ial1",
		"NIST IAL-3 and aal_2",
		"FAL 1",
		"fal2",
		"https://refeds.org/profile/cappuccino",
		"https://refeds.org/assurance/IAP/high",
	})
	if !a.HasAny() {
		t.Fatal("expected HasAny() == true")
	}
	if a.IAL != "IAL3" || a.AAL != "AAL2" || a.FAL != "FAL2" {
		t.Fatalf("unexpected NIST levels: %+v", a)
	}
	if len(a.RawAssurance) != 2 {
		t.Fatalf("expected 2 unmapped RawAssurance values, got %v", a.RawAssurance)
	}

	rawOnly := MapAssurance([]string{"https://refeds.org/profile/espresso"})
	if rawOnly.HasAny() || len(rawOnly.RawAssurance) != 1 {
		t.Fatalf("expected RawAssurance only without fabricated NIST levels: %+v", rawOnly)
	}
}

func TestStatementHelpersAndLookupKeyP61(t *testing.T) {
	if (entityStatement{}).fetchEndpoint() != "" {
		t.Error("empty metadata should yield empty fetchEndpoint")
	}
	if (entityStatement{Metadata: json.RawMessage(`{bad`)}).fetchEndpoint() != "" {
		t.Error("invalid metadata JSON should yield empty fetchEndpoint")
	}
	st := entityStatement{Metadata: json.RawMessage(`{"federation_entity":{"federation_fetch_endpoint":" https://ta.example/fetch "}}`)}
	if got := st.fetchEndpoint(); got != "https://ta.example/fetch" {
		t.Errorf("fetchEndpoint = %q, want https://ta.example/fetch", got)
	}

	if _, err := peekStatement("only.two"); err == nil {
		t.Fatal("expected error for non-3-part JWT")
	}
	if _, err := peekStatement("a.!!!.c"); err == nil {
		t.Fatal("expected error for invalid base64 payload")
	}
	if _, err := peekStatement("a.e2JhZA.c"); err == nil {
		t.Fatal("expected error for invalid JSON payload")
	}

	if lookupKey(nil, "k1") != nil {
		t.Fatal("lookupKey(nil) must return nil")
	}
	ent := p61NewEntity(t, "https://e.example", "k1")
	if lookupKey(&ent.pubSet, "") == nil {
		t.Fatal("lookupKey empty kid with 1 key should return sole key")
	}
	if lookupKey(&ent.pubSet, "missing") != nil {
		t.Fatal("lookupKey missing kid should return nil")
	}
	two := jose.JSONWebKeySet{Keys: append(ent.pubSet.Keys, ent.pubSet.Keys[0])}
	if lookupKey(&two, "") != nil {
		t.Fatal("lookupKey empty kid with 2 keys should return nil")
	}

	gotList := splitList(" https://a.example, https://b.example\t\nhttps://c.example ")
	if len(gotList) != 3 || gotList[0] != "https://a.example" || gotList[2] != "https://c.example" {
		t.Fatalf("unexpected splitList: %v", gotList)
	}
}

func TestResolverErrorPathsCycleAndDepthP61(t *testing.T) {
	now := time.Unix(1780000000, 0).UTC()
	entA := p61NewEntity(t, "https://a.example", "ka")
	entB := p61NewEntity(t, "https://b.example", "kb")

	// No trust anchors configured.
	rNoTA := NewResolver(nil, &p61MemFetcher{})
	if _, err := rNoTA.Resolve(context.Background(), entA.id); err == nil {
		t.Fatal("expected error when no trust anchors are configured")
	}

	// Cycle A -> B -> A must terminate with error (no infinite recursion).
	cycFetcher := &p61MemFetcher{
		configs: map[string]string{
			entA.id: entA.sign(t, map[string]any{"iss": entA.id, "sub": entA.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jwks": entA.pubSet, "authority_hints": []string{entB.id}}),
			entB.id: entB.sign(t, map[string]any{"iss": entB.id, "sub": entB.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jwks": entB.pubSet, "authority_hints": []string{entA.id}}),
		},
	}
	rCyc := NewResolver([]string{"https://anchor.example"}, cycFetcher)
	rCyc.now = func() time.Time { return now }
	if _, err := rCyc.Resolve(context.Background(), entA.id); err == nil {
		t.Fatal("expected error for cyclic authority_hints")
	}

	// Expired self-signed config must be rejected.
	expFetcher := &p61MemFetcher{
		configs: map[string]string{
			entA.id: entA.sign(t, map[string]any{"iss": entA.id, "sub": entA.id, "iat": now.Add(-2 * time.Hour).Unix(), "exp": now.Add(-time.Hour).Unix(), "jwks": entA.pubSet}),
		},
	}
	rExp := NewResolver([]string{entA.id}, expFetcher)
	rExp.now = func() time.Time { return now }
	if _, err := rExp.Resolve(context.Background(), entA.id); err == nil {
		t.Fatal("expected error for expired entity configuration")
	}

	// Non-self-issued config (iss != sub) must be rejected.
	badSelfFetcher := &p61MemFetcher{
		configs: map[string]string{
			entA.id: entA.sign(t, map[string]any{"iss": entA.id, "sub": "https://other.example", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jwks": entA.pubSet}),
		},
	}
	rBadSelf := NewResolver([]string{entA.id}, badSelfFetcher)
	rBadSelf.now = func() time.Time { return now }
	if _, err := rBadSelf.Resolve(context.Background(), entA.id); err == nil {
		t.Fatal("expected error when entity configuration iss != sub")
	}
}

func TestResolverMultiHintFallbackToAnchorP61(t *testing.T) {
	now := time.Unix(1780000000, 0).UTC()
	leaf := p61NewEntity(t, "https://leaf.example", "kl")
	deadSup := p61NewEntity(t, "https://dead.example", "kd")
	anchor := p61NewEntity(t, "https://ta.example", "kta")

	fetcher := &p61MemFetcher{
		configs: map[string]string{
			leaf.id: leaf.sign(t, map[string]any{
				"iss": leaf.id, "sub": leaf.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
				"jwks":            leaf.pubSet,
				"authority_hints": []string{deadSup.id, anchor.id},
			}),
			deadSup.id: deadSup.sign(t, map[string]any{
				"iss": deadSup.id, "sub": deadSup.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
				"jwks": deadSup.pubSet,
			}),
			anchor.id: anchor.sign(t, map[string]any{
				"iss": anchor.id, "sub": anchor.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
				"jwks":     anchor.pubSet,
				"metadata": map[string]any{"federation_entity": map[string]any{"federation_fetch_endpoint": "https://ta.example/fetch"}},
			}),
		},
		stmts: map[string]string{
			anchor.id + "|" + leaf.id: anchor.sign(t, map[string]any{
				"iss": anchor.id, "sub": leaf.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
				"jwks": leaf.pubSet,
			}),
		},
	}

	r := NewResolver([]string{anchor.id}, fetcher)
	r.now = func() time.Time { return now }

	chain, err := r.Resolve(context.Background(), leaf.id)
	if err != nil {
		t.Fatalf("Resolve fallback failed: %v", err)
	}
	if chain.Leaf != leaf.id || chain.TrustAnchor != anchor.id || len(chain.Statements) != 3 {
		t.Fatalf("unexpected chain: leaf=%q ta=%q len=%d", chain.Leaf, chain.TrustAnchor, len(chain.Statements))
	}

	// Direct trust-anchor resolution returns 1 statement.
	taChain, err := r.Resolve(context.Background(), anchor.id)
	if err != nil || len(taChain.Statements) != 1 || taChain.TrustAnchor != anchor.id {
		t.Fatalf("direct anchor resolve: err=%v chain=%+v", err, taChain)
	}
}

func TestSourceLifecycleAndHTTPFetcherP61(t *testing.T) {
	now := time.Unix(1780000000, 0).UTC()
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 2 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	// Empty config is a no-op.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	emptySink := &p61FedSink{}
	if err := s.Gather(context.Background(), emptySink); err != nil || len(emptySink.obs) != 0 {
		t.Fatalf("Gather empty: err=%v obs=%d", err, len(emptySink.obs))
	}

	anchor := p61NewEntity(t, "https://ta.example", "kta")
	anchorJWT := anchor.sign(t, map[string]any{
		"iss": anchor.id, "sub": anchor.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"jwks": anchor.pubSet,
	})

	s.now = func() time.Time { return now }
	s.doer = p61FedDoer{fn: func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == "https://ta.example/.well-known/openid-federation" {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/entity-statement+jwt"}},
				Body:       io.NopCloser(strings.NewReader("  " + anchorJWT + "\n")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(bytes.NewReader([]byte("not found"))),
		}, nil
	}}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"trust_anchors": "https://ta.example",
		"entities":      "https://ta.example, https://untrusted.example",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &p61FedSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("expected 2 findings, got %d", len(sink.obs))
	}
	f0, ok0 := sink.obs[0].(model.FindingReport)
	f1, ok1 := sink.obs[1].(model.FindingReport)
	if !ok0 || !ok1 || f0.Kind != "openid_federation_resolved" || f0.Severity != model.SeverityInfo ||
		f1.Kind != "openid_federation_unresolved" || f1.Severity != model.SeverityMedium {
		t.Fatalf("unexpected findings: %+v %+v", sink.obs[0], sink.obs[1])
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Verify httpFetcher trailing slash trimming & FetchStatement query parameters.
	var seenURL string
	hf := httpFetcher{doer: p61FedDoer{fn: func(req *http.Request) (*http.Response, error) {
		seenURL = req.URL.String()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("jwt-body"))}, nil
	}}}
	if body, err := hf.FetchConfig(context.Background(), "https://ta.example///"); err != nil || body != "jwt-body" || seenURL != "https://ta.example/.well-known/openid-federation" {
		t.Fatalf("FetchConfig: body=%q err=%v url=%q", body, err, seenURL)
	}
	if body, err := hf.FetchStatement(context.Background(), "https://ta.example/fetch", "https://ta.example", "https://leaf.example"); err != nil || body != "jwt-body" || !strings.Contains(seenURL, "sub=https") || !strings.Contains(seenURL, "iss=https") {
		t.Fatalf("FetchStatement: body=%q err=%v url=%q", body, err, seenURL)
	}
}
