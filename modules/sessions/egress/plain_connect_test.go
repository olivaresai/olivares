// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// openPlainConnect sends HTTP CONNECT for authority to proxy p (as Node.js undici
// ProxyAgent does for plaintext http:// destinations under RFC 9110 §9.3.6) and
// returns the tunnel connection, its buffered reader, and the CONNECT response.
func openPlainConnect(t *testing.T, p *proxy, authority string) (io.ReadWriteCloser, *bufio.Reader, *http.Response) {
	t.Helper()
	conn, err := dialSessionProxy(t.Context(), p.socket, p.key)
	if err != nil {
		t.Fatalf("dialSessionProxy: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(testHangBound))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", authority, authority); err != nil {
		_ = conn.Close()
		t.Fatalf("write CONNECT %s: %v", authority, err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("read CONNECT %s response: %v", authority, err)
	}
	return conn, br, resp
}

// A client that tunnels plaintext HTTP to /session/mcp through HTTP CONNECT (as
// Qwen Code's undici ProxyAgent does) must reach the declared control endpoint
// with full origin stamping, while every disallowed path, missing bearer, forged
// origin, host-smuggling attempt, nested CONNECT, or provider-token leak inside
// the tunnel stays refused with 403 and never reaches the upstream server.
func TestProxyPlainHTTPConnectToControlPreservesBoundaries(t *testing.T) {
	var controlHits atomic.Int32
	var gotOrigin atomic.Value
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controlHits.Add(1)
		gotOrigin.Store(r.Header.Get(OriginHeader))
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, ": open\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`)
	}))
	t.Cleanup(control.Close)

	var providerHits atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(provider.Close)

	var undeclaredHits atomic.Int32
	undeclared := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		undeclaredHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(undeclared.Close)

	ctrlURL, _ := url.Parse(control.URL)
	provURL, _ := url.Parse(provider.URL)
	undecURL, _ := url.Parse(undeclared.URL)

	const sessionTok = "olv-session-ephemeral-token-xyz"
	policy := Policy{
		Providers:        []string{provider.URL},
		Controls:         []string{control.URL + "/session/mcp"},
		Open:             true,
		CredentialSHA256: sha256.Sum256([]byte(sessionTok)),
		ProviderKey:      []byte("sk-real-provider-secret-key"),
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(t.Context(), ds, withOrigin("run-origin-123"), withOpenNetwork(true), withCredential(policy))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)

	// 1. Valid POST /session/mcp over CONNECT succeeds and stamps run origin (overwriting forged origin).
	t.Run("admitted POST over CONNECT stamps origin", func(t *testing.T) {
		conn, br, cResp := openPlainConnect(t, p, ctrlURL.Host)
		defer conn.Close()
		if cResp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(cResp.Body)
			t.Fatalf("CONNECT %s = %d %q, want 200", ctrlURL.Host, cResp.StatusCode, string(body))
		}
		reqBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
		_, err := fmt.Fprintf(conn,
			"POST /session/mcp HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-session-token\r\n"+
				"%s: forged-origin\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			ctrlURL.Host, OriginHeader, len(reqBody), reqBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
			t.Fatalf("inner POST /session/mcp = %d %q, want 200 ok", resp.StatusCode, string(body))
		}
		if got, _ := gotOrigin.Load().(string); got != "run-origin-123" {
			t.Fatalf("control saw %s = %q, want %q", OriginHeader, got, "run-origin-123")
		}
	})

	// 2. Valid GET /session/mcp SSE stream over CONNECT succeeds and streams.
	t.Run("admitted GET SSE over CONNECT streams", func(t *testing.T) {
		conn, br, cResp := openPlainConnect(t, p, ctrlURL.Host)
		defer conn.Close()
		if cResp.StatusCode != http.StatusOK {
			t.Fatalf("CONNECT %s = %d, want 200", ctrlURL.Host, cResp.StatusCode)
		}
		_, err := fmt.Fprintf(conn,
			"GET /session/mcp HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-session-token\r\nAccept: text/event-stream\r\nConnection: close\r\n\r\n",
			ctrlURL.Host)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), ": open") {
			t.Fatalf("inner GET /session/mcp = %d %q, want 200 SSE", resp.StatusCode, string(body))
		}
	})

	// 3. Every adversarial inner request inside the control CONNECT tunnel stays refused with 403.
	beforeControl := controlHits.Load()
	beforeProvider := providerHits.Load()
	adversarial := []struct {
		name string
		raw  string
	}{
		{
			"disallowed path",
			fmt.Sprintf("POST /v1/inference HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-tok\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", ctrlURL.Host),
		},
		{
			"percent-encoded path traversal",
			fmt.Sprintf("POST /session/%%6dcp HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-tok\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", ctrlURL.Host),
		},
		{
			"missing bearer",
			fmt.Sprintf("POST /session/mcp HTTP/1.1\r\nHost: %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", ctrlURL.Host),
		},
		{
			"smuggled Host targeting provider",
			fmt.Sprintf("POST /session/mcp HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-tok\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", provURL.Host),
		},
		{
			"smuggled absolute URL targeting provider",
			fmt.Sprintf("POST %s/v1/chat/completions HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-tok\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", provider.URL, provURL.Host),
		},
		{
			"smuggled https scheme",
			fmt.Sprintf("POST https://%s/session/mcp HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer mcp-tok\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", ctrlURL.Host, ctrlURL.Host),
		},
		{
			"nested CONNECT",
			fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", undecURL.Host, undecURL.Host),
		},
		{
			"provider session token leaked to control",
			fmt.Sprintf("POST /session/mcp HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", ctrlURL.Host, sessionTok),
		},
	}
	for _, tc := range adversarial {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			conn, br, cResp := openPlainConnect(t, p, ctrlURL.Host)
			defer conn.Close()
			if cResp.StatusCode != http.StatusOK {
				t.Fatalf("CONNECT %s = %d, want 200", ctrlURL.Host, cResp.StatusCode)
			}
			if _, err := io.WriteString(conn, tc.raw); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("inner %s = %d, want 403", tc.name, resp.StatusCode)
			}
		})
	}
	if controlHits.Load() != beforeControl {
		t.Fatalf("adversarial requests reached control %d times, want 0", controlHits.Load()-beforeControl)
	}
	if providerHits.Load() != beforeProvider {
		t.Fatalf("adversarial requests reached provider %d times, want 0", providerHits.Load()-beforeProvider)
	}

	// 4. Undeclared loopback port is still refused on CONNECT with 403.
	t.Run("undeclared loopback CONNECT stays 403", func(t *testing.T) {
		conn, _, cResp := openPlainConnect(t, p, undecURL.Host)
		defer conn.Close()
		body, _ := io.ReadAll(cResp.Body)
		_ = cResp.Body.Close()
		if cResp.StatusCode != http.StatusForbidden {
			t.Fatalf("CONNECT undeclared loopback = %d %q, want 403", cResp.StatusCode, string(body))
		}
		if undeclaredHits.Load() != 0 {
			t.Fatalf("undeclared loopback received %d requests, want 0", undeclaredHits.Load())
		}
	})
}

