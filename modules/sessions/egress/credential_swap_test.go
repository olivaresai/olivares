// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The session holds a token; the proxy holds the organization's key and puts it in place
// of the token on the bound endpoint only.
const (
	sessionToken = "olivares-session-TOKEN0123456789abcdefghijklmnopqrstuvwxyzAB"
	heldKey      = "sk-ant-api03-HELDKEY-0123456789-WXYZ"
)

func swapPolicy(providers []string, seen *refusals) Policy {
	return Policy{Providers: providers, CredentialSHA256: sha256.Sum256([]byte(sessionToken)), ProviderKey: []byte(heldKey), OnRefusal: seen.add}
}

// seenRequest is what an upstream received: every header value and the URL.
type seenRequest struct {
	header http.Header
	url    string
}

type upstream struct {
	*httptest.Server
	mu   sync.Mutex
	seen []seenRequest
}

func newUpstream(t *testing.T, tls bool) *upstream {
	t.Helper()
	u := &upstream{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.seen = append(u.seen, seenRequest{header: r.Header.Clone(), url: r.URL.String()})
		u.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	if tls {
		u.Server = httptest.NewTLSServer(handler)
	} else {
		u.Server = httptest.NewServer(handler)
	}
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) requests() []seenRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.seen)
}

// carries reports whether value is anywhere in what the upstream saw.
func (r seenRequest) carries(value string) bool {
	if strings.Contains(r.url, value) || strings.Contains(r.url, url.QueryEscape(value)) {
		return true
	}
	for _, values := range r.header {
		for _, v := range values {
			if strings.Contains(v, value) {
				return true
			}
		}
	}
	return false
}

func TestProxySwapsTokenOnlyOnTheBoundEndpoint(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			provider, registry := newUpstream(t, scheme == "https"), newUpstream(t, scheme == "https")
			seen := &refusals{}
			// The bound endpoint first; a second destination of the same session (a registry) after it.
			policy := swapPolicy([]string{provider.URL, registry.URL}, seen)
			ds, err := destinations(policy)
			if err != nil {
				t.Fatal(err)
			}
			p, err := startProxy(context.Background(), ds, withCredential(policy))
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			if scheme == "https" {
				roots := x509.NewCertPool()
				roots.AddCert(provider.Certificate()) // httptest's TLS servers share one certificate
				p.transport.TLSClientConfig.RootCAs = roots
			}
			client := proxyClient(t, p)
			do := func(target string, set func(*http.Request)) int {
				t.Helper()
				req, err := http.NewRequest(http.MethodPost, target, strings.NewReader("{}"))
				if err != nil {
					t.Fatal(err)
				}
				if set != nil {
					set(req)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				return resp.StatusCode
			}
			header := func(name, value string) func(*http.Request) {
				return func(r *http.Request) { r.Header.Set(name, value) }
			}
			for _, tc := range []struct {
				name, path string
				set        func(*http.Request)
				want       func(seenRequest) bool
			}{
				// The key goes only into a header, never into a URL (TestBoundEndpointNeverPutsTheKeyInAURL).
				{"x-api-key", "/v1/messages", header("X-Api-Key", sessionToken),
					func(r seenRequest) bool { return r.header.Get("X-Api-Key") == heldKey }},
				{"bearer", "/v1/responses", header("Authorization", "Bearer "+sessionToken),
					func(r seenRequest) bool { return r.header.Get("Authorization") == "Bearer "+heldKey }},
				{"lower-case bearer", "/v1/responses", header("Authorization", "bearer "+sessionToken),
					func(r seenRequest) bool { return r.header.Get("Authorization") == "bearer "+heldKey }},
				{"x-goog-api-key", "/v1beta/models/m:streamGenerateContent", header("X-Goog-Api-Key", sessionToken),
					func(r seenRequest) bool { return r.header.Get("X-Goog-Api-Key") == heldKey }},
				{"api-key", "/openai/deployments/d/chat/completions", header("Api-Key", sessionToken),
					func(r seenRequest) bool { return r.header.Get("Api-Key") == heldKey }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					before := len(provider.requests())
					if code := do(provider.URL+tc.path, tc.set); code != http.StatusOK {
						t.Fatalf("the token on the bound endpoint = %d, want 200", code)
					}
					got := provider.requests()
					if len(got) != before+1 {
						t.Fatalf("the bound endpoint received %d requests, want 1", len(got)-before)
					}
					if last := got[len(got)-1]; !tc.want(last) || last.carries(sessionToken) {
						t.Fatalf("the bound endpoint did not receive the key in place of the token")
					}
					// The same request to any other destination of the session is refused,
					// and the key never leaves for it.
					sent := len(registry.requests())
					if code := do(registry.URL+tc.path, tc.set); code != http.StatusForbidden {
						t.Fatalf("the token to another host of the session = %d, want 403", code)
					}
					if len(registry.requests()) != sent {
						t.Fatal("another host of the session received the request that carried the token")
					}
					host, _, _ := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(registry.URL, "https://"), "http://"))
					// Reported under the fixed label "header": never a name the session chose.
					if !slices.Contains(seen.all(), Refusal{Host: host, Header: "header", Token: true}) {
						t.Fatalf("the token sent to %s in a header was not reported: %v", host, seen.all())
					}
				})
			}
			for _, r := range registry.requests() {
				if r.carries(heldKey) {
					t.Fatal("the key reached a host other than the bound endpoint")
				}
			}

			// Another key to the bound endpoint is refused, as it was before the token.
			if code := do(provider.URL+"/v1/messages", header("X-Api-Key", "sk-ant-attacker-9876543210")); code != http.StatusForbidden {
				t.Fatalf("another key on the bound endpoint = %d, want 403", code)
			}
			if code := do(provider.URL+"/v1beta/models?key=sk-attacker", nil); code != http.StatusForbidden {
				t.Fatalf("another key in the URL of the bound endpoint = %d, want 403", code)
			}
			// The key is put only where the tool sent the token: a request with none gets none.
			before := len(provider.requests())
			if code := do(provider.URL+"/v1/models", nil); code != http.StatusOK {
				t.Fatalf("a request with no credential = %d, want 200", code)
			}
			if got := provider.requests(); len(got) != before+1 || got[len(got)-1].carries(heldKey) {
				t.Fatal("the key was added to a request that carried no token")
			}
			// A refusal of the same host and header is told once.
			host, _, _ := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(registry.URL, "https://"), "http://"))
			do(registry.URL+"/again", header("X-Api-Key", sessionToken))
			count := 0
			for _, r := range seen.all() {
				if r == (Refusal{Host: host, Header: "header", Token: true}) {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("the token to %s in a header was reported %d times, want once", host, count)
			}
		})
	}
}

// A policy's JSON is what travels to the helper in its arguments: it never holds the key
// or its digest.
func TestPolicyJSONHoldsNoKey(t *testing.T) {
	policy := swapPolicy([]string{"https://api.anthropic.com"}, &refusals{})
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range keyForms(heldKey) {
		if strings.Contains(string(raw), form) {
			t.Fatalf("the policy's JSON holds the key: %s", raw)
		}
	}
}

// keyForms are the spellings the key could take in text: as it is, and in base64.
func keyForms(key string) []string {
	b := []byte(key)
	return []string{key, base64.StdEncoding.EncodeToString(b), base64.RawStdEncoding.EncodeToString(b),
		base64.URLEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b)}
}
