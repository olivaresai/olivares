// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openidfed

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p33Entity struct {
	id      string
	signJWK jose.JSONWebKey
	pubSet  jose.JSONWebKeySet
}

func p33NewEntity(t *testing.T, id, kid string) p33Entity {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa genkey: %v", err)
	}
	return p33Entity{
		id:      id,
		signJWK: jose.JSONWebKey{Key: priv, KeyID: kid, Algorithm: "ES256", Use: "sig"},
		pubSet:  jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &priv.PublicKey, KeyID: kid, Algorithm: "ES256", Use: "sig"}}},
	}
}

func (e p33Entity) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	opts := (&jose.SignerOptions{}).WithType("entity-statement+jwt")
	if e.signJWK.KeyID != "" {
		opts = opts.WithHeader("kid", e.signJWK.KeyID)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: e.signJWK}, opts)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	payload, _ := json.Marshal(claims)
	obj, err := signer.Sign(payload)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	compact, _ := obj.CompactSerialize()
	return compact
}

type p33Fetcher struct {
	configs    map[string]string
	statements map[string]string
}

func (f p33Fetcher) FetchConfig(_ context.Context, entityID string) (string, error) {
	if s, ok := f.configs[entityID]; ok {
		return s, nil
	}
	return "", errors.New("not found")
}

func (f p33Fetcher) FetchStatement(_ context.Context, fetchEndpoint, iss, sub string) (string, error) {
	if s, ok := f.statements[fetchEndpoint+"|"+iss+"|"+sub]; ok {
		return s, nil
	}
	return "", errors.New("statement not found")
}

type p33Sink struct {
	obs     []model.Observation
	failErr error
}

func (s *p33Sink) Emit(_ context.Context, o model.Observation) error {
	if s.failErr != nil {
		return s.failErr
	}
	s.obs = append(s.obs, o)
	return nil
}

type p33FailDoer struct{}

func (p33FailDoer) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("network disabled")
}

func TestResolverEdgeCasesP33(t *testing.T) {
	// No trust anchors configured.
	rEmpty := NewResolver([]string{"  "}, p33Fetcher{})
	if _, err := rEmpty.Resolve(context.Background(), "https://a.example"); err == nil {
		t.Fatal("expected error with no trust anchors")
	}
	if rEmpty.clock().IsZero() {
		t.Fatal("default resolver clock returned zero")
	}

	// Cycle detection: a -> b -> a, with trust anchor c.
	a := p33NewEntity(t, "https://a.example", "ka")
	b := p33NewEntity(t, "https://b.example", "kb")
	fCycle := p33Fetcher{
		configs: map[string]string{
			a.id: a.sign(t, map[string]any{"iss": a.id, "sub": a.id, "iat": 100, "exp": 9999999999, "jwks": a.pubSet, "authority_hints": []string{b.id}}),
			b.id: b.sign(t, map[string]any{"iss": b.id, "sub": b.id, "iat": 100, "exp": 9999999999, "jwks": b.pubSet, "authority_hints": []string{a.id}}),
		},
	}
	rCycle := NewResolver([]string{"https://ta.example"}, fCycle)
	rCycle.now = func() time.Time { return time.Unix(200, 0).UTC() }
	if _, err := rCycle.Resolve(context.Background(), a.id); err == nil {
		t.Fatal("expected error for cyclic trust chain")
	}

	// Max depth exceeded.
	rDepth := NewResolver([]string{"https://ta.example"}, fCycle)
	rDepth.maxDepth = 0
	rDepth.now = func() time.Time { return time.Unix(200, 0).UTC() }
	if _, err := rDepth.Resolve(context.Background(), a.id); err == nil {
		t.Fatal("expected error when maxDepth=0")
	}

	// Expired statement rejected.
	ta := p33NewEntity(t, "https://ta.example", "kta")
	fExp := p33Fetcher{
		configs: map[string]string{
			ta.id: ta.sign(t, map[string]any{"iss": ta.id, "sub": ta.id, "iat": 100, "exp": 150, "jwks": ta.pubSet}),
		},
	}
	rExp := NewResolver([]string{ta.id}, fExp)
	rExp.now = func() time.Time { return time.Unix(200, 0).UTC() }
	if _, err := rExp.Resolve(context.Background(), ta.id); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected expired error, got %v", err)
	}

	// Superior with missing fetch endpoint and subordinate with mismatched sub are skipped.
	taNoEP := p33NewEntity(t, "https://ta-noep.example", "kt1")
	taBadSub := p33NewEntity(t, "https://ta-badsub.example", "kt2")
	leaf := p33NewEntity(t, "https://leaf2.example", "kl2")
	fSkip := p33Fetcher{
		configs: map[string]string{
			leaf.id:     leaf.sign(t, map[string]any{"iss": leaf.id, "sub": leaf.id, "iat": 100, "exp": 9999999999, "jwks": leaf.pubSet, "authority_hints": []string{taNoEP.id, taBadSub.id}}),
			taNoEP.id:   taNoEP.sign(t, map[string]any{"iss": taNoEP.id, "sub": taNoEP.id, "iat": 100, "exp": 9999999999, "jwks": taNoEP.pubSet}),
			taBadSub.id: taBadSub.sign(t, map[string]any{"iss": taBadSub.id, "sub": taBadSub.id, "iat": 100, "exp": 9999999999, "jwks": taBadSub.pubSet, "metadata": map[string]any{"federation_entity": map[string]any{"federation_fetch_endpoint": "https://ta-badsub.example/fetch"}}}),
		},
		statements: map[string]string{
			"https://ta-badsub.example/fetch|" + taBadSub.id + "|" + leaf.id: taBadSub.sign(t, map[string]any{
				"iss": taBadSub.id, "sub": "https://wrong.example", "iat": 100, "exp": 9999999999, "jwks": leaf.pubSet,
			}),
		},
	}
	rSkip := NewResolver([]string{taNoEP.id, taBadSub.id}, fSkip)
	rSkip.now = func() time.Time { return time.Unix(200, 0).UTC() }
	if _, err := rSkip.Resolve(context.Background(), leaf.id); err == nil {
		t.Fatal("expected resolution failure when superiors have missing endpoint or wrong sub")
	}
}

