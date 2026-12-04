// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The pass-through proxy of a session that keeps this server's network (passthrough.go): it
// adds a granted secret at its declared host and narrows nothing else, and only the run's own
// processes use it.

// everyConnectionIsTheRuns is the run's origin (Policy.FromRun) of a test whose every
// connection comes from the run's own processes. Who holds a connection, as the kernel says it,
// is the run's origin's to answer and is tested with it (package sessions).
func everyConnectionIsTheRuns(context.Context, netip.AddrPort, netip.AddrPort) error { return nil }

// startPassThrough starts the pass-through proxy of a run whose launcher was granted the
// secret, and which admits every connection: names and carried resolve and reach the declared
// service as startSecretProxy does; every other destination is dialed for real.
func startPassThrough(t *testing.T, policy Policy, names hostResolver, carried map[string]string, trusted ...*x509.Certificate) *proxy {
	t.Helper()
	return startPassThroughFor(t, everyConnectionIsTheRuns, policy, names, carried, trusted...)
}

// startPassThroughFor is startPassThrough for a run whose origin is fromRun.
func startPassThroughFor(t *testing.T, fromRun func(context.Context, netip.AddrPort, netip.AddrPort) error, policy Policy, names hostResolver, carried map[string]string, trusted ...*x509.Certificate) *proxy {
	t.Helper()
	policy.PassThrough = true
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxyWithDialer(context.Background(), ds, names, func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
		if to, ok := carried[address]; ok {
			address = to
		}
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
	}, withCredential(policy), withPassThrough(fromRun), withOrigin("stamp-of-this-run"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	if len(trusted) > 0 {
		roots := x509.NewCertPool()
		for _, cert := range trusted {
			roots.AddCert(cert)
		}
		p.transport.TLSClientConfig.RootCAs = roots
	}
	return p
}

// passThroughClient is the child's HTTP stack: its proxy variables name the run's proxy, and it
// trusts the run's authority beside the roots a test adds.
func passThroughClient(t *testing.T, p *proxy, roots ...*x509.Certificate) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(p.caPEM) {
		t.Fatal("no session CA")
	}
	for _, c := range roots {
		pool.AddCert(c)
	}
	proxyURL := &url.URL{Scheme: "http", Host: p.addr}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{RootCAs: pool}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

// rawProxy sends lines to the proxy on one connection and reads one answer's status.
func rawProxy(t *testing.T, conn net.Conn, reader *bufio.Reader, request string) (int, string) {
	t.Helper()
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, string(body)
}

// Through the pass-through the stand-in becomes the secret at its declared host, and a
// destination the policy does not declare is reached as it would be without the proxy: over
// TLS, end to end with the real server's certificate (a tunnel the proxy does not open), and in
// clear. Neither gets the value, and nobody is asked for it there.
func TestPassThroughAddsTheSecretAtItsDeclaredHostAndNarrowsNothingElse(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	p := startPassThrough(t, Policy{Secrets: []SecretDoor{facturasDoor(uses)}},
		hostResolver{facturasHost: net.ParseIP(facturasIP)}, map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)

	var outsideSaw atomic.Value
	outside := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outsideSaw.Store(r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, "outside")
	}))
	defer outside.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(OriginHeader) != "" || r.Header.Get("Proxy-Authorization") != "" {
			http.Error(w, "the proxy carried its own headers", http.StatusTeapot)
			return
		}
		_, _ = io.WriteString(w, "plain")
	}))
	defer plain.Close()
	client := passThroughClient(t, p, outside.Certificate())

	get := func(target string, header http.Header) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		for k, v := range header {
			req.Header[k] = v
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := get("https://"+facturasHost+"/doc/42", bearer(secretStandIn)); code != http.StatusOK || !strings.Contains(body, "invoice 2026-0042") {
		t.Fatalf("the declared service = %d %q, want the document", code, body)
	}
	if last := service.requests()[len(service.requests())-1]; last.header.Get("Authorization") != "Bearer "+secretValue {
		t.Fatal("the declared service did not receive the secret in place of the stand-in")
	}
	asked := uses.asks()
	if code, body := get(outside.URL+"/", bearer(secretStandIn)); code != http.StatusOK || body != "outside" {
		t.Fatalf("an undeclared https destination = %d %q, want its own answer through a tunnel the proxy does not open", code, body)
	}
	if got, _ := outsideSaw.Load().(string); got != "Bearer "+secretStandIn {
		t.Fatalf("the undeclared destination received %q, want the stand-in as the child sent it", got)
	}
	if code, body := get(plain.URL+"/", nil); code != http.StatusOK || body != "plain" {
		t.Fatalf("an undeclared http destination = %d %q, want its own answer", code, body)
	}
	if uses.asks() != asked {
		t.Fatal("the secret was asked for on behalf of a destination that does not declare it")
	}
}

