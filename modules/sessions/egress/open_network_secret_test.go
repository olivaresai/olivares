// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// The network is the organization's, for a session that holds a granted secret too (an own
// sign-in's session among them): its proxy passes a destination the policy does not list, and
// the secret is written in place of its stand-in only on a TLS connection to the secret's own
// address. A secret's value never leaves for another host, another port, a plain request or a
// host that only resembles the secret's.

const unlistedOrgHost = "unlisted.org.example"

// startOpenSecretProxy starts a session proxy from policy using withOpenNetwork(!policy.Offline)
// and wires both smokescreen dials and openDial through carried.
func startOpenSecretProxy(t *testing.T, policy Policy, names hostResolver, carried map[string]string, trusted ...*x509.Certificate) *proxy {
	t.Helper()
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
		if to, ok := carried[address]; ok {
			address = to
		}
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
	}
	p, err := startProxyWithDialer(context.Background(), ds, names, dial,
		withCredential(policy),
		withOpenNetwork(!policy.Offline),
		withOpenDial(func(ctx context.Context, network, address string) (net.Conn, error) {
			return dial(ctx, network, address, openDialTimeout)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	roots := x509.NewCertPool()
	for _, cert := range trusted {
		roots.AddCert(cert)
	}
	p.transport.TLSClientConfig.RootCAs = roots
	return p
}

type recordedOrgServer struct {
	*httptest.Server
	cert *x509.Certificate
	mu   sync.Mutex
	seen []http.Header
}

func (r *recordedOrgServer) headers() []http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]http.Header, len(r.seen))
	copy(out, r.seen)
	return out
}

// headerServer is a plain HTTP server of the organization's network that keeps the headers
// each request brought.
func headerServer(t *testing.T) *recordedOrgServer {
	t.Helper()
	rec := &recordedOrgServer{}
	l := lanListen(t)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.seen = append(rec.seen, r.Header.Clone())
		rec.mu.Unlock()
		_, _ = io.WriteString(w, "org")
	}))
	_ = s.Listener.Close()
	s.Listener = l
	s.Start()
	t.Cleanup(s.Close)
	rec.Server = s
	return rec
}

// tlsHeaderServer is an HTTPS server on the organization's network (reached via opaque CONNECT
// pass-through, never MITM-terminated by the session proxy) with a certificate valid for dnsNames.
func tlsHeaderServer(t *testing.T, dnsNames ...string) *recordedOrgServer {
	t.Helper()
	rec := &recordedOrgServer{}
	l := lanListen(t)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.seen = append(rec.seen, r.Header.Clone())
		rec.mu.Unlock()
		_, _ = io.WriteString(w, "org-tls")
	}))
	_ = s.Listener.Close()
	s.Listener = l

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(10),
		Subject:               pkix.Name{CommonName: dnsNames[0]},
		DNSNames:              dnsNames,
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	s.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	rec.Server = s
	rec.cert = cert
	return rec
}

