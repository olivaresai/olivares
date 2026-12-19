// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package teams

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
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

type doerFuncP43 func(*http.Request) (*http.Response, error)

func (f doerFuncP43) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponseP43(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestAtLeastVersionP43(t *testing.T) {
	cases := []struct {
		v     string
		major int
		minor int
		want  bool
	}{
		{v: "1.4", major: 1, minor: 4, want: true},
		{v: "1.10", major: 1, minor: 4, want: true},
		{v: "2.0", major: 1, minor: 4, want: true},
		{v: "2", major: 1, minor: 4, want: true},
		{v: "1.3", major: 1, minor: 4, want: false},
		{v: "1", major: 1, minor: 4, want: false},
		{v: "0.9", major: 1, minor: 4, want: false},
		{v: "", major: 1, minor: 4, want: false},
		{v: "1.x", major: 1, minor: 4, want: false},
		{v: "bad", major: 1, minor: 4, want: false},
	}
	for _, tc := range cases {
		if got := atLeastVersion(tc.v, tc.major, tc.minor); got != tc.want {
			t.Errorf("atLeastVersion(%q, %d, %d) = %v, want %v", tc.v, tc.major, tc.minor, got, tc.want)
		}
	}
}

func TestCardContainerP43(t *testing.T) {
	n := sdk.Notification{
		Title:    "Policy alert",
		Body:     "Approval required",
		Severity: model.SeverityHigh,
		Tenant:   "acme",
		Fields: map[string]string{
			"z_field":       "last",
			"a_field":       "first",
			fieldApproveURL: "https://example.test/approve",
			fieldDenyURL:    "https://example.test/deny",
			fieldURL:        "https://example.test/open",
		},
	}
	c := cardContainer(n)
	if c["type"] != "Container" {
		t.Fatalf("type = %v, want Container", c["type"])
	}
	if c["style"] != "attention" {
		t.Fatalf("style = %v, want attention", c["style"])
	}
	if bleed, ok := c["bleed"].(bool); !ok || !bleed {
		t.Fatalf("bleed = %v, want true", c["bleed"])
	}
	items, ok := c["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("items len = %d, want 3", len(items))
	}
	factBlock, ok := items[2].(map[string]any)
	if !ok || factBlock["type"] != "FactSet" {
		t.Fatalf("third item = %#v, want FactSet", items[2])
	}
	facts, ok := factBlock["facts"].([]map[string]string)
	if !ok || len(facts) != 4 {
		t.Fatalf("facts = %#v, want 4 entries (a_field, z_field, severity, tenant)", factBlock["facts"])
	}
	if facts[0]["title"] != "a_field" || facts[1]["title"] != "z_field" {
		t.Fatalf("facts not sorted: %#v", facts)
	}

	empty := cardContainer(sdk.Notification{})
	emptyItems, ok := empty["items"].([]any)
	if !ok || len(emptyItems) != 0 {
		t.Fatalf("empty notification items = %#v, want empty slice", empty["items"])
	}
}

func TestVerifierFetchJSONP43(t *testing.T) {
	var gotAccept string
	v, err := NewVerifier(VerifierConfig{
		AppID: "app-p43",
		Doer: doerFuncP43(func(req *http.Request) (*http.Response, error) {
			gotAccept = req.Header.Get("Accept")
			switch req.URL.Path {
			case "/ok":
				return jsonResponseP43(http.StatusOK, `{"issuer":"https://api.botframework.com","jwks_uri":"https://keys.example.test/jwks"}`), nil
			case "/bad-status":
				return jsonResponseP43(http.StatusBadGateway, `error`), nil
			case "/bad-json":
				return jsonResponseP43(http.StatusOK, `{not-json`), nil
			default:
				return nil, errors.New("dial failed")
			}
		}),
	})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	var out struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := v.fetchJSON(context.Background(), "https://meta.example.test/ok", &out); err != nil {
		t.Fatalf("fetchJSON ok: %v", err)
	}
	if gotAccept != "application/json" {
		t.Errorf("Accept header = %q, want application/json", gotAccept)
	}
	if out.JWKSURI != "https://keys.example.test/jwks" {
		t.Errorf("JWKSURI = %q", out.JWKSURI)
	}

	if err := v.fetchJSON(context.Background(), "https://meta.example.test/bad-status", &out); err == nil || !strings.Contains(err.Error(), "status 502") {
		t.Errorf("bad-status err = %v, want status 502", err)
	}
	if err := v.fetchJSON(context.Background(), "https://meta.example.test/bad-json", &out); err == nil {
		t.Errorf("bad-json expected decode error, got nil")
	}
	if err := v.fetchJSON(context.Background(), "https://meta.example.test/net-err", &out); err == nil || !strings.Contains(err.Error(), "dial failed") {
		t.Errorf("net-err = %v, want dial failed", err)
	}
}

func TestVerifierRefreshAndResolveKeyP43(t *testing.T) {
	t.Run("refresh rejects missing jwks_uri", func(t *testing.T) {
		v, err := NewVerifier(VerifierConfig{
			AppID:       "app-p43",
			MetadataURL: "https://meta.example.test/openid",
			Doer: doerFuncP43(func(*http.Request) (*http.Response, error) {
				return jsonResponseP43(http.StatusOK, `{"issuer":"https://api.botframework.com"}`), nil
			}),
		})
		if err != nil {
			t.Fatalf("NewVerifier: %v", err)
		}
		if err := v.refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "no jwks_uri") {
			t.Fatalf("refresh err = %v, want no jwks_uri", err)
		}
	})

	t.Run("refresh rejects insecure jwks_uri", func(t *testing.T) {
		v, err := NewVerifier(VerifierConfig{
			AppID:       "app-p43",
			MetadataURL: "https://meta.example.test/openid",
			Doer: doerFuncP43(func(*http.Request) (*http.Response, error) {
				return jsonResponseP43(http.StatusOK, `{"jwks_uri":"http://remote.example.test/jwks"}`), nil
			}),
		})
		if err != nil {
			t.Fatalf("NewVerifier: %v", err)
		}
		if err := v.refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "must use https") {
			t.Fatalf("refresh err = %v, want must use https", err)
		}
	})

	t.Run("refresh rejects empty jwks", func(t *testing.T) {
		v, err := NewVerifier(VerifierConfig{
			AppID:       "app-p43",
			MetadataURL: "https://meta.example.test/openid",
			Doer: doerFuncP43(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/openid") {
					return jsonResponseP43(http.StatusOK, `{"jwks_uri":"https://keys.example.test/jwks"}`), nil
				}
				return jsonResponseP43(http.StatusOK, `{"keys":[]}`), nil
			}),
		})
		if err != nil {
			t.Fatalf("NewVerifier: %v", err)
		}
		if err := v.refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "JWKS is empty") {
			t.Fatalf("refresh err = %v, want JWKS is empty", err)
		}
	})

	t.Run("resolveKey cache hit, rate limit, and stale fallback", func(t *testing.T) {
		priv, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatalf("rsa.GenerateKey: %v", err)
		}
		k1 := jose.JSONWebKey{Key: &priv.PublicKey, KeyID: "kid-1", Algorithm: string(jose.RS256)}
		k2 := jose.JSONWebKey{Key: &priv.PublicKey, KeyID: "kid-2", Algorithm: string(jose.RS256)}

		calls := 0
		v, err := NewVerifier(VerifierConfig{
			AppID:       "app-p43",
			MetadataURL: "https://meta.example.test/openid",
			Doer: doerFuncP43(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("upstream unavailable")
			}),
		})
		if err != nil {
			t.Fatalf("NewVerifier: %v", err)
		}
		now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
		v.keys = &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{k1, k2}}
		v.fetchedAt = now
		v.lastAttempt = now

		got, err := v.resolveKey(context.Background(), "kid-1", now.Add(time.Minute))
		if err != nil || got.KeyID != "kid-1" {
			t.Fatalf("cache hit: got (%v, %v), want kid-1", got, err)
		}
		if calls != 0 {
			t.Fatalf("cache hit triggered %d fetches, want 0", calls)
		}

		// Unknown kid within jwksMinRefresh is rate-limited without hitting network.
		if _, err := v.resolveKey(context.Background(), "unknown-kid", now.Add(10*time.Second)); err == nil || !strings.Contains(err.Error(), "rate-limited") {
			t.Fatalf("rate-limited err = %v, want rate-limited", err)
		}
		if calls != 0 {
			t.Fatalf("rate-limited call triggered %d fetches, want 0", calls)
		}

		// Stale cache (>24h) attempts refresh, fails, and falls back to cached key.
		got, err = v.resolveKey(context.Background(), "kid-2", now.Add(jwksRefreshInterval+time.Minute))
		if err != nil || got.KeyID != "kid-2" {
			t.Fatalf("stale fallback: got (%v, %v), want kid-2", got, err)
		}
		if calls != 1 {
			t.Fatalf("stale fallback triggered %d fetches, want 1", calls)
		}
	})
}