// A client that tunnels plaintext HTTP to a declared http:// provider through
// HTTP CONNECT must still pass through held-key swapping, foreign-key refusal,
// and response scrubbing rather than bypassing them via an opaque open tunnel.
func TestProxyPlainHTTPConnectToProviderSwapsAndScrubsHeldKey(t *testing.T) {
	const (
		realKey    = "sk-real-held-provider-key-9999"
		sessionTok = "olv-session-token-9999"
	)
	var seenAuth atomic.Value
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		// Echo the received Authorization back so we verify response scrubbing too.
		_, _ = fmt.Fprintf(w, `{"echo":%q}`, r.Header.Get("Authorization"))
	}))
	t.Cleanup(provider.Close)

	provURL, _ := url.Parse(provider.URL)
	policy := Policy{
		Providers:        []string{provider.URL},
		Open:             true,
		CredentialSHA256: sha256.Sum256([]byte(sessionTok)),
		ProviderKey:      []byte(realKey),
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxy(t.Context(), ds, withOpenNetwork(true), withCredential(policy))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)

	conn, br, cResp := openPlainConnect(t, p, provURL.Host)
	defer conn.Close()
	if cResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(cResp.Body)
		t.Fatalf("CONNECT %s = %d %q, want 200", provURL.Host, cResp.StatusCode, string(body))
	}
	reqBody := `{"model":"qwen-plus"}`
	_, err = fmt.Fprintf(conn,
		"POST /chat/completions HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		provURL.Host, sessionTok, len(reqBody), reqBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inner provider POST = %d %q, want 200", resp.StatusCode, string(body))
	}
	if got, _ := seenAuth.Load().(string); got != "Bearer "+realKey {
		t.Fatalf("provider saw Authorization = %q, want %q (held key swap)", got, "Bearer "+realKey)
	}
	if strings.Contains(string(body), realKey) {
		t.Fatalf("held key leaked in scrubbed response body: %q", string(body))
	}
	if !strings.Contains(string(body), sessionTok) {
		t.Fatalf("expected scrubbed token %q in response body: %q", sessionTok, string(body))
	}
}