// proxyClientTrusting returns a client through p trusting both the session CA and extra certs
// (so opaque HTTPS pass-through to an organization TLS fixture verifies end-to-end).
func proxyClientTrusting(t *testing.T, p *proxy, extra ...*x509.Certificate) *http.Client {
	t.Helper()
	roots := x509.NewCertPool()
	if len(p.caPEM) > 0 && !roots.AppendCertsFromPEM(p.caPEM) {
		t.Fatal("no session CA")
	}
	for _, cert := range extra {
		if cert != nil {
			roots.AddCert(cert)
		}
	}
	transport := &http.Transport{
		Proxy:           http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy"}),
		TLSClientConfig: &tls.Config{RootCAs: roots},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialSessionProxy(ctx, p.socket, p.key)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

type openSecretEnv struct {
	service *facturas
	plain   *recordedOrgServer
	tlsOrg  *recordedOrgServer
	uses    *secretUses
	proxy   *proxy
}

func openSecretFixture(t *testing.T) openSecretEnv {
	t.Helper()
	service := newFacturas(t, facturasHost)
	plain := headerServer(t)
	resemblesHost := facturasHost + ".resembles.test"
	tlsOrg := tlsHeaderServer(t, unlistedOrgHost, facturasHost, resemblesHost)
	uses := &secretUses{value: secretValue}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	carried := map[string]string{
		facturasIP + ":443":            listenerAddress(service.Server),
		unlistedOrgHost + ":80":        listenerAddress(plain.Server),
		unlistedOrgHost + ":443":       listenerAddress(tlsOrg.Server),
		facturasHost + ":80":           listenerAddress(plain.Server),
		facturasHost + ":443":          listenerAddress(plain.Server),
		facturasHost + ":8443":         listenerAddress(tlsOrg.Server),
		resemblesHost + ":443":         listenerAddress(tlsOrg.Server),
		listenerAddress(plain.Server):  listenerAddress(plain.Server),
		listenerAddress(tlsOrg.Server): listenerAddress(tlsOrg.Server),
	}
	p := startOpenSecretProxy(
		t,
		policy,
		hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		carried,
		service.authority,
	)
	return openSecretEnv{service: service, plain: plain, tlsOrg: tlsOrg, uses: uses, proxy: p}
}

func assertStandInOnly(t *testing.T, label string, got []http.Header, wantCount int) {
	t.Helper()
	if len(got) != wantCount {
		t.Fatalf("%s received %d requests, want %d", label, len(got), wantCount)
	}
	last := got[len(got)-1]
	if last.Get("Authorization") != "Bearer "+secretStandIn {
		t.Fatalf("%s received Authorization %q, want Bearer stand-in", label, last.Get("Authorization"))
	}
	for _, h := range got {
		for _, values := range h {
			for _, v := range values {
				if strings.Contains(v, secretValue) {
					t.Fatalf("%s received the real secret value", label)
				}
			}
		}
	}
}

// openConnectTunnel dials p's Unix socket and opens a CONNECT tunnel to authority, returning
// the raw connection positioned right after the 200 response header (or the non-200 status/body).
func openConnectTunnel(t *testing.T, p *proxy, authority string) (net.Conn, *bufio.Reader, int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialSessionProxy(ctx, p.socket, p.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "CONNECT "+authority+" HTTP/1.1\r\nHost: "+authority+"\r\n\r\n"); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		_ = conn.Close()
		return nil, nil, resp.StatusCode, string(body)
	}
	return conn, br, resp.StatusCode, ""
}

// (a) A running session that holds a granted secret reaches unlisted HTTP and HTTPS hosts,
// and both receive only the stand-in the session sent, never the secret.
func TestASessionWithAGrantedSecretReachesAnUnlistedHostWithTheStandInOnly(t *testing.T) {
	defer SetHostNetworkForTest(nil, nil)()
	env := openSecretFixture(t)
	client := proxyClientTrusting(t, env.proxy, env.tlsOrg.cert)

	for _, tc := range []struct {
		name, target, wantBody string
		server                 *recordedOrgServer
	}{
		{"plain HTTP", "http://" + unlistedOrgHost + "/check", "org", env.plain},
		{"opaque HTTPS CONNECT", "https://" + unlistedOrgHost + "/check", "org-tls", env.tlsOrg},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(tc.server.headers())
			req, err := http.NewRequest(http.MethodGet, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+secretStandIn)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s: %v", tc.target, err)
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || string(body) != tc.wantBody {
				t.Fatalf("%s = %d %q, want 200 %q", tc.target, resp.StatusCode, string(body), tc.wantBody)
			}
			assertStandInOnly(t, tc.name, tc.server.headers(), before+1)
			if env.uses.asks() != 0 {
				t.Fatalf("%s asked for the secret's value %d times", tc.name, env.uses.asks())
			}
		})
	}
}

