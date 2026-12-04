// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The swap must never hand the key back to the session (review of). The session
// sends its token; whatever the bound endpoint answers, the answer carries no key.

// keyRig is a bound endpoint and a second destination of the same session behind one
// proxy that holds the key.
type keyRig struct {
	p                  *proxy
	provider, registry *httptest.Server
	seen               *refusals
	client             *http.Client
}

func newKeyRig(t *testing.T, scheme string, provider, registry http.Handler) *keyRig {
	t.Helper()
	r := &keyRig{seen: &refusals{}}
	if scheme == "https" {
		r.provider, r.registry = httptest.NewTLSServer(provider), httptest.NewTLSServer(registry)
	} else {
		r.provider, r.registry = httptest.NewServer(provider), httptest.NewServer(registry)
	}
	t.Cleanup(r.provider.Close)
	t.Cleanup(r.registry.Close)
	policy := swapPolicy([]string{r.provider.URL, r.registry.URL}, r.seen)
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(context.Background(), ds, withCredential(policy))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	if scheme == "https" {
		roots := x509.NewCertPool()
		roots.AddCert(r.provider.Certificate()) // httptest's TLS servers share one certificate
		p.transport.TLSClientConfig.RootCAs = roots
	}
	r.p, r.client = p, proxyClient(t, p)
	r.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return r
}

// answerHolds reports whether a response, headers and body, carries the key.
func answerHolds(resp *http.Response, body []byte) bool {
	for _, values := range resp.Header {
		for _, v := range values {
			if strings.Contains(v, heldKey) {
				return true
			}
		}
	}
	return bytes.Contains(body, []byte(heldKey))
}

// A key query parameter carrying the token is refused on the bound endpoint: the proxy
// never writes the key into a URL, where a redirect's Location (or an access log) would
// carry it. Go's own ServeMux redirects a path that is not clean and keeps the query.
func TestBoundEndpointNeverPutsTheKeyInAURL(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			var reached atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { reached.Add(1) })
			counted := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.RawQuery, heldKey) {
					t.Errorf("the bound endpoint received the key in its URL")
				}
				mux.ServeHTTP(w, r)
			})
			rig := newKeyRig(t, scheme, counted, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			for _, path := range []string{"/v1//models?key=" + sessionToken, "/v1beta/models?alt=sse&key=" + sessionToken} {
				before := reached.Load()
				resp, err := rig.client.Get(rig.provider.URL + path)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusForbidden || reached.Load() != before {
					t.Errorf("the token in the URL of the bound endpoint = %d (forwarded %v), want 403 and not forwarded", resp.StatusCode, reached.Load() != before)
				}
				if answerHolds(resp, body) {
					t.Errorf("the answer to the token in a URL carries the key")
				}
			}
		})
	}
}

// A TRACE answer repeats the request (RFC 9110 9.3.8). The proxy wrote the key into the
// request, so on the bound endpoint TRACE is refused while the proxy holds a key, in any
// letter case: a server that folds method names would answer "trace" as TRACE.
func TestTraceToTheBoundEndpointIsRefusedWhileAKeyIsHeld(t *testing.T) {
	for _, tc := range []struct{ scheme, method string }{
		{"http", http.MethodTrace}, {"https", http.MethodTrace}, {"http", "trace"}, {"https", "Trace"},
	} {
		scheme, method := tc.scheme, tc.method
		t.Run(scheme+"/"+method, func(t *testing.T) {
			var reached atomic.Int32
			echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached.Add(1)
				w.Header().Set("Content-Type", "message/http")
				var b bytes.Buffer
				fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", r.Method, r.URL.RequestURI())
				_ = r.Header.Write(&b)
				_, _ = w.Write(b.Bytes())
			})
			rig := newKeyRig(t, scheme, echo, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req, err := http.NewRequest(method, rig.provider.URL+"/v1/models", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := rig.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden || reached.Load() != 0 || answerHolds(resp, body) {
				t.Errorf("%s on the bound endpoint = %d (forwarded %v, key in the answer %v), want 403, not forwarded, no key",
					method, resp.StatusCode, reached.Load() != 0, answerHolds(resp, body))
			}
		})
	}
}

