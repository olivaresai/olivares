// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDPoPHTUAndThumbprintHelpersP55(t *testing.T) {
	cases := []struct {
		name     string
		resource string
		reqPath  string
		want     string
	}{
		{
			name:     "normalizes scheme and host",
			resource: "HTTPS://API.Example.COM/ignored",
			reqPath:  "/mcp/v1",
			want:     "https://api.example.com/mcp/v1",
		},
		{
			name:     "empty path defaults to root",
			resource: "https://mcp.example.com",
			reqPath:  "",
			want:     "https://mcp.example.com/",
		},
		{
			name:     "relative path gets leading slash",
			resource: "https://mcp.example.com",
			reqPath:  "tools/list",
			want:     "https://mcp.example.com/tools/list",
		},
		{
			name:     "invalid or schemeless resource falls back to request path",
			resource: "not-a-url",
			reqPath:  "/fallback",
			want:     "/fallback",
		},
	}
	for _, tc := range cases {
		if got := dpopHTU(tc.resource, tc.reqPath); got != tc.want {
			t.Errorf("%s: dpopHTU(%q, %q) = %q, want %q", tc.name, tc.resource, tc.reqPath, got, tc.want)
		}
	}

	h1 := accessTokenHash("tok-alpha")
	h2 := accessTokenHash("tok-beta")
	if h1 == "" || h1 == h2 || strings.Contains(h1, "=") {
		t.Fatalf("unexpected accessTokenHash outputs: %q vs %q", h1, h2)
	}

	if _, ok := mtlsCertificateThumbprint(nil); ok {
		t.Fatal("expected false for nil request")
	}
	if _, ok := mtlsCertificateThumbprint(&http.Request{}); ok {
		t.Fatal("expected false for nil TLS state")
	}
	if _, ok := mtlsCertificateThumbprint(&http.Request{TLS: &tls.ConnectionState{}}); ok {
		t.Fatal("expected false for empty peer certificates")
	}
	certReq := &http.Request{
		TLS: &tls.ConnectionState{
			PeerCertificates: []*x509.Certificate{{Raw: []byte("synthetic-der-cert-bytes")}},
		},
	}
	thumb, ok := mtlsCertificateThumbprint(certReq)
	if !ok || thumb == "" || strings.Contains(thumb, "=") {
		t.Fatalf("mtlsCertificateThumbprint() = (%q, %v), want non-empty unpadded base64url", thumb, ok)
	}

	if !secureEqualString("abc", "abc") {
		t.Fatal("expected equal strings to match")
	}
	if secureEqualString("abc", "abcd") {
		t.Fatal("expected different lengths to fail")
	}
	if secureEqualString("abc", "abd") {
		t.Fatal("expected mismatched strings to fail")
	}
}

func TestDPoPReplayCacheClaimAndEvictP55(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	var nilCache *dpopReplayCache
	if nilCache.claim("jti-nil", now, now) {
		t.Fatal("expected nil replay cache to reject claim")
	}

	def := newDPoPReplayCache(0)
	if def.maxSize != dpopReplayMaxJTI {
		t.Fatalf("default maxSize = %d, want %d", def.maxSize, dpopReplayMaxJTI)
	}

	cache := newDPoPReplayCache(2)
	// Expired iat (older than dpopIATWindow) must be rejected.
	if cache.claim("jti-old", now.Add(-dpopIATWindow-time.Second), now) {
		t.Fatal("expected expired iat to be rejected")
	}
	if !cache.claim("jti-1", now, now) {
		t.Fatal("expected first claim to succeed")
	}
	// Replay of the same JTI must be rejected.
	if cache.claim("jti-1", now, now) {
		t.Fatal("expected duplicate JTI to be rejected")
	}
	if !cache.claim("jti-2", now, now) {
		t.Fatal("expected second distinct claim to succeed")
	}
	// Cache is now at capacity (2).
	if cache.claim("jti-3", now, now) {
		t.Fatal("expected third claim at capacity to be rejected")
	}

	// Advancing past the window evicts expired entries and frees capacity.
	later := now.Add(dpopIATWindow + time.Second)
	if !cache.claim("jti-3", later, later) {
		t.Fatal("expected claim to succeed after expired entries evicted")
	}
}

func TestDPoPNonceManagerBucketsAndValidationP55(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	var nilMgr *dpopNonceManager
	if nilMgr.fresh(now) != "" || nilMgr.nonceAt(now) != "" || nilMgr.valid("any", now) {
		t.Fatal("expected nil dpopNonceManager to return empty/false")
	}

	mgr, err := newDPoPNonceManager()
	if err != nil {
		t.Fatalf("newDPoPNonceManager() error = %v", err)
	}

	cur := mgr.fresh(now)
	if cur == "" || cur != mgr.nonceAt(now) {
		t.Fatalf("fresh/nonceAt mismatch: %q vs %q", cur, mgr.nonceAt(now))
	}
	if !mgr.valid(cur, now) {
		t.Fatal("expected current bucket nonce to be valid")
	}
	// Previous bucket remains valid for one window.
	prev := mgr.nonceAt(now.Add(-dpopNonceBucket))
	if !mgr.valid(prev, now) {
		t.Fatal("expected previous bucket nonce to be valid")
	}
	// Two buckets old must be rejected.
	stale := mgr.nonceAt(now.Add(-2 * dpopNonceBucket))
	if mgr.valid(stale, now) {
		t.Fatal("expected two-buckets-old nonce to be rejected")
	}
	if mgr.valid("", now) || mgr.valid("   ", now) {
		t.Fatal("expected empty/whitespace nonce to be rejected")
	}
}

func TestMCPAllowedAlgNamesAndListP55(t *testing.T) {
	names := mcpAllowedAlgNames()
	if len(names) != len(mcpAllowedAlgs) {
		t.Fatalf("len(mcpAllowedAlgNames()) = %d, want %d", len(names), len(mcpAllowedAlgs))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Fatalf("mcpAllowedAlgNames() not sorted: %v", names)
		}
	}
	for _, forbidden := range []string{"HS256", "HS384", "HS512", "none"} {
		for _, got := range names {
			if got == forbidden {
				t.Fatalf("forbidden algorithm %q present in mcpAllowedAlgNames()", forbidden)
			}
		}
	}
	if got, want := mcpAllowedAlgList(), strings.Join(names, " "); got != want {
		t.Fatalf("mcpAllowedAlgList() = %q, want %q", got, want)
	}
}