// (b) The secret's own address, over TLS, receives the value in place of the stand-in.
func TestTheSecretsAddressReceivesTheSecretOnTheOpenNetwork(t *testing.T) {
	defer SetHostNetworkForTest(nil, nil)()
	env := openSecretFixture(t)
	code, body, _ := sessionRequest(t, env.proxy, http.MethodGet, "https://"+facturasHost+"/doc/42", bearer(secretStandIn))
	if code != http.StatusOK || !strings.Contains(body, "invoice 2026-0042") {
		t.Fatalf("the secret's address = %d %q, want the document", code, body)
	}
	got := env.service.requests()
	if len(got) != 1 || got[0].header.Get("Authorization") != "Bearer "+secretValue || got[0].carries(secretStandIn) {
		t.Fatal("the secret's address did not receive the secret in place of the stand-in")
	}
}

// (c) An offline session (Policy{Offline: true} with withOpenNetwork(!policy.Offline)) refuses
// both plain HTTP and CONNECT with 403 offlineMessage.
func TestAnOfflineSessionIsRefusedEveryUnlistedHost(t *testing.T) {
	defer SetHostNetworkForTest(nil, nil)()
	plain := headerServer(t)
	tlsOrg := tlsHeaderServer(t, unlistedOrgHost)
	policy := Policy{Offline: true}
	p := startOpenSecretProxy(t, policy, hostResolver{}, map[string]string{
		unlistedOrgHost + ":80":  listenerAddress(plain.Server),
		unlistedOrgHost + ":443": listenerAddress(tlsOrg.Server),
	})

	code, body, _ := sessionRequest(t, p, http.MethodGet, "http://"+unlistedOrgHost+"/check", bearer(secretStandIn))
	if code != http.StatusForbidden || !strings.Contains(body, offlineMessage) || len(plain.headers()) != 0 {
		t.Fatalf("offline HTTP request = %d %q (host saw %d), want 403 offlineMessage and nothing sent", code, body, len(plain.headers()))
	}

	_, _, cCode, cBody := openConnectTunnel(t, p, unlistedOrgHost+":443")
	if cCode != http.StatusForbidden || !strings.Contains(cBody, offlineMessage) || len(tlsOrg.headers()) != 0 {
		t.Fatalf("offline CONNECT request = %d %q (TLS host saw %d), want 403 offlineMessage and nothing sent", cCode, cBody, len(tlsOrg.headers()))
	}
}