// The run's origin is the only boundary, and the proxy asks the client for nothing: it asks
// Policy.FromRun once per connection, with the connection's two addresses, and serves only a
// connection it admits, every request on it. Any other connection is answered 403 naming
// nothing, whatever Proxy-Authorization it presents, every request on it, and nothing is
// forwarded or asked for. A Proxy-Authorization the run's own client sends is never carried on.
func TestPassThroughServesOnlyTheConnectionsTheRunsOriginAdmits(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	var reached atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			http.Error(w, "the proxy carried the client's proxy authorization", http.StatusTeapot)
			return
		}
		reached.Add(1)
	}))
	defer plain.Close()

	// The run's origin: a connection is the run's when the run's own client dialed it.
	var mu sync.Mutex
	runs := map[netip.AddrPort]bool{}
	var asked []netip.AddrPort
	fromRun := func(_ context.Context, client, server netip.AddrPort) error {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, server)
		if runs[client] {
			return nil
		}
		return errors.New("not a process of the run")
	}
	p := startPassThroughFor(t, fromRun, Policy{Secrets: []SecretDoor{facturasDoor(uses)}},
		hostResolver{facturasHost: net.ParseIP(facturasIP)}, map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(p.caPEM) {
		t.Fatal("no session CA")
	}
	transport := &http.Transport{
		// The run's client presents a Proxy-Authorization of its own: it opens nothing and goes
		// nowhere.
		Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: p.addr, User: url.UserPassword("any", "credential")}),
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if err == nil {
				mu.Lock()
				runs[netip.MustParseAddrPort(c.LocalAddr().String())] = true
				mu.Unlock()
			}
			return c, err
		},
		TLSClientConfig: &tls.Config{RootCAs: pool},
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	// Two plain requests on one kept-alive connection, and the declared host through a tunnel.
	for range 2 {
		resp, err := client.Get(plain.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("the run's own plain request = %d, want 200 with no Proxy-Authorization carried on", resp.StatusCode)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/doc/42", nil)
	req.Header.Set("Authorization", "Bearer "+secretStandIn)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || uses.asks() != 1 {
		t.Fatalf("the run's own request at the declared host = %d after %d asks, want 200 and one", resp.StatusCode, uses.asks())
	}

	// Any other connection, from a process that copied the run's proxy address and stand-in.
	// net/http closes a connection after any CONNECT answer, even 403, so the plain request goes
	// first to exercise two requests on one refused connection.
	conn, err := net.Dial("tcp", p.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for _, request := range []string{
		"GET " + plain.URL + "/ HTTP/1.1\r\nHost: " + strings.TrimPrefix(plain.URL, "http://") + "\r\nAuthorization: Bearer " + secretStandIn + "\r\n\r\n",
		"CONNECT " + facturasHost + ":443 HTTP/1.1\r\nHost: " + facturasHost + ":443\r\nProxy-Authorization: " +
			"Basic " + base64.StdEncoding.EncodeToString([]byte("olivares:"+strings.Repeat("0", 64))) + "\r\n\r\n",
	} {
		code, body := rawProxy(t, conn, reader, request)
		if code != http.StatusForbidden || strings.TrimSpace(body) != notTheRunsProcess {
			t.Fatalf("a connection the run's origin does not admit = %d %q, want 403 naming nothing", code, body)
		}
	}
	if reached.Load() != 2 || len(service.requests()) != 1 || uses.asks() != 1 {
		t.Fatalf("a refused request reached a destination (%d plain, %d declared) or asked for the secret (%d asks)",
			reached.Load(), len(service.requests()), uses.asks())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 3 {
		t.Fatalf("the run's origin was asked %d times, want once per connection (3)", len(asked))
	}
	for _, server := range asked {
		if server.String() != p.addr {
			t.Fatalf("the run's origin was asked about %s, want the proxy's own end %s", server, p.addr)
		}
	}
}

// The secret is added only where the proxy itself dialed the declared host: a CONNECT to an
// address the policy does not declare (a literal IP) is a tunnel the proxy does not open,
// whatever SNI and Host the child sends inside it, so the stand-in stays a stand-in.
func TestPassThroughAddsNoSecretInATunnelToAnotherAuthority(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	p := startPassThrough(t, Policy{Secrets: []SecretDoor{facturasDoor(uses)}},
		hostResolver{facturasHost: net.ParseIP(facturasIP)}, map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	roots := x509.NewCertPool()
	roots.AddCert(service.authority)
	transport := &http.Transport{
		Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: p.addr}),
		// The CONNECT names the service's literal address; SNI and Host name the declared host.
		DialTLSContext:  nil,
		TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: facturasHost},
	}
	defer transport.CloseIdleConnections()
	req, _ := http.NewRequest(http.MethodGet, "https://"+listenerAddress(service.Server)+"/doc/42", nil)
	req.Host = facturasHost
	req.Header.Set("Authorization", "Bearer "+secretStandIn)
	resp, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the service reached through an undeclared authority = %d, want its own 401 to the stand-in", resp.StatusCode)
	}
	last := service.requests()[len(service.requests())-1]
	if last.carries(secretValue) || last.header.Get("Authorization") != "Bearer "+secretStandIn || uses.asks() != 0 {
		t.Fatal("the secret was added in a tunnel the proxy did not open")
	}
}

