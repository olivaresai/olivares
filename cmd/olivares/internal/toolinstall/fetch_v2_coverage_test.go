// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestOriginOfBaseTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		base     string
		want     string
		wantKind string
	}{
		{name: "valid https with path", base: "https://Downloads.Example.COM/releases/v1", want: "https://downloads.example.com"},
		{name: "valid https with port", base: "https://Mirror.Example.COM:8443/pkg", want: "https://mirror.example.com:8443"},
		{name: "http rejected", base: "http://example.com/pkg", wantKind: KindUnsupportedSource},
		{name: "empty rejected", base: "", wantKind: KindUnsupportedSource},
		{name: "missing host rejected", base: "https:///path", wantKind: KindUnsupportedSource},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := originOfBase(tc.base)
			if tc.wantKind != "" {
				if KindOf(err) != tc.wantKind {
					t.Fatalf("originOfBase(%q) err kind = %q (%v), want %q", tc.base, KindOf(err), err, tc.wantKind)
				}
				return
			}
			if err != nil {
				t.Fatalf("originOfBase(%q): %v", tc.base, err)
			}
			if got != tc.want {
				t.Fatalf("originOfBase(%q) = %q, want %q", tc.base, got, tc.want)
			}
		})
	}
}

func TestJoinURLTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		base  string
		extra string
		want  string
	}{
		{base: "https://example.com/base", extra: "file.tgz", want: "https://example.com/base/file.tgz"},
		{base: "https://example.com/base/", extra: "/file.tgz", want: "https://example.com/base/file.tgz"},
		{base: "https://example.com/base///", extra: "///nested/file.tgz", want: "https://example.com/base/nested/file.tgz"},
	}

	for _, tc := range cases {
		if got := joinURL(tc.base, tc.extra); got != tc.want {
			t.Fatalf("joinURL(%q, %q) = %q, want %q", tc.base, tc.extra, got, tc.want)
		}
	}
}

func TestStatusOrTransportTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		status       int
		kind         string
		wantKind     string
		wantContains string
	}{
		{name: "200 OK returns nil", status: http.StatusOK, kind: "version", wantKind: ""},
		{name: "404 version returns version_unknown", status: http.StatusNotFound, kind: "version", wantKind: KindVersionUnknown},
		{name: "403 version returns version_unknown", status: http.StatusForbidden, kind: "version", wantKind: KindVersionUnknown},
		{name: "404 non-version returns unsupported_source", status: http.StatusNotFound, kind: "manifest", wantKind: KindUnsupportedSource},
		{name: "403 non-version returns unsupported_source", status: http.StatusForbidden, kind: "manifest", wantKind: KindUnsupportedSource},
		{name: "502 returns transport with retry hint", status: http.StatusBadGateway, kind: "version", wantKind: KindTransport, wantContains: "try again"},
		{name: "503 returns transport with retry hint", status: http.StatusServiceUnavailable, kind: "version", wantKind: KindTransport, wantContains: "try again"},
		{name: "504 returns transport with retry hint", status: http.StatusGatewayTimeout, kind: "version", wantKind: KindTransport, wantContains: "try again"},
		{name: "500 returns plain transport", status: http.StatusInternalServerError, kind: "version", wantKind: KindTransport, wantContains: "HTTP 500"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := statusOrTransport(tc.status, "https://example.com/item", tc.kind)
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("statusOrTransport(%d) = %v, want nil", tc.status, err)
				}
				return
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Fatalf("statusOrTransport(%d, %q) kind = %q (%v), want %q", tc.status, tc.kind, got, err, tc.wantKind)
			}
			if tc.wantContains != "" && !strings.Contains(err.Error(), tc.wantContains) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantContains)
			}
		})
	}
}

func TestRequirePresentOriginTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		raw      string
		allowed  string
		wantKind string
	}{
		{name: "matching canonical https origin", raw: "https://releases.example.com/v1/tool.tar.gz", allowed: "https://releases.example.com"},
		{name: "mismatched origin refused", raw: "https://other.example.com/v1/tool.tar.gz", allowed: "https://releases.example.com", wantKind: KindInvalidRequest},
		{name: "http scheme refused", raw: "http://releases.example.com/v1/tool.tar.gz", allowed: "https://releases.example.com", wantKind: KindInvalidRequest},
		{name: "uppercase host refused", raw: "https://RELEASES.example.com/v1/tool.tar.gz", allowed: "https://releases.example.com", wantKind: KindInvalidRequest},
		{name: "query string refused", raw: "https://releases.example.com/v1/tool.tar.gz?x=1", allowed: "https://releases.example.com", wantKind: KindInvalidRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := requirePresentOrigin(tc.raw, "artifact", tc.allowed)
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("requirePresentOrigin(%q): %v", tc.raw, err)
				}
				return
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Fatalf("requirePresentOrigin(%q) kind = %q (%v), want %q", tc.raw, got, err, tc.wantKind)
			}
		})
	}
}

func TestFetcherConfineCheckRedirectTable(t *testing.T) {
	t.Parallel()

	mustReq := func(raw string) *http.Request {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		return &http.Request{URL: u}
	}

	cases := []struct {
		name     string
		policy   RedirectPolicyV2
		allowed  []string
		target   string
		viaCount int
		wantKind string
	}{
		{
			name:     "max_hops zero refuses all redirects",
			policy:   RedirectPolicyV2{MaxHops: 0, AllowedOrigins: []string{"https://cdn.example.com"}},
			target:   "https://cdn.example.com/pkg.tgz",
			viaCount: 1,
			wantKind: KindTransport,
		},
		{
			name:     "exceeding max_hops refused",
			policy:   RedirectPolicyV2{MaxHops: 1, AllowedOrigins: []string{"https://cdn.example.com"}},
			target:   "https://cdn.example.com/pkg.tgz",
			viaCount: 2,
			wantKind: KindTransport,
		},
		{
			name:     "non-https redirect refused",
			policy:   RedirectPolicyV2{MaxHops: 2, AllowedOrigins: []string{"http://cdn.example.com"}},
			target:   "http://cdn.example.com/pkg.tgz",
			viaCount: 1,
			wantKind: KindTransport,
		},
		{
			name:     "disallowed origin refused",
			policy:   RedirectPolicyV2{MaxHops: 2, AllowedOrigins: []string{"https://cdn.example.com"}},
			target:   "https://evil.example.com/pkg.tgz",
			viaCount: 1,
			wantKind: KindTransport,
		},
		{
			name:     "origin allowed by policy passes",
			policy:   RedirectPolicyV2{MaxHops: 2, AllowedOrigins: []string{"https://cdn.example.com"}},
			target:   "https://CDN.Example.COM/pkg.tgz",
			viaCount: 1,
		},
		{
			name:     "origin allowed by extra slice passes",
			policy:   RedirectPolicyV2{MaxHops: 2},
			allowed:  []string{"https://mirror.example.com"},
			target:   "https://mirror.example.com/pkg.tgz",
			viaCount: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			confined := (fetcher{}).confine(tc.policy, tc.allowed)
			if confined.client == nil || confined.client.CheckRedirect == nil {
				t.Fatal("expected confined fetcher to configure client.CheckRedirect")
			}
			via := make([]*http.Request, tc.viaCount)
			err := confined.client.CheckRedirect(mustReq(tc.target), via)
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("CheckRedirect returned %v, want nil", err)
				}
				return
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Fatalf("CheckRedirect kind = %q (%v), want %q", got, err, tc.wantKind)
			}
		})
	}
}