func TestPeekStatementLookupKeyAndFetchEndpointP33(t *testing.T) {
	if _, err := peekStatement("not-a-jws"); err == nil {
		t.Fatal("expected error for non-compact JWS")
	}
	if _, err := peekStatement("a.!!!.c"); err == nil {
		t.Fatal("expected error for invalid base64 payload")
	}
	badJSON := base64.RawURLEncoding.EncodeToString([]byte("{bad"))
	if _, err := peekStatement("a." + badJSON + ".c"); err == nil {
		t.Fatal("expected error for invalid JSON payload")
	}

	if lookupKey(nil, "k1") != nil {
		t.Fatal("nil keyset should return nil")
	}
	oneKey := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{KeyID: "k1"}}}
	if lookupKey(oneKey, "") == nil {
		t.Fatal("empty kid with single key should return sole key")
	}
	if lookupKey(oneKey, "missing") != nil {
		t.Fatal("unknown kid should return nil")
	}
	twoKeys := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{KeyID: "k1"}, {KeyID: "k2"}}}
	if lookupKey(twoKeys, "") != nil {
		t.Fatal("empty kid with multiple keys should return nil")
	}
	if got := lookupKey(twoKeys, "k2"); got == nil || got.KeyID != "k2" {
		t.Fatalf("lookupKey(k2) = %+v", got)
	}

	if got := (entityStatement{}).fetchEndpoint(); got != "" {
		t.Fatalf("empty metadata fetchEndpoint = %q", got)
	}
	if got := (entityStatement{Metadata: json.RawMessage("{bad")}).fetchEndpoint(); got != "" {
		t.Fatalf("bad metadata fetchEndpoint = %q", got)
	}
	if got := (entityStatement{Metadata: json.RawMessage(`{"federation_entity":{"federation_fetch_endpoint":" https://ta.example/fetch "}}`)}).fetchEndpoint(); got != "https://ta.example/fetch" {
		t.Fatalf("valid metadata fetchEndpoint = %q", got)
	}
}

func TestMapAssuranceHighestLevelsAndHasAnyP33(t *testing.T) {
	empty := MapAssurance([]string{"", "   "})
	if empty.HasAny() || empty.RawAssurance != nil {
		t.Fatalf("empty assurance = %+v", empty)
	}

	a := MapAssurance([]string{"ial1", "IAL-3", "ial_2", "aal 1", "AAL2", "fal-2", "FAL1"})
	if !a.HasAny() {
		t.Fatal("expected HasAny() true")
	}
	if a.IAL != "IAL3" || a.AAL != "AAL2" || a.FAL != "FAL2" {
		t.Fatalf("highest levels = %+v, want IAL3/AAL2/FAL2", a)
	}
	if a.RawAssurance != nil {
		t.Fatalf("expected nil RawAssurance when all inputs matched, got %v", a.RawAssurance)
	}
}

func TestSourceDescriptorOfflineUnresolvedAndSinkErrorP33(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if s.clock().IsZero() {
		t.Fatal("default source clock returned zero")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Empty entities/trust_anchors is a no-op.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	sink := &p33Sink{}
	if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("Gather empty = (%d obs, %v)", len(sink.obs), err)
	}

	// Unresolved entity emits Medium finding.
	s.doer = p33FailDoer{}
	s.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"entities":      "https://leaf.example, \t\n https://leaf2.example",
		"trust_anchors": "https://ta.example",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather unresolved: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("expected 2 unresolved findings, got %d", len(sink.obs))
	}
	fr, ok := sink.obs[0].(model.FindingReport)
	if !ok || fr.Kind != "openid_federation_unresolved" || fr.Severity != model.SeverityMedium {
		t.Fatalf("unexpected finding: %+v", sink.obs[0])
	}

	// Sink error propagation.
	wantErr := errors.New("emit failed")
	failSink := &p33Sink{failErr: wantErr}
	if err := s.Gather(context.Background(), failSink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}
}