// The engine's control endpoints are reached directly (NO_PROXY): through the pass-through a
// request for one is refused, not carried, so the proxy never lends a child its view of them.
func TestPassThroughRefusesTheControls(t *testing.T) {
	var reached atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
	defer control.Close()
	policy := Policy{Controls: []string{control.URL + "/session/mcp"}, Secrets: []SecretDoor{facturasDoor(&secretUses{})}}
	p := startPassThrough(t, policy, hostResolver{
		"127.0.0.1":  net.ParseIP("127.0.0.1"),
		facturasHost: net.ParseIP(facturasIP),
	}, nil)
	client := passThroughClient(t, p)
	resp, err := client.Get(control.URL + "/session/mcp")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || reached.Load() != 0 {
		t.Fatalf("a control through the pass-through = %d (reached %d), want 403 and never reached", resp.StatusCode, reached.Load())
	}
}

// Stand-ins are per run: another run's stand-in through this run's proxy is not in its table
// and reaches the declared host as the opaque string it is, and nobody is asked.
func TestPassThroughHonoursOnlyItsOwnRunsStandIn(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	p := startPassThrough(t, Policy{Secrets: []SecretDoor{facturasDoor(uses)}},
		hostResolver{facturasHost: net.ParseIP(facturasIP)}, map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	other := "olivares-secret-OTHERRUN0123456789abcdefghijklmnopqrstuvwxyz"
	if sha256.Sum256([]byte(other)) == facturasDoor(uses).StandInSHA256 {
		t.Fatal("fixture: the two stand-ins are the same")
	}
	req, _ := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/doc/42", nil)
	req.Header.Set("Authorization", "Bearer "+other)
	resp, err := passThroughClient(t, p).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	last := service.requests()[len(service.requests())-1]
	if last.carries(secretValue) || uses.asks() != 0 {
		t.Fatalf("another run's stand-in was honored (status %d)", resp.StatusCode)
	}
}

// StartPassThrough hands the child its proxy through the variables it returns, with no
// credential in them: both cases of the proxy variables, NO_PROXY for this server's loopback
// names and the controls, and the trust variables for a file that holds this server's bundle
// and the run's authority. It does not start a proxy that cannot ask the run's origin who
// connects. Ending it closes the proxy.
func TestStartPassThroughGivesTheChildItsProxyWithNoCredential(t *testing.T) {
	if _, _, err := StartPassThrough(context.Background(), Policy{PassThrough: true}, ""); err == nil {
		t.Fatal("a pass-through proxy started with no way to ask the run's origin who connects")
	}
	env, release, err := StartPassThrough(context.Background(), Policy{PassThrough: true, FromRun: everyConnectionIsTheRuns,
		Controls: []string{"http://127.0.0.1:7443/session/mcp"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		values[k] = v
	}
	proxyURL, err := url.Parse(values["HTTPS_PROXY"])
	if err != nil || proxyURL.User != nil || proxyURL.Host == "" || values["http_proxy"] != values["HTTPS_PROXY"] || values["HTTP_PROXY"] != values["HTTPS_PROXY"] {
		t.Fatalf("the proxy variables are %v; want the proxy's address with no credential, in both cases", slices.Sorted(maps.Keys(values)))
	}
	if !strings.Contains(values["NO_PROXY"], "127.0.0.1") || values["NODE_EXTRA_CA_CERTS"] == "" || values["SSL_CERT_FILE"] != values["NODE_EXTRA_CA_CERTS"] {
		t.Fatalf("NO_PROXY is %q and the trust variables name %q and %q", values["NO_PROXY"], values["NODE_EXTRA_CA_CERTS"], values["SSL_CERT_FILE"])
	}
	conn, err := net.Dial("tcp", proxyURL.Host)
	if err != nil {
		t.Fatalf("the proxy does not listen where the variables say: %v", err)
	}
	_ = conn.Close()
	release()
	if conn, err := net.DialTimeout("tcp", proxyURL.Host, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("the proxy still listens after its run ended")
	}
}

// The trust file lies where the child reads it: in the folder the launch names (a confined
// child's own TMPDIR), as a file of this run's own beside any other run's, holding this
// server's bundle and the run's authority; ending the run removes it and leaves the folder.
func TestPassThroughTrustFileLiesWhereTheChildReadsIt(t *testing.T) {
	childTmp := t.TempDir()
	start := func() (string, func()) {
		t.Helper()
		env, release, err := StartPassThrough(context.Background(), Policy{PassThrough: true, FromRun: everyConnectionIsTheRuns}, childTmp)
		if err != nil {
			t.Fatal(err)
		}
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, "SSL_CERT_FILE="); ok {
				return v, release
			}
		}
		t.Fatalf("no trust file in %v", env)
		return "", nil
	}
	first, releaseFirst := start()
	second, releaseSecond := start()
	for _, trust := range []string{first, second} {
		if filepath.Dir(trust) != childTmp {
			t.Fatalf("the trust file is %s, want a file in the child's folder %s", trust, childTmp)
		}
		raw, err := os.ReadFile(trust)
		if err != nil || !strings.Contains(string(raw), "BEGIN CERTIFICATE") {
			t.Fatalf("the trust file holds no authority (%v)", err)
		}
	}
	if first == second {
		t.Fatal("two runs share one trust file")
	}
	releaseFirst()
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the ended run's trust file is still there (%v)", err)
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatalf("ending one run removed another run's trust file: %v", err)
	}
	releaseSecond()
	if _, err := os.Stat(childTmp); err != nil {
		t.Fatalf("ending the runs removed the child's folder: %v", err)
	}
}

