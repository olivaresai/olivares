// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNewHTTPClientRedirectPolicyTable(t *testing.T) {
	client := NewHTTPClient()
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", client.Transport)
	}
	if tr.ResponseHeaderTimeout != 60*time.Second || tr.TLSHandshakeTimeout != 30*time.Second {
		t.Fatalf("unexpected transport timeouts: header=%v tls=%v", tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout)
	}

	mustReq := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", raw, err)
		}
		return r
	}

	cases := []struct {
		name        string
		next        *http.Request
		via         []*http.Request
		wantErrPart string
	}{
		{
			name: "https to https allowed",
			next: mustReq("https://cdn.example.test/file"),
			via:  []*http.Request{mustReq("https://releases.example.test/latest")},
		},
		{
			name: "http to http allowed",
			next: mustReq("http://127.0.0.1/file"),
			via:  []*http.Request{mustReq("http://127.0.0.1/latest")},
		},
		{
			name:        "https downgrade to http refused",
			next:        mustReq("http://downgrade.example.test/file"),
			via:         []*http.Request{mustReq("https://releases.example.test/latest")},
			wantErrPart: "refusing redirect from https to http://downgrade.example.test",
		},
		{
			name: "five redirects refused",
			next: mustReq("https://cdn.example.test/final"),
			via: []*http.Request{
				mustReq("https://r1.example.test"),
				mustReq("https://r2.example.test"),
				mustReq("https://r3.example.test"),
				mustReq("https://r4.example.test"),
				mustReq("https://r5.example.test"),
			},
			wantErrPart: "stopped after 5 redirects",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := client.CheckRedirect(tc.next, tc.via)
			if tc.wantErrPart == "" {
				if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErrPart)
			}
		})
	}
}

func TestTransientFailureAndRetryPauseTable(t *testing.T) {
	if got := (fetcher{}).retryPause(); got != transientRetryPause {
		t.Fatalf("default retryPause = %v, want %v", got, transientRetryPause)
	}
	if got := (fetcher{pause: 25 * time.Millisecond}).retryPause(); got != 25*time.Millisecond {
		t.Fatalf("custom retryPause = %v, want 25ms", got)
	}

	cases := []struct {
		name      string
		resp      *http.Response
		err       error
		wantAgain bool
		wantLabel string
	}{
		{name: "200 ok", resp: &http.Response{StatusCode: http.StatusOK}, wantAgain: false, wantLabel: "HTTP 200"},
		{name: "404 not found", resp: &http.Response{StatusCode: http.StatusNotFound}, wantAgain: false, wantLabel: "HTTP 404"},
		{name: "500 internal", resp: &http.Response{StatusCode: http.StatusInternalServerError}, wantAgain: false, wantLabel: "HTTP 500"},
		{name: "502 bad gateway", resp: &http.Response{StatusCode: http.StatusBadGateway}, wantAgain: true, wantLabel: "HTTP 502"},
		{name: "503 unavailable", resp: &http.Response{StatusCode: http.StatusServiceUnavailable}, wantAgain: true, wantLabel: "HTTP 503"},
		{name: "504 gateway timeout", resp: &http.Response{StatusCode: http.StatusGatewayTimeout}, wantAgain: true, wantLabel: "HTTP 504"},
		{name: "conn reset", err: syscall.ECONNRESET, wantAgain: true},
		{name: "conn refused", err: syscall.ECONNREFUSED, wantAgain: true},
		{name: "eof", err: io.EOF, wantAgain: true},
		{name: "unexpected eof", err: io.ErrUnexpectedEOF, wantAgain: true},
		{name: "other error", err: errors.New("certificate unknown"), wantAgain: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			label, again := transientFailure(tc.resp, tc.err)
			if again != tc.wantAgain {
				t.Fatalf("transientFailure() again = %v, want %v (label=%q)", again, tc.wantAgain, label)
			}
			if tc.wantLabel != "" && label != tc.wantLabel {
				t.Fatalf("transientFailure() label = %q, want %q", label, tc.wantLabel)
			}
		})
	}
}

func TestGithubLimitUsedUpTable(t *testing.T) {
	makeResp := func(host string, status int, rem, reset string) *http.Response {
		hdr := http.Header{}
		if rem != "" {
			hdr.Set("X-RateLimit-Remaining", rem)
		}
		if reset != "" {
			hdr.Set("X-RateLimit-Reset", reset)
		}
		var req *http.Request
		if host != "" {
			req = &http.Request{URL: &url.URL{Scheme: "https", Host: host}}
		}
		return &http.Response{StatusCode: status, Header: hdr, Request: req}
	}

	cases := []struct {
		name        string
		resp        *http.Response
		wantLimit   bool
		wantMsgPart string
	}{
		{name: "nil request", resp: makeResp("", http.StatusForbidden, "0", ""), wantLimit: false},
		{name: "non-github host", resp: makeResp("example.test", http.StatusForbidden, "0", ""), wantLimit: false},
		{name: "remaining non-zero", resp: makeResp("api.github.com", http.StatusForbidden, "5", ""), wantLimit: false},
		{name: "status 200", resp: makeResp("api.github.com", http.StatusOK, "0", ""), wantLimit: false},
		{
			name:        "403 with reset timestamp",
			resp:        makeResp("api.github.com", http.StatusForbidden, "0", "1700000000"),
			wantLimit:   true,
			wantMsgPart: "UTC",
		},
		{
			name:        "429 without reset timestamp",
			resp:        makeResp("api.github.com", http.StatusTooManyRequests, "0", ""),
			wantLimit:   true,
			wantMsgPart: "within the hour",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := githubLimitUsedUp(tc.resp)
			if !tc.wantLimit {
				if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				return
			}
			if !errors.Is(err, errGitHubLimitUsedUp) || KindOf(err) != KindTransport {
				t.Fatalf("err = %v, want transport refusal wrapping errGitHubLimitUsedUp", err)
			}
			if !strings.Contains(err.Error(), tc.wantMsgPart) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantMsgPart)
			}
		})
	}
}

