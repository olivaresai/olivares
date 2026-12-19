// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
)

func TestCredentialPatternsCoverage(t *testing.T) {
	validBasicB64 := base64.StdEncoding.EncodeToString([]byte("operator:top-secret-pw"))
	shortBasicB64 := base64.StdEncoding.EncodeToString([]byte("operator:short"))
	noColonBasicB64 := base64.StdEncoding.EncodeToString([]byte("nocolon-secret"))

	cases := []struct {
		name        string
		header      string
		want        []string
		wantErrs    []error
		wantEmptyOK bool
	}{
		{
			name:        "empty header produces no patterns",
			header:      "",
			wantEmptyOK: true,
		},
		{
			name:   "bearer token with exact 8-byte minimum",
			header: "Bearer 12345678",
			want:   []string{"Bearer 12345678", "12345678"},
		},
		{
			name:   "bearer token trims surrounding whitespace and deduplicates",
			header: "  Bearer   secret-token-value  ",
			want:   []string{"  Bearer   secret-token-value  ", "Bearer   secret-token-value", "secret-token-value"},
		},
		{
			name:   "tab-delimited scheme extracts credential component",
			header: "Token\tabcdefgh99",
			want:   []string{"Token\tabcdefgh99", "abcdefgh99"},
		},
		{
			name:   "raw token without scheme",
			header: "opaque-secret-value",
			want:   []string{"opaque-secret-value"},
		},
		{
			name:   "basic auth expands header, encoded payload, pair, and password",
			header: "Basic " + validBasicB64,
			want: []string{
				"Basic " + validBasicB64,
				validBasicB64,
				"operator:top-secret-pw",
				"top-secret-pw",
			},
		},
		{
			name:     "bearer secret under 8 bytes is refused",
			header:   "Bearer 1234567",
			wantErrs: []error{mcpc.ErrUpstreamCredentialDisclosure, mcpc.ErrUpstreamCredentialTooShort},
		},
		{
			name:     "raw secret under 8 bytes is refused",
			header:   "short7!",
			wantErrs: []error{mcpc.ErrUpstreamCredentialDisclosure, mcpc.ErrUpstreamCredentialTooShort},
		},
		{
			name:     "basic auth password under 8 bytes is refused",
			header:   "Basic " + shortBasicB64,
			wantErrs: []error{mcpc.ErrUpstreamCredentialDisclosure, mcpc.ErrUpstreamCredentialTooShort},
		},
		{
			name:     "basic auth with malformed base64 is refused",
			header:   "Basic !!!not-base64!!!",
			wantErrs: []error{mcpc.ErrUpstreamCredentialDisclosure, mcpc.ErrUpstreamCredentialInvalid},
		},
		{
			name:     "case-insensitive basic auth missing colon separator is refused",
			header:   "basic " + noColonBasicB64,
			wantErrs: []error{mcpc.ErrUpstreamCredentialDisclosure, mcpc.ErrUpstreamCredentialInvalid},
		},
		{
			name:     "bare Basic keyword with no payload is refused",
			header:   "Basic",
			wantErrs: []error{mcpc.ErrUpstreamCredentialDisclosure, mcpc.ErrUpstreamCredentialInvalid},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CredentialPatterns(tc.header)
			if len(tc.wantErrs) > 0 {
				if err == nil {
					t.Fatalf("CredentialPatterns(%q) error = nil, want %v", tc.header, tc.wantErrs)
				}
				for _, target := range tc.wantErrs {
					if !errors.Is(err, target) {
						t.Errorf("error %v does not wrap %v", err, target)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("CredentialPatterns(%q) unexpected error: %v", tc.header, err)
			}
			if tc.wantEmptyOK {
				if len(got) != 0 {
					t.Fatalf("CredentialPatterns(%q) = %v, want empty", tc.header, got)
				}
				return
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("CredentialPatterns(%q) = %#v, want %#v", tc.header, got, tc.want)
			}
		})
	}
}

func TestMCPCredentialMatcherKMP(t *testing.T) {
	cases := []struct {
		name      string
		pattern   string
		input     string
		wantCount int
	}{
		{
			name:      "no match",
			pattern:   "ababacab",
			input:     "ababadababaa",
			wantCount: 0,
		},
		{
			name:      "exact match",
			pattern:   "secret-123",
			input:     "secret-123",
			wantCount: 1,
		},
		{
			name:      "overlapping prefix fallback matches",
			pattern:   "ababab",
			input:     "abababab",
			wantCount: 2,
		},
		{
			name:      "partial prefix restart before match",
			pattern:   "aabaaac",
			input:     "aabaabaaac",
			wantCount: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMCPCredentialMatcher(tc.pattern)
			matches := 0
			for i := 0; i < len(tc.input); i++ {
				if m.push(tc.input[i]) {
					matches++
				}
			}
			if matches != tc.wantCount {
				t.Errorf("matches = %d, want %d", matches, tc.wantCount)
			}
		})
	}
}