// A control is refused by the address the proxy would dial, not only by the name it was
// declared with: asked under another spelling of that address (an IPv4-mapped literal) or
// a name that resolves to it (localhost), through a tunnel or in clear, the pass-through
// never connects to it.
func TestPassThroughNeverDialsAControlUnderAnotherName(t *testing.T) {
	var reached atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
	defer control.Close()
	var accepted atomic.Int32
	control.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			accepted.Add(1)
		}
	}
	_, port, err := net.SplitHostPort(listenerAddress(control))
	if err != nil {
		t.Fatal(err)
	}
	p := startPassThrough(t, Policy{Controls: []string{control.URL + "/session/mcp"}}, hostResolver{"127.0.0.1": net.ParseIP("127.0.0.1")}, nil)
	ask := func(request string) int {
		t.Helper()
		conn, err := net.Dial("tcp", p.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		code, _ := rawProxy(t, conn, bufio.NewReader(conn), request)
		return code
	}
	for _, host := range []string{"[::ffff:127.0.0.1]", "localhost"} {
		authority := host + ":" + port
		connect := ask("CONNECT " + authority + " HTTP/1.1\r\nHost: " + authority + "\r\n\r\n")
		plain := ask("GET http://" + authority + "/session/mcp HTTP/1.1\r\nHost: " + authority + "\r\n\r\n")
		if connect == http.StatusOK || plain == http.StatusOK {
			t.Fatalf("the control asked as %s was carried (CONNECT %d, plain %d)", authority, connect, plain)
		}
	}
	if accepted.Load() != 0 || reached.Load() != 0 {
		t.Fatalf("the pass-through connected to a control under another name (%d connections, %d requests)", accepted.Load(), reached.Load())
	}
}