func TestBaseURLAndHexHelpersTable(t *testing.T) {
	urlCases := []struct {
		name     string
		raw      string
		want     string
		wantKind string
	}{
		{name: "https trimmed", raw: "  https://releases.example.test/v1///  ", want: "https://releases.example.test/v1"},
		{name: "http valid", raw: "http://127.0.0.1:8080/", want: "http://127.0.0.1:8080"},
		{name: "ftp rejected", raw: "ftp://files.example.test/pkg", wantKind: KindUnsupportedSource},
		{name: "query rejected", raw: "https://releases.example.test/v1?a=1", wantKind: KindUnsupportedSource},
		{name: "fragment rejected", raw: "https://releases.example.test/v1#top", wantKind: KindUnsupportedSource},
		{name: "missing host rejected", raw: "https:///only-path", wantKind: KindUnsupportedSource},
	}
	for _, tc := range urlCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := baseURL(tc.raw)
			if tc.wantKind != "" {
				if KindOf(err) != tc.wantKind {
					t.Fatalf("KindOf(%v) = %q, want %q", err, KindOf(err), tc.wantKind)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("baseURL(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
			}
		})
	}

	digest := sha256Hex([]byte("hello"))
	if digest != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("sha256Hex(hello) = %q", digest)
	}
	hexCases := []struct {
		in   string
		want bool
	}{
		{in: digest, want: true},
		{in: strings.ToUpper(digest), want: false},
		{in: "abcd", want: false},
		{in: strings.Repeat("z", 64), want: false},
	}
	for _, tc := range hexCases {
		if got := isHex64(tc.in); got != tc.want {
			t.Errorf("isHex64(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFetcherOperationsTable(t *testing.T) {
	payload := []byte("verified-binary-bytes")
	payloadHash := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir":
			w.Header().Set("Location", "https://releases.example.test/v2")
			w.WriteHeader(http.StatusFound)
		case "/sized":
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(payload)
			}
		case "/head-ok":
			w.Header().Set("Content-Length", "42")
			w.WriteHeader(http.StatusOK)
		case "/small":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("0123456789"))
		case "/exact":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		case "/fail":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	f := fetcher{client: srv.Client(), pause: time.Millisecond}
	ctx := context.Background()

	t.Run("redirect returns location without following", func(t *testing.T) {
		loc, status, err := f.redirect(ctx, srv.URL+"/redir")
		if err != nil || status != http.StatusFound || loc != "https://releases.example.test/v2" {
			t.Fatalf("redirect() = (%q, %d, %v)", loc, status, err)
		}
	})

	t.Run("size reads content length or refuses missing", func(t *testing.T) {
		n, err := f.size(ctx, srv.URL+"/head-ok")
		if err != nil || n != 42 {
			t.Fatalf("size(/head-ok) = (%d, %v), want (42, nil)", n, err)
		}
		if _, err := f.size(ctx, srv.URL+"/missing"); KindOf(err) != KindManifestInvalid {
			t.Fatalf("size(/missing) kind = %q, want %q", KindOf(err), KindManifestInvalid)
		}
	})

	t.Run("small enforces limit and returns status", func(t *testing.T) {
		body, status, err := f.small(ctx, srv.URL+"/small", 10)
		if err != nil || status != http.StatusOK || string(body) != "0123456789" {
			t.Fatalf("small(10) = (%q, %d, %v)", string(body), status, err)
		}
		if _, _, err := f.small(ctx, srv.URL+"/small", 5); KindOf(err) != KindResponseTooLarge {
			t.Fatalf("small(5) kind = %q, want %q", KindOf(err), KindResponseTooLarge)
		}
		if body, status, err := f.small(ctx, srv.URL+"/missing", 10); err != nil || status != http.StatusNotFound || body != nil {
			t.Fatalf("small(/missing) = (%v, %d, %v)", body, status, err)
		}
	})

	t.Run("exact verifies status, size, and digest", func(t *testing.T) {
		var dst bytes.Buffer
		got, err := f.exact(ctx, srv.URL+"/exact", Artifact{Name: "tool", Size: int64(len(payload)), SHA256: payloadHash}, &dst)
		if err != nil {
			t.Fatalf("exact(valid): %v", err)
		}
		if got.SHA256 != payloadHash || got.Size != int64(len(payload)) || dst.String() != string(payload) {
			t.Fatalf("exact(valid) mismatch: got=%+v buf=%q", got, dst.String())
		}
		if _, err := f.exact(ctx, srv.URL+"/exact", Artifact{Name: "tool", Size: int64(len(payload) + 1), SHA256: payloadHash}, io.Discard); KindOf(err) != KindSizeMismatch {
			t.Fatalf("exact(wrong size) kind = %q, want %q", KindOf(err), KindSizeMismatch)
		}
		if _, err := f.exact(ctx, srv.URL+"/exact", Artifact{Name: "tool", Size: int64(len(payload)), SHA256: strings.Repeat("0", 64)}, io.Discard); KindOf(err) != KindDigestMismatch {
			t.Fatalf("exact(wrong digest) kind = %q, want %q", KindOf(err), KindDigestMismatch)
		}
		if _, err := f.exact(ctx, srv.URL+"/fail", Artifact{Name: "tool", Size: 1, SHA256: payloadHash}, io.Discard); KindOf(err) != KindTransport {
			t.Fatalf("exact(500) kind = %q, want %q", KindOf(err), KindTransport)
		}
	})
}