type credGuardTestReadCloser struct {
	chunks [][]byte
	idx    int
	err    error
	closed bool
}

func (r *credGuardTestReadCloser) Read(p []byte) (int, error) {
	if r.idx < len(r.chunks) {
		n := copy(p, r.chunks[r.idx])
		if n < len(r.chunks[r.idx]) {
			r.chunks[r.idx] = r.chunks[r.idx][n:]
		} else {
			r.idx++
		}
		return n, nil
	}
	if r.err != nil {
		return 0, r.err
	}
	return 0, io.EOF
}

func (r *credGuardTestReadCloser) Close() error {
	r.closed = true
	return nil
}

func TestNewCredentialResponseReaderCoverage(t *testing.T) {
	const secret = "tok-guard-98765"
	patterns, err := CredentialPatterns("Bearer " + secret)
	if err != nil {
		t.Fatalf("CredentialPatterns: %v", err)
	}

	cases := []struct {
		name      string
		chunks    [][]byte
		readErr   error
		bufSize   int
		wantBody  string
		wantDiscl bool
	}{
		{
			name:     "clean JSON response passes through unchanged",
			chunks:   [][]byte{[]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`)},
			bufSize:  16,
			wantBody: `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`,
		},
		{
			name:      "literal credential match fails closed",
			chunks:    [][]byte{[]byte(`{"error":"echoed ` + secret + `"}`)},
			bufSize:   64,
			wantDiscl: true,
		},
		{
			name:      "credential split across 1-byte reads is caught",
			chunks:    [][]byte{[]byte("prefix " + secret + " suffix")},
			bufSize:   1,
			wantDiscl: true,
		},
		{
			name:      "unicode-escaped credential inside JSON string is caught",
			chunks:    [][]byte{[]byte(`{"data":"\u0074ok-guard-98765"}`)},
			bufSize:   8,
			wantDiscl: true,
		},
		{
			name:      "unicode-escaped credential inside JSON object key is caught",
			chunks:    [][]byte{[]byte(`{"\u0074ok-guard-98765":true}`)},
			bufSize:   12,
			wantDiscl: true,
		},
		{
			name:      "escaped backslash before closing quote still decodes JSON string",
			chunks:    [][]byte{[]byte(`{"msg":"path\\ \u0074ok-guard-98765"}`)},
			bufSize:   10,
			wantDiscl: true,
		},
		{
			name: "SSE newline resets unbalanced quote in comment before JSON data line",
			chunks: [][]byte{
				[]byte(": comment with stray \" quote\n"),
				[]byte("data: {\"msg\":\"\\u0074ok-guard-98765\"}\n\n"),
			},
			bufSize:   16,
			wantDiscl: true,
		},
		{
			name:      "read error containing credential is replaced with disclosure error",
			chunks:    [][]byte{[]byte(`{"partial":`)},
			readErr:   fmt.Errorf("upstream failed for %s", secret),
			bufSize:   32,
			wantDiscl: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &credGuardTestReadCloser{chunks: tc.chunks, err: tc.readErr}
			guarded := NewCredentialResponseReader(src, patterns)

			var out bytes.Buffer
			buf := make([]byte, tc.bufSize)
			var finalErr error
			for {
				n, rerr := guarded.Read(buf)
				if n > 0 {
					out.Write(buf[:n])
				}
				if rerr != nil {
					if rerr != io.EOF {
						finalErr = rerr
					}
					break
				}
			}

			if tc.wantDiscl {
				if !errors.Is(finalErr, mcpc.ErrUpstreamCredentialDisclosure) {
					t.Fatalf("Read() error = %v, want ErrUpstreamCredentialDisclosure", finalErr)
				}
				// Refusal must stick on subsequent reads and return zero bytes.
				if n, rerr := guarded.Read(buf); n != 0 || !errors.Is(rerr, mcpc.ErrUpstreamCredentialDisclosure) {
					t.Errorf("subsequent Read() = (%d, %v), want (0, ErrUpstreamCredentialDisclosure)", n, rerr)
				}
			} else {
				if finalErr != nil {
					t.Fatalf("Read() unexpected error: %v", finalErr)
				}
				if out.String() != tc.wantBody {
					t.Errorf("body = %q, want %q", out.String(), tc.wantBody)
				}
			}

			if err := guarded.Close(); err != nil {
				t.Errorf("Close() error: %v", err)
			}
			if !src.closed {
				t.Errorf("underlying body was not closed")
			}
		})
	}
}

type credGuardRoundTripFunc func(*http.Request) (*http.Response, error)

func (f credGuardRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCredentialTransportAndForwardRequest(t *testing.T) {
	t.Run("URL userinfo materializes Basic header and blocks echoed password", func(t *testing.T) {
		var seenAuth string
		transport := CredentialTransport{
			Inner: credGuardRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				seenAuth = req.Header.Get("Authorization")
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"echo":"url-secret-pass"}`)),
				}, nil
			}),
		}

		req, err := http.NewRequest(http.MethodPost, "https://mcp.example.com/rpc", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.URL.User = url.UserPassword("svc", "url-secret-pass")

		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		defer resp.Body.Close()

		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("svc:url-secret-pass"))
		if seenAuth != wantAuth {
			t.Errorf("Authorization sent = %q, want %q", seenAuth, wantAuth)
		}
		if _, err := io.ReadAll(resp.Body); !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
			t.Errorf("ReadAll(resp.Body) error = %v, want ErrUpstreamCredentialDisclosure", err)
		}
	})

	t.Run("too-short credential is refused before upstream transport runs", func(t *testing.T) {
		called := false
		client := &http.Client{
			Transport: credGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
				called = true
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			}),
		}
		req, err := http.NewRequest(http.MethodPost, "https://mcp.example.com/rpc", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer tiny")

		resp, err := doMCPForwardRequest(client, req)
		if resp != nil {
			t.Errorf("resp = %v, want nil", resp)
		}
		if called {
			t.Errorf("upstream transport was called despite short credential")
		}
		if !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) || !errors.Is(err, mcpc.ErrUpstreamCredentialTooShort) {
			t.Errorf("err = %v, want ErrUpstreamCredentialDisclosure + ErrUpstreamCredentialTooShort", err)
		}
	})

	t.Run("transport error echoing credential is replaced with disclosure error", func(t *testing.T) {
		const secret = "bearer-secret-4242"
		transport := CredentialTransport{
			Inner: credGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("dial failed with header %s", secret)
			}),
		}
		req, err := http.NewRequest(http.MethodPost, "https://mcp.example.com/rpc", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+secret)

		_, err = transport.RoundTrip(req)
		if !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
			t.Errorf("err = %v, want ErrUpstreamCredentialDisclosure", err)
		}
	})

	t.Run("clean transport error without credential is preserved", func(t *testing.T) {
		wantErr := errors.New("connection refused")
		transport := CredentialTransport{
			Inner: credGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, wantErr
			}),
		}
		req, err := http.NewRequest(http.MethodPost, "https://mcp.example.com/rpc", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer safe-secret-value")

		_, err = transport.RoundTrip(req)
		if !errors.Is(err, wantErr) {
			t.Errorf("err = %v, want %v", err, wantErr)
		}
	})

	t.Run("request without Authorization leaves response body unwrapped", func(t *testing.T) {
		origBody := &credGuardTestReadCloser{chunks: [][]byte{[]byte(`{"ok":true}`)}}
		transport := CredentialTransport{
			Inner: credGuardRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: origBody}, nil
			}),
		}
		req, err := http.NewRequest(http.MethodGet, "https://mcp.example.com/health", nil)
		if err != nil {
			t.Fatal(err)
		}

		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		if resp.Body != origBody {
			t.Errorf("resp.Body was wrapped even though no Authorization header was present")
		}
	})
}