// Two runs at once, each behind its own pass-through proxy on this server's network (two
// people's sessions): the leaf each proxy presents at the declared host verifies only under its
// own run's authority, and each proxy honors its own run's stand-in only, in both directions,
// asking nobody for the other's. Which connections each proxy serves is its own run's origin's
// answer (TestPassThroughServesOnlyTheConnectionsTheRunsOriginAdmits; the kernel's side is the
// origin's, in package sessions), so here both admit this test.
func TestTwoPassThroughRunsKeepTheirAuthoritiesAndStandInsApart(t *testing.T) {
	service := newFacturas(t, facturasHost)
	names := hostResolver{facturasHost: net.ParseIP(facturasIP)}
	carried := map[string]string{facturasIP + ":443": listenerAddress(service.Server)}
	const otherStandIn = "olivares-secret-OTHERRUN0123456789abcdefghijklmnopqrstuvwxyz"
	usesA, usesB := &secretUses{value: secretValue}, &secretUses{value: secretValue}
	doorB := facturasDoor(usesB)
	doorB.StandInSHA256 = sha256.Sum256([]byte(otherStandIn))
	a := startPassThrough(t, Policy{Secrets: []SecretDoor{facturasDoor(usesA)}}, names, carried, service.authority)
	b := startPassThrough(t, Policy{Secrets: []SecretDoor{doorB}}, names, carried, service.authority)
	type run struct {
		p       *proxy
		standIn string
		uses    *secretUses
	}
	runs := [2]run{{a, secretStandIn, usesA}, {b, otherStandIn, usesB}}

	// Each run's own stand-in, through its own proxy, gets the document.
	for i, r := range runs {
		req, _ := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/doc/42", nil)
		req.Header.Set("Authorization", "Bearer "+r.standIn)
		resp, err := passThroughClient(t, r.p).Do(req)
		if err != nil {
			t.Fatalf("run %d through its own proxy: %v", i, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || r.uses.asks() != 1 {
			t.Fatalf("run %d's own stand-in = %d after %d asks, want 200 after one", i, resp.StatusCode, r.uses.asks())
		}
	}
	for i, r := range runs {
		other := runs[1-i]
		// The other run's authority: this proxy's leaf at the declared host does not verify.
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(other.p.caPEM) {
			t.Fatal("no session CA")
		}
		transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: r.p.addr}), TLSClientConfig: &tls.Config{RootCAs: pool}}
		resp, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Get("https://" + facturasHost + "/doc/42")
		transport.CloseIdleConnections()
		if err == nil {
			_ = resp.Body.Close()
		}
		var unknown x509.UnknownAuthorityError
		if !errors.As(err, &unknown) {
			t.Fatalf("run %d's leaf verified under the other run's authority (err %v)", i, err)
		}
		// The other run's stand-in, through this run's proxy: carried as the opaque string it is.
		req, _ := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/doc/42", nil)
		req.Header.Set("Authorization", "Bearer "+other.standIn)
		resp, err = passThroughClient(t, r.p).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("the other run's stand-in through run %d's proxy = %d, want the service's 401", i, resp.StatusCode)
		}
	}
	if usesA.asks() != 1 || usesB.asks() != 1 {
		t.Fatalf("a run's secret was asked for on another run's request (%d, %d asks)", usesA.asks(), usesB.asks())
	}
	carrying := 0
	for _, r := range service.requests() {
		if r.carries(secretValue) {
			carrying++
		}
	}
	if carrying != 2 {
		t.Fatalf("the service received the value on %d requests, want the two own-run uses only", carrying)
	}
}

// brokenClientConn is a hijacked client connection whose writes fail: the client is gone.
type brokenClientConn struct {
	net.Conn
	reads  atomic.Int32
	closed atomic.Bool
}

func (c *brokenClientConn) Read([]byte) (int, error) { c.reads.Add(1); return 0, io.EOF }
func (c *brokenClientConn) Write([]byte) (int, error) {
	return 0, errors.New("the client connection is gone")
}
func (c *brokenClientConn) Close() error { c.closed.Store(true); return nil }

// hijackOnlyWriter answers Hijack with its connection, as net/http does for a CONNECT.
type hijackOnlyWriter struct {
	httptest.ResponseRecorder
	conn net.Conn
}

func (w *hijackOnlyWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

// A CONNECT whose «200 Connection Established» cannot reach its client carries nothing: the
// proxy closes both ends rather than splicing a tunnel the client never heard of.
func TestPassThroughCarriesNothingWhenTheTunnelsReplyCannotBeSent(t *testing.T) {
	t.Parallel()
	upstream, far := net.Pipe()
	defer far.Close()
	p := &proxy{
		passTransport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return upstream, nil }},
		connections:   map[*trackedConn]bool{},
	}
	client := &brokenClientConn{}
	r := httptest.NewRequest(http.MethodConnect, "http://api.example.test:443", nil)
	r.Host = "api.example.test:443"
	p.servePassThrough(&hijackOnlyWriter{conn: client}, r)
	if n := client.reads.Load(); n != 0 {
		t.Fatalf("the proxy read the client %d time(s) after its tunnel's reply failed; want a tunnel never spliced", n)
	}
	if !client.closed.Load() {
		t.Fatal("the client connection whose reply failed was left open")
	}
	if len(p.connections) != 0 {
		t.Fatalf("the upstream of a tunnel whose reply failed is still held (%d)", len(p.connections))
	}
}