// (d) A stand-in sent anywhere but the secret's address over valid TLS never brings the value
// out: live pass-through on plain HTTP (:80 and :443), alternate TLS port (:8443), and a
// resembling host receive only the stand-in; SNI mismatch fails the TLS handshake; and inside a
// decrypted CONNECT tunnel neither Host mismatch nor absolute http:// smuggling escapes into
// serveOpen (both answer 403 destinationDeniedMessage with zero asks).
func TestTheSecretNeverLeavesForAnythingButItsAddressOverTLS(t *testing.T) {
	defer SetHostNetworkForTest(nil, nil)()
	env := openSecretFixture(t)
	client := proxyClientTrusting(t, env.proxy, env.tlsOrg.cert)
	serviceBefore := len(env.service.requests())

	for _, tc := range []struct {
		name, target, wantBody string
		server                 *recordedOrgServer
	}{
		{"plain HTTP on :80", "http://" + facturasHost + "/doc/42", "org", env.plain},
		{"plain HTTP on bound :443", "http://" + facturasHost + ":443/doc/42", "org", env.plain},
		{"TLS on alternate :8443", "https://" + facturasHost + ":8443/doc/42", "org-tls", env.tlsOrg},
		{"resembling HTTPS host", "https://" + facturasHost + ".resembles.test/doc", "org-tls", env.tlsOrg},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(tc.server.headers())
			req, err := http.NewRequest(http.MethodGet, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+secretStandIn)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s: %v", tc.target, err)
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || string(body) != tc.wantBody {
				t.Fatalf("%s = %d %q, want 200 %q", tc.target, resp.StatusCode, string(body), tc.wantBody)
			}
			assertStandInOnly(t, tc.name, tc.server.headers(), before+1)
			if env.uses.asks() != 0 {
				t.Fatalf("%s asked for the secret's value %d times", tc.name, env.uses.asks())
			}
		})
	}

	// SNI mismatch on CONNECT facturas.lab.example:443 must fail the TLS handshake with 0 asks.
	t.Run("SNI mismatch on CONNECT", func(t *testing.T) {
		conn, br, code, _ := openConnectTunnel(t, env.proxy, facturasHost+":443")
		if code != http.StatusOK {
			t.Fatalf("CONNECT %s:443 = %d, want 200", facturasHost, code)
		}
		defer conn.Close()
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(env.proxy.caPEM)
		tlsConn := tls.Client(&bufferedConn{Conn: conn, reader: br}, &tls.Config{
			ServerName: "other.lab.example",
			RootCAs:    roots,
			MinVersion: tls.VersionTLS12,
		})
		if err := tlsConn.Handshake(); err == nil {
			_ = tlsConn.Close()
			t.Fatal("mismatched SNI handshake succeeded, want TLS handshake failure")
		}
		if env.uses.asks() != 0 {
			t.Fatalf("SNI mismatch asked for the secret %d times", env.uses.asks())
		}
	})

	// Host mismatch inside a valid TLS connection to facturasHost:443 must answer 403 destinationDeniedMessage.
	t.Run("Host mismatch inside TLS tunnel", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/doc/42", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "registry.example"
		req.Header.Set("Authorization", "Bearer "+secretStandIn)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Host-mismatch request failed transport: %v", err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), destinationDeniedMessage) {
			t.Fatalf("Host mismatch = %d %q, want 403 %q", resp.StatusCode, string(body), destinationDeniedMessage)
		}
		if env.uses.asks() != 0 {
			t.Fatalf("Host mismatch asked for the secret %d times", env.uses.asks())
		}
	})

	// Decrypted-tunnel absolute http:// smuggling inside CONNECT facturasHost:443 must never escape into serveOpen.
	t.Run("decrypted tunnel absolute http smuggling", func(t *testing.T) {
		plainBefore := len(env.plain.headers())
		conn, br, code, _ := openConnectTunnel(t, env.proxy, facturasHost+":443")
		if code != http.StatusOK {
			t.Fatalf("CONNECT %s:443 = %d, want 200", facturasHost, code)
		}
		defer conn.Close()
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(env.proxy.caPEM)
		tlsConn := tls.Client(&bufferedConn{Conn: conn, reader: br}, &tls.Config{
			ServerName: facturasHost,
			RootCAs:    roots,
			MinVersion: tls.VersionTLS12,
		})
		if err := tlsConn.Handshake(); err != nil {
			t.Fatalf("valid TLS handshake failed: %v", err)
		}
		defer tlsConn.Close()
		rawReq := "GET http://" + unlistedOrgHost + "/smuggled HTTP/1.1\r\n" +
			"Host: " + unlistedOrgHost + "\r\n" +
			"Authorization: Bearer " + secretStandIn + "\r\n\r\n"
		if _, err := io.WriteString(tlsConn, rawReq); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(tlsConn), &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), destinationDeniedMessage) {
			t.Fatalf("smuggled http:// inside decrypted CONNECT = %d %q, want 403 %q", resp.StatusCode, string(body), destinationDeniedMessage)
		}
		if len(env.plain.headers()) != plainBefore {
			t.Fatalf("smuggled http:// inside decrypted CONNECT escaped to plain listener (%d -> %d)", plainBefore, len(env.plain.headers()))
		}
		if env.uses.asks() != 0 {
			t.Fatalf("smuggled request asked for the secret %d times", env.uses.asks())
		}
	})

	if len(env.service.requests()) != serviceBefore {
		t.Fatalf("facturas service received %d unexpected requests", len(env.service.requests())-serviceBefore)
	}
}