// Whatever else an endpoint echoes, an answer from the bound endpoint whose headers carry
// the key does not reach the session. (A body that echoes the key reaches it with the
// session's token in the key's place: key_answer_test.go.)
func TestAnswerWhoseHeadersCarryTheKeyIsRefused(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-Credential", r.Header.Get("Authorization"))
				w.Header().Set("Location", "/v1/models?key="+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
				w.WriteHeader(http.StatusTemporaryRedirect)
				_, _ = io.WriteString(w, "moved")
			})
			rig := newKeyRig(t, scheme, echo, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req, _ := http.NewRequest(http.MethodGet, rig.provider.URL+"/v1/models", nil)
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := rig.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if answerHolds(resp, body) {
				t.Fatalf("an answer whose headers carry the key reached the session (status %d)", resp.StatusCode)
			}
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("an answer whose headers carry the key = %d, want 502", resp.StatusCode)
			}
		})
	}
}

// An answer that echoes the key as a header NAME does not reach the session either. Go
// rewrites a header name's letter case when it reads the answer, so the check must match
// the name whatever its case.
func TestAnswerWhoseHeaderNameCarriesTheKeyIsRefused(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Written as given on the wire: a non-canonical name is not rewritten by the server.
				w.Header()[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] = []string{"1"}
				_, _ = io.WriteString(w, "ok")
			})
			rig := newKeyRig(t, scheme, echo, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req, _ := http.NewRequest(http.MethodGet, rig.provider.URL+"/v1/models", nil)
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := rig.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			for name := range resp.Header {
				if strings.Contains(strings.ToLower(name), strings.ToLower(heldKey)) {
					t.Fatalf("an answer whose header name carries the key reached the session as %q (status %d)", "[key]", resp.StatusCode)
				}
			}
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("an answer whose header name carries the key = %d, want 502", resp.StatusCode)
			}
		})
	}
}

// A token sent elsewhere is reported under a fixed label, never a name the session chose,
// and the reports of one proxy are bounded.
func TestTokenReportsAreBoundedAndCarryNoSessionText(t *testing.T) {
	rig := newKeyRig(t, "http", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	long := "X-" + strings.Repeat("A", 4000)
	for i := 0; i < 200; i++ {
		req, _ := http.NewRequest(http.MethodGet, rig.registry.URL+"/x", nil)
		name := fmt.Sprintf("X-Probe-%d", i)
		if i == 0 {
			name = long
		}
		req.Header.Set(name, sessionToken)
		if i%2 == 1 {
			req.URL.RawQuery = fmt.Sprintf("q%d=%s", i, sessionToken)
		}
		resp, err := rig.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("request %d = %d, want 403", i, resp.StatusCode)
		}
	}
	got := rig.seen.all()
	if len(got) > 2 {
		t.Errorf("200 requests with the token in 200 places made %d reports, want at most 2 (header, URL)", len(got))
	}
	for _, r := range got {
		if !r.Token || (r.Header != "header" && r.Header != "URL") {
			t.Errorf("a token report names %d bytes the session chose, want the label header or URL", len(r.Header))
		}
	}
	rig.p.guard.mu.Lock()
	told := len(rig.p.guard.told)
	rig.p.guard.mu.Unlock()
	if told > 16 {
		t.Errorf("the guard keeps %d refusals, want at most 16", told)
	}
}

// One proxy reports at most 16 refusals (maxReportedRefusals), whatever the session sends.
func TestCredentialRefusalsAreCappedPerProxy(t *testing.T) {
	var reported int
	g := &credentialGuard{refused: func(Refusal) error { reported++; return nil }, told: map[Refusal]bool{}}
	for i := 0; i < 100; i++ {
		g.refuse(fmt.Sprintf("host-%d.example", i), "X-Api-Key", false)
	}
	if reported != 16 {
		t.Fatalf("100 hosts reported %d times, want 16", reported)
	}
}

// A bound endpoint whose answer has a malformed header line that carries the key is not
// something Go's transport can read: it fails with an error that quotes the line. That
// error text is not an answer the session may be given.
func TestAnswerWhoseMalformedHeaderLineCarriesTheKeyIsNotEchoed(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			raw := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				conn, buf, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				// A header line with no colon: written as given on the wire.
				_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nBad Header " + key + "\r\nContent-Length: 0\r\n\r\n")
				_ = buf.Flush()
			})
			rig := newKeyRig(t, scheme, raw, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req, _ := http.NewRequest(http.MethodGet, rig.provider.URL+"/v1/models", nil)
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := rig.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if answerHolds(resp, body) {
				t.Errorf("a malformed answer carrying the key reached the session (status %d): %q", resp.StatusCode, "[withheld by the test]")
			}
		})
	}
}