func TestFetcherBoundedAndExactSizeHash(t *testing.T) {
	t.Parallel()

	payload := []byte("verified-release-archive-bytes")
	payloadSHA := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write(payload)
		case "/empty":
			w.WriteHeader(http.StatusOK)
		case "/notfound":
			w.WriteHeader(http.StatusNotFound)
		case "/oversized-stream":
			w.Header().Del("Content-Length")
			_, _ = w.Write([]byte("0123456789abcdef"))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)

	f := fetcher{client: srv.Client(), pause: time.Millisecond}

	t.Run("bounded invalid limits refused", func(t *testing.T) {
		t.Parallel()
		for _, limit := range []int64{0, -1, maxReleaseArchiveBytes + 1} {
			var dst bytes.Buffer
			if _, err := f.bounded(context.Background(), srv.URL+"/ok", limit, &dst); KindOf(err) != KindInvalidRequest {
				t.Fatalf("bounded(limit=%d) kind = %q, want %q", limit, KindOf(err), KindInvalidRequest)
			}
		}
	})

	t.Run("bounded non-200 refused as transport", func(t *testing.T) {
		t.Parallel()
		var dst bytes.Buffer
		if _, err := f.bounded(context.Background(), srv.URL+"/notfound", 64, &dst); KindOf(err) != KindTransport {
			t.Fatalf("bounded(/notfound) kind = %q, want %q", KindOf(err), KindTransport)
		}
	})

	t.Run("bounded empty body refused as size_mismatch", func(t *testing.T) {
		t.Parallel()
		var dst bytes.Buffer
		if _, err := f.bounded(context.Background(), srv.URL+"/empty", 64, &dst); KindOf(err) != KindSizeMismatch {
			t.Fatalf("bounded(/empty) kind = %q, want %q", KindOf(err), KindSizeMismatch)
		}
	})

	t.Run("bounded oversized body refused as response_too_large", func(t *testing.T) {
		t.Parallel()
		var dst bytes.Buffer
		if _, err := f.bounded(context.Background(), srv.URL+"/ok", int64(len(payload)-1), &dst); KindOf(err) != KindResponseTooLarge {
			t.Fatalf("bounded(too small limit) kind = %q, want %q", KindOf(err), KindResponseTooLarge)
		}
	})

	t.Run("bounded success returns observed hash and size", func(t *testing.T) {
		t.Parallel()
		var dst bytes.Buffer
		got, err := f.bounded(context.Background(), srv.URL+"/ok", int64(len(payload)), &dst)
		if err != nil {
			t.Fatalf("bounded(/ok): %v", err)
		}
		if got.SHA256 != payloadSHA || got.Size != int64(len(payload)) || !bytes.Equal(dst.Bytes(), payload) {
			t.Fatalf("bounded(/ok) = %+v, body=%q", got, dst.String())
		}
	})

	t.Run("exactSizeHash table", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			path     string
			wantSHA  string
			wantSize int64
			limit    int64
			wantKind string
		}{
			{name: "zero wantSize rejected", path: "/ok", wantSHA: payloadSHA, wantSize: 0, limit: 64, wantKind: KindInvalidRequest},
			{name: "wantSize above limit rejected", path: "/ok", wantSHA: payloadSHA, wantSize: 65, limit: 64, wantKind: KindInvalidRequest},
			{name: "uppercase sha256 rejected", path: "/ok", wantSHA: strings.ToUpper(payloadSHA), wantSize: int64(len(payload)), limit: 64, wantKind: KindInvalidRequest},
			{name: "short sha256 rejected", path: "/ok", wantSHA: "abcd", wantSize: int64(len(payload)), limit: 64, wantKind: KindInvalidRequest},
			{name: "short delivery returns size_mismatch", path: "/ok", wantSHA: payloadSHA, wantSize: int64(len(payload) + 5), limit: 128, wantKind: KindSizeMismatch},
			{name: "wrong digest returns digest_mismatch", path: "/ok", wantSHA: strings.Repeat("0", 64), wantSize: int64(len(payload)), limit: 64, wantKind: KindDigestMismatch},
			{name: "exact match succeeds", path: "/ok", wantSHA: payloadSHA, wantSize: int64(len(payload)), limit: 64},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var dst bytes.Buffer
				got, err := f.exactSizeHash(context.Background(), srv.URL+tc.path, tc.wantSHA, tc.wantSize, tc.limit, &dst)
				if tc.wantKind != "" {
					if KindOf(err) != tc.wantKind {
						t.Fatalf("exactSizeHash kind = %q (%v), want %q", KindOf(err), err, tc.wantKind)
					}
					return
				}
				if err != nil {
					t.Fatalf("exactSizeHash: %v", err)
				}
				if got.SHA256 != payloadSHA || got.Size != int64(len(payload)) {
					t.Fatalf("exactSizeHash = %+v", got)
				}
			})
		}
	})
}
