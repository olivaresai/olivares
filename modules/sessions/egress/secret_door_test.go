// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A SECRET THAT AGENTS USE STAYS IN THE SERVER.
//
// The session holds a stand-in. The proxy puts the secret in its place on a request to
// the one HTTPS address the secret declares, after it asked whether the grant still
// stands, and nowhere else. The fixture has the shape of the lab's service: `facturas` on
// a host that is not the server, with a certificate from an authority of its own, and it
// answers only to its token.
const (
	secretStandIn = "olivares-secret-STANDIN0123456789abcdefghijklmnopqrstuvwxyz"
	secretName    = "env/facturas"
	facturasHost  = "facturas.lab.example"
	facturasIP    = "93.184.216.40"
)

// What the services of these tests answer to is put together when a test runs, from plain
// words that say what it is. No line of this file holds a string that reads as a
// credential, and none of these values opens anything outside this file.
func fixtureValue(words ...string) string { return strings.Join(words, "-") }

var (
	secretValue     = fixtureValue("facturas", "answers", "to", "this", "in", "a", "test")
	replacedValue   = fixtureValue("facturas", "answers", "to", "this", "after", "the", "replacement")
	atProviderValue = fixtureValue("declared", "at", "the", "provider", "in", "a", "test")
)

// facturas is the service a secret is used at: it answers 200 with a document to its
// token and 401 to anything else, and remembers what it received.
type facturas struct {
	*upstream
	// authority is the certificate of the lab's own authority, which signed the service's.
	authority *x509.Certificate
	mu        sync.Mutex
	token     string
	echo      bool // repeat the Authorization header in an answer header
	// echoBody repeats the bearer token in the body: raw, split across two writes, then in
	// its base64 and URL-encoded forms.
	echoBody bool
	trailing string // written after the document
	encoding string // a Content-Encoding the answer says although nobody asked for it
	// gzipWhenAsked compresses the answer when the request accepts gzip, as most services do.
	gzipWhenAsked bool
	// breakOff starts the answer and closes the connection mid-body (breakingOff).
	breakOff bool
}

func newFacturas(t *testing.T, host string) *facturas {
	t.Helper()
	f := &facturas{upstream: &upstream{}, token: secretValue}
	f.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.upstream.mu.Lock()
		f.seen = append(f.seen, seenRequest{header: r.Header.Clone(), url: r.URL.String()})
		f.upstream.mu.Unlock()
		f.mu.Lock()
		token, echo, echoBody, trailing, encoding, gzipWhenAsked, breakOff := f.token, f.echo, f.echoBody, f.trailing, f.encoding, f.gzipWhenAsked, f.breakOff
		f.mu.Unlock()
		if echo {
			w.Header().Set("X-Received-Authorization", r.Header.Get("Authorization"))
		}
		// A scheme's name has no letter case (RFC 9110, 11.1).
		scheme, bearer, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if (!strings.EqualFold(scheme, "bearer") || bearer != token) && r.Header.Get("X-Api-Key") != token {
			http.Error(w, "unknown token", http.StatusUnauthorized)
			return
		}
		if breakOff {
			breakingOff(t).ServeHTTP(w, r)
			return
		}
		if encoding != "" {
			w.Header().Set("Content-Encoding", encoding)
		}
		if gzipWhenAsked && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzip.NewWriter(w)
			_, _ = io.WriteString(zw, "invoice 2026-0042\nreceived: "+bearer+"\n")
			_ = zw.Close()
			return
		}
		_, _ = io.WriteString(w, "invoice 2026-0042\n")
		if echoBody {
			half := len(bearer) / 2
			_, _ = io.WriteString(w, "received: "+bearer[:half])
			_ = http.NewResponseController(w).Flush()
			_, _ = io.WriteString(w, bearer[half:]+"\n")
			_, _ = io.WriteString(w, "base64: "+base64.StdEncoding.EncodeToString([]byte(bearer))+"\n")
			_, _ = io.WriteString(w, "base64url: "+base64.RawURLEncoding.EncodeToString([]byte(bearer))+"\n")
			_, _ = io.WriteString(w, "url: "+url.QueryEscape(bearer)+"\n")
		}
		_, _ = io.WriteString(w, trailing)
	}))
	authorityKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	authority := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Lab authority"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	authorityDER, err := x509.CreateCertificate(rand.Reader, authority, authority, &authorityKey.PublicKey, authorityKey)
	if err != nil {
		t.Fatal(err)
	}
	if f.authority, err = x509.ParseCertificate(authorityDER); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, f.authority, &key.PublicKey, authorityKey)
	if err != nil {
		t.Fatal(err)
	}
	f.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	f.StartTLS()
	t.Cleanup(f.Close)
	return f
}

func (f *facturas) set(change func(*facturas)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// secretUses is the question the proxy asks at each use: it answers the value the store
// holds now, or the sentence that says why this request gets none, and counts the asks.
type secretUses struct {
	mu      sync.Mutex
	value   string
	refusal string
	asked   int
}

func (u *secretUses) use(context.Context) ([]byte, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.asked++
	if u.refusal != "" {
		return nil, u.refusal
	}
	return []byte(u.value), ""
}

func (u *secretUses) set(value, refusal string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.value, u.refusal = value, refusal
}

func (u *secretUses) asks() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.asked
}

func facturasDoor(uses *secretUses) SecretDoor {
	return SecretDoor{Name: secretName, Address: "https://" + facturasHost, StandInSHA256: sha256.Sum256([]byte(secretStandIn)), Use: uses.use}
}

// startSecretProxy starts the proxy of a session whose launcher was granted the secret.
// names is where each name of the policy resolves, and carried says which listener stands
// behind each resolved address: the service is on another host than the server, so its
// address is not one of this machine's and the test carries the connection to the fixture.
// trusted is what the server's trust store holds beside the system's roots; nil leaves it
// as the server has it.
func startSecretProxy(t *testing.T, policy Policy, names hostResolver, carried map[string]string, trusted ...*x509.Certificate) *proxy {
	t.Helper()
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	opts := []proxyOption{withCredential(policy)}
	if policy.OnTLSError != nil {
		opts = append(opts, func(p *proxy) { p.onTLSError = policy.OnTLSError })
	}
	p, err := startProxyWithDialer(context.Background(), ds, names, func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
		if to, ok := carried[address]; ok {
			address = to
		}
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
	}, opts...)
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

// sessionRequest is a request as the agent's tool makes it: through the session proxy,
// trusting the session's own authority and nothing else.
func sessionRequest(t *testing.T, p *proxy, method, target string, header http.Header) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	resp, err := proxyClient(t, p).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, string(body), resp.Header
}

func bearer(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }

// listenerAddress is host:port of a fixture.
func listenerAddress(s *httptest.Server) string { return s.Listener.Addr().String() }

// The agent's request reaches the declared address with the secret the server added, and
// the agent's side of it carried only the stand-in.
func TestSecretStandInIsSwappedOnlyAtItsAddress(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	seen := &refusals{}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}, OnRefusal: seen.add}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)

	for _, tc := range []struct {
		name   string
		header http.Header
		want   func(seenRequest) bool
	}{
		{"bearer", bearer(secretStandIn), func(r seenRequest) bool { return r.header.Get("Authorization") == "Bearer "+secretValue }},
		{"lower-case bearer", http.Header{"Authorization": {"bearer " + secretStandIn}}, func(r seenRequest) bool { return r.header.Get("Authorization") == "bearer "+secretValue }},
		{"a header's whole value", http.Header{"X-Api-Key": {secretStandIn}}, func(r seenRequest) bool { return r.header.Get("X-Api-Key") == secretValue }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(service.requests())
			code, body, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc/42", tc.header)
			if code != http.StatusOK || !strings.Contains(body, "invoice 2026-0042") {
				t.Fatalf("the agent's request to the service = %d %q, want the document", code, body)
			}
			got := service.requests()
			if len(got) != before+1 {
				t.Fatalf("the service received %d requests, want 1", len(got)-before)
			}
			if last := got[len(got)-1]; !tc.want(last) || last.carries(secretStandIn) {
				t.Fatal("the service did not receive the secret in place of the stand-in")
			}
		})
	}
	// A request with no stand-in is forwarded as it came, and nobody is asked.
	asked := uses.asks()
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/health", nil); code != http.StatusUnauthorized {
		t.Fatalf("a request with no stand-in = %d, want the service's own 401", code)
	}
	if last := service.requests()[len(service.requests())-1]; last.carries(secretValue) {
		t.Fatal("the secret was added to a request that carried no stand-in")
	}
	if uses.asks() != asked {
		t.Fatal("a request that carried no stand-in asked for the secret")
	}
	if len(seen.all()) != 0 {
		t.Fatalf("a served use was reported as a refusal: %v", seen.all())
	}
}

// The stand-in gets the secret at the declared address only. Sent to the session's
// provider, to another host of the session, or in a URL, it is refused before anything is
// forwarded, reported once without the stand-in, and nobody is asked for the value.
func TestSecretStandInElsewhereIsRefused(t *testing.T) {
	service := newFacturas(t, facturasHost)
	provider, registry := newFacturas(t, "api.provider.example"), newFacturas(t, "registry.example")
	uses := &secretUses{value: secretValue}
	seen := &refusals{}
	policy := Policy{
		Providers: []string{"https://api.provider.example", "https://registry.example"}, Secrets: []SecretDoor{facturasDoor(uses)},
		OnRefusal: seen.add,
	}
	p := startSecretProxy(t, policy,
		hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30"), "registry.example": net.ParseIP("93.184.216.31")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server), "93.184.216.30:443": listenerAddress(provider.Server), "93.184.216.31:443": listenerAddress(registry.Server)},
		service.authority, provider.authority, registry.authority)

	for _, tc := range []struct {
		name, target string
		header       http.Header
		host, where  string
	}{
		{"to the session's provider", "https://api.provider.example/v1/messages", bearer(secretStandIn), "api.provider.example", "header"},
		{"to another host of the session", "https://registry.example/pkg", http.Header{"X-Api-Key": {secretStandIn}}, "registry.example", "header"},
		{"in the query of its own address", "https://" + facturasHost + "/doc?token=" + secretStandIn, nil, facturasHost, "URL"},
		{"in the path of its own address", "https://" + facturasHost + "/doc/" + secretStandIn, nil, facturasHost, "URL"},
		{"in a URL of another host", "https://registry.example/pkg?t=" + secretStandIn, nil, "registry.example", "URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body, _ := sessionRequest(t, p, http.MethodGet, tc.target, tc.header)
			if code != http.StatusForbidden || strings.Contains(body, secretStandIn) || strings.Contains(body, secretValue) {
				t.Fatalf("the stand-in %s = %d %q, want 403 with neither the stand-in nor the secret", tc.name, code, body)
			}
			want := Refusal{Host: tc.host, Header: tc.where, Token: true, Secret: secretName}
			if !slices.Contains(seen.all(), want) {
				t.Fatalf("the refusal was not reported as %+v: %v", want, seen.all())
			}
			// Told once: a loop of refused requests is one finding.
			sessionRequest(t, p, http.MethodGet, tc.target, tc.header)
			count := 0
			for _, r := range seen.all() {
				if r == want {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("the refusal %s was reported %d times, want once", tc.name, count)
			}
		})
	}
	for name, u := range map[string]*upstream{"the service": service.upstream, "the provider": provider.upstream, "the other host": registry.upstream} {
		for _, r := range u.requests() {
			if r.carries(secretStandIn) || r.carries(secretValue) {
				t.Fatalf("%s received a refused request", name)
			}
		}
	}
	if uses.asks() != 0 {
		t.Fatalf("a refused request asked for the secret %d times", uses.asks())
	}
	// A host the session does not reach at all answers as it did before, and is told to
	// the policy's owner as a destination, never as a credential.
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "http://elsewhere.example:8080/", bearer(secretStandIn)); code != http.StatusForbidden {
		t.Fatalf("a host the session does not reach = %d, want 403", code)
	}
	// TRACE repeats the request in its answer: with the stand-in it is never forwarded.
	if code, _, _ := sessionRequest(t, p, http.MethodTrace, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusForbidden {
		t.Fatalf("TRACE with the stand-in = %d, want 403", code)
	}
}

// The provider key keeps its own entry: a secret's address never receives the key or the
// session's token, and the provider's endpoint never receives a secret, even when the
// administrator declared the provider's own address for one.
func TestProviderKeyAndSecretNeverCross(t *testing.T) {
	service := newFacturas(t, facturasHost)
	provider := newFacturas(t, "api.provider.example")
	provider.set(func(f *facturas) { f.token = heldKey })
	uses, atProvider := &secretUses{value: secretValue}, &secretUses{value: atProviderValue}
	const otherStandIn = "olivares-secret-OTHER0123456789abcdefghijklmnopqrstuvwxyzAB"
	seen := &refusals{}
	policy := swapPolicy([]string{"https://api.provider.example"}, seen)
	policy.Secrets = []SecretDoor{facturasDoor(uses),
		{Name: "env/at-provider", Address: "https://api.provider.example", StandInSHA256: sha256.Sum256([]byte(otherStandIn)), Use: atProvider.use}}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server), "93.184.216.30:443": listenerAddress(provider.Server)},
		service.authority, provider.authority)

	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(sessionToken)); code != http.StatusForbidden {
		t.Fatalf("the session's token to the secret's address = %d, want 403", code)
	}
	if code, _, _ := sessionRequest(t, p, http.MethodPost, "https://api.provider.example/v1/messages", bearer(otherStandIn)); code != http.StatusForbidden {
		t.Fatalf("a secret declared at the provider's address = %d, want 403", code)
	}
	// Both in their own place still work, in one session.
	if code, _, _ := sessionRequest(t, p, http.MethodPost, "https://api.provider.example/v1/messages", http.Header{"X-Api-Key": {sessionToken}}); code != http.StatusOK {
		t.Fatalf("the session's token on the provider = %d, want 200", code)
	}
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusOK {
		t.Fatalf("the stand-in on the secret's address = %d, want 200", code)
	}
	for _, r := range service.requests() {
		if r.carries(heldKey) || r.carries(sessionToken) {
			t.Fatal("the secret's address received the provider key or the session's token")
		}
	}
	for _, r := range provider.requests() {
		if r.carries(secretValue) || r.carries(atProviderValue) || r.carries(secretStandIn) || r.carries(otherStandIn) {
			t.Fatal("the provider's endpoint received a secret or its stand-in")
		}
	}
	if atProvider.asks() != 0 {
		t.Fatal("the secret declared at the provider's address was asked for")
	}
}

// A request to the secret's address that carries the stand-in beside the session's token
// (what the session holds in place of the provider key) is refused before anybody is
// asked for the value: the token reaches no host but the provider, and this one request
// is reported once, as the token's refusal (GUARDRAILS check 29).
func TestStandInBesideTheSessionTokenIsRefusedAtTheSecretsAddress(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	seen := &refusals{}
	policy := swapPolicy([]string{"https://api.provider.example"}, seen)
	policy.Secrets = []SecretDoor{facturasDoor(uses)}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)

	for _, tc := range []struct {
		name, target string
		header       http.Header
	}{
		{"the token in another header", "https://" + facturasHost + "/doc", http.Header{"Authorization": {"Bearer " + secretStandIn}, "X-Api-Key": {sessionToken}}},
		{"the token in a header of its own name", "https://" + facturasHost + "/doc", http.Header{"X-Api-Key": {secretStandIn}, "X-Session": {sessionToken}}},
		{"the token in the URL", "https://" + facturasHost + "/doc?" + credentialQuery + "=" + sessionToken, bearer(secretStandIn)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Twice: the second is refused the same way.
			for range 2 {
				if code, _, _ := sessionRequest(t, p, http.MethodGet, tc.target, tc.header); code != http.StatusForbidden {
					t.Fatalf("the stand-in beside the session's token at the secret's address = %d, want 403", code)
				}
			}
		})
	}
	// Reported once per host and place, as the token's refusal with no secret: the two
	// header cases are one finding, the URL case another.
	if got, want := seen.all(), []Refusal{{Host: facturasHost, Header: "header", Token: true}, {Host: facturasHost, Header: "URL", Token: true}}; !slices.Equal(got, want) {
		t.Fatalf("the refusals were reported as %+v, want %+v", got, want)
	}
	if n := len(service.requests()); n != 0 {
		t.Fatalf("the secret's address received %d requests, want none", n)
	}
	if uses.asks() != 0 {
		t.Fatalf("a refused request asked for the secret %d times", uses.asks())
	}
	// The stand-in alone is still served there, and the token alone still on the provider's
	// side only: the refusal is about the two together.
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusOK {
		t.Fatalf("the stand-in alone at the secret's address = %d, want 200", code)
	}
	for _, r := range service.requests() {
		if r.carries(sessionToken) || r.carries(heldKey) {
			t.Fatal("the secret's address received the session's token or the provider key")
		}
	}
}

// A stand-in means nothing once its session's proxy is gone: the proxy's socket answers
// no request, nobody is asked for the value, the service receives nothing, and the guard
// keeps no entry (GUARDRAILS check 28, «after the run ended»).
func TestStandInGetsNoAnswerAfterTheProxyClosed(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	policy := swapPolicy([]string{"https://api.provider.example"}, &refusals{})
	policy.Secrets = []SecretDoor{facturasDoor(uses)}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusOK {
		t.Fatalf("the stand-in while the session runs = %d, want 200", code)
	}
	asked, received := uses.asks(), len(service.requests())

	p.close()
	if doors := p.guard.doors(); len(doors) != 0 {
		t.Fatalf("the closed proxy's guard still holds %d secret entries", len(doors))
	}
	if _, held := p.guard.heldKey(); held {
		t.Fatal("the closed proxy's guard still holds the provider key")
	}
	req, err := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/doc", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secretStandIn)
	if resp, err := proxyClient(t, p).Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("the stand-in through the closed proxy got an answer: %d", resp.StatusCode)
	}
	if uses.asks() != asked {
		t.Fatal("a request after the proxy closed asked for the secret")
	}
	if len(service.requests()) != received {
		t.Fatal("the service received a request after the proxy closed")
	}
}

// A service that repeats the credential in its answer does not hand the secret to the
// session (journey 9 refusal E-R3). Wherever the answer carries the value the proxy
// added, in a header or in the body, raw, base64 or URL-encoded, and also across two writes
// of the service, the session reads the stand-in in the same form. What does not carry the
// value comes through unchanged, a last line that begins like the value included. An answer
// in an encoding nobody asked for cannot be read for the value, so the session gets 502.
func TestAnswerCarryingASecretIsReplaced(t *testing.T) {
	// A value that URL-encoding changes, so that each form is its own.
	value := fixtureValue("facturas", "answers/to", "this+in", "a test")
	service := newFacturas(t, facturasHost)
	service.set(func(f *facturas) {
		f.token, f.echo, f.echoBody, f.trailing = value, true, true, "end "+value[:12]
	})
	uses := &secretUses{value: value}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	forms := func(s string) []string {
		return []string{s, base64.StdEncoding.EncodeToString([]byte(s)), base64.RawURLEncoding.EncodeToString([]byte(s)), url.QueryEscape(s)}
	}
	carries := func(text string) bool {
		return slices.ContainsFunc(forms(value), func(form string) bool { return strings.Contains(text, form) })
	}

	code, body, header := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn))
	want := "invoice 2026-0042\n" +
		"received: " + secretStandIn + "\n" +
		"base64: " + base64.StdEncoding.EncodeToString([]byte(secretStandIn)) + "\n" +
		"base64url: " + base64.RawURLEncoding.EncodeToString([]byte(secretStandIn)) + "\n" +
		"url: " + url.QueryEscape(secretStandIn) + "\n" +
		"end " + value[:12]
	if code != http.StatusOK || body != want {
		t.Fatalf("an answer that echoes the secret = %d %q, want 200 %q", code, body, want)
	}
	if got := header.Get("X-Received-Authorization"); got != "Bearer "+secretStandIn {
		t.Fatalf("the echoed header = %q, want the stand-in in place of the secret", got)
	}
	for name, values := range header {
		if carries(name + ": " + strings.Join(values, " ")) {
			t.Fatalf("the session received the secret in the answer's %s header", name)
		}
	}
	if carries(body) {
		t.Fatalf("the session received the secret in the body: %q", body)
	}

	// An answer the server cannot read for the value is not handed on.
	service.set(func(f *facturas) { f.encoding = "br" })
	code, body, _ = sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn))
	if code != http.StatusBadGateway || !strings.Contains(body, "encoded") || carries(body) || strings.Contains(body, "invoice") {
		t.Fatalf("an answer in an encoding nobody asked for = %d %q, want 502 that says why and none of the answer", code, body)
	}
}

// A session whose client asks for a compressed answer (Python requests and most HTTP clients send
// Accept-Encoding by default) gets the document, with the stand-in in place of the echoed
// value: the server asks the service for gzip itself and reads the answer, rather than
// refusing it as unreadable.
func TestAnswerToASessionThatAsksForGzipIsReadAndHandedOn(t *testing.T) {
	value := fixtureValue("facturas", "gzip", "answers")
	service := newFacturas(t, facturasHost)
	service.set(func(f *facturas) { f.token, f.gzipWhenAsked = value, true })
	uses := &secretUses{value: value}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	header := bearer(secretStandIn)
	header.Set("Accept-Encoding", "gzip")
	code, body, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", header)
	want := "invoice 2026-0042\nreceived: " + secretStandIn + "\n"
	if code != http.StatusOK || body != want {
		t.Fatalf("an answer the session asked for in gzip = %d %q, want 200 %q", code, body, want)
	}
}

// The scrubber finds a form wherever the body is cut into pieces, hands on at once a piece
// whose end cannot begin a form, and hands a body that holds no form on as it came.
func TestAnswerScrubberFindsAFormWhereverTheBodyIsCut(t *testing.T) {
	value := fixtureValue("facturas", "answers/to", "this+in", "a test")
	// The unpadded base64 is the start of the padded one; the body ends in it, and before
	// that in the first letters of the value.
	body := "head " + value + " mid " + base64.StdEncoding.EncodeToString([]byte(value)) + " path " + url.PathEscape(value) +
		" tail " + value[:7] + " last " + base64.RawStdEncoding.EncodeToString([]byte(value))
	want := "head " + secretStandIn + " mid " + base64.StdEncoding.EncodeToString([]byte(secretStandIn)) + " path " + url.PathEscape(secretStandIn) +
		" tail " + value[:7] + " last " + base64.RawStdEncoding.EncodeToString([]byte(secretStandIn))
	for first := 0; first <= len(body); first++ {
		for second := first; second <= len(body); second++ {
			s := newAnswerScrubber(answerForms(value, secretStandIn))
			got := string(s.next([]byte(body[:first]))) + string(s.next([]byte(body[first:second]))) + string(s.next([]byte(body[second:]))) + string(s.end())
			if got != want {
				t.Fatalf("cut at %d and %d: %q, want %q", first, second, got, want)
			}
		}
	}
	plain := "invoice 2026-0042\n"
	s := newAnswerScrubber(answerForms(value, secretStandIn))
	if got := string(s.next([]byte(plain))); got != plain {
		t.Fatalf("a piece that holds no form = %q, want it handed on at once as it came", got)
	}
	if rest := s.end(); len(rest) != 0 {
		t.Fatalf("the scrubber held %q of a piece that could begin no form", rest)
	}
}

// The grant is asked at every use. When it has ended, the next request gets the sentence
// that says why and nothing reaches the service; a stopped grant that stands again serves
// again, with nothing changed in the session.
func TestEndedGrantRefusesTheNextUseAndSaysWhy(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	get := func() (int, string) {
		code, body, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn))
		return code, body
	}
	if code, _ := get(); code != http.StatusOK {
		t.Fatalf("the first use = %d, want 200", code)
	}
	const sentence = "env/facturas is no longer granted to the person who started this session, so the server did not add it to this request."
	uses.set("", sentence)
	code, body := get()
	if code != http.StatusForbidden || strings.TrimSpace(body) != sentence {
		t.Fatalf("a use after the grant ended = %d %q, want 403 with the sentence", code, body)
	}
	if n := len(service.requests()); n != 1 {
		t.Fatalf("the service received %d requests, want only the one before the grant ended", n)
	}
	if uses.asks() != 2 {
		t.Fatalf("the grant was asked %d times for two uses, want once each", uses.asks())
	}
	uses.set(secretValue, "")
	if code, _ := get(); code != http.StatusOK {
		t.Fatalf("a use after the grant stood again = %d, want 200", code)
	}
	// A door with nobody to ask, or one that is answered no value, refuses too.
	uses.set("", "")
	if code, body := get(); code != http.StatusForbidden || strings.Contains(body, secretStandIn) {
		t.Fatalf("a use with no value to add = %d %q, want 403", code, body)
	}
}

// IT replaces the secret in one place: the next request of a running session carries the
// new value, and the session still holds the same stand-in.
func TestReplacedSecretIsUsedAtTheNextRequest(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusOK {
		t.Fatalf("before the replacement = %d, want 200", code)
	}
	service.set(func(f *facturas) { f.token = replacedValue })
	uses.set(replacedValue, "")
	if code, _, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusOK {
		t.Fatalf("after the replacement = %d, want 200 with the new value", code)
	}
	got := service.requests()
	if len(got) != 2 || got[0].header.Get("Authorization") != "Bearer "+secretValue || got[1].header.Get("Authorization") != "Bearer "+replacedValue {
		t.Fatal("the service did not receive the first value, then the replaced one")
	}
}

// The address is checked again on the addresses the proxy pins when the session starts,
// whatever a registration accepted: one that resolves to this server, to loopback, to a
// link-local address or to nothing is not a destination of the session, and the launch
// does not fail for it.
func TestSecretAddressThatResolvesToThisServerIsLeftOut(t *testing.T) {
	own := net.ParseIP("127.0.0.1")
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			if n, ok := addr.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				own = n.IP
				break
			}
		}
	}
	door := func(name, host string, uses *secretUses) SecretDoor {
		return SecretDoor{Name: name, Address: "https://" + host, StandInSHA256: sha256.Sum256([]byte(secretStandIn + name)), Use: uses.use}
	}
	uses := &secretUses{value: secretValue}
	policy := Policy{
		Providers: []string{"https://api.provider.example", "https://registry.example"},
		Secrets: []SecretDoor{
			door("env/loop", "loop.example", uses), door("env/own", "own.example", uses), door("env/meta", "meta.example", uses),
			door("env/gone", "gone.example", uses), door("env/literal", "127.0.0.1:8443", uses), door("env/localhost", "localhost", uses),
			door("env/registry", "registry.example", uses), door("env/ok", facturasHost, uses),
			{Name: "env/plain", Address: "http://plain.example", StandInSHA256: sha256.Sum256([]byte("plain")), Use: uses.use},
			{Name: "env/path", Address: "https://path.example/api", StandInSHA256: sha256.Sum256([]byte("path")), Use: uses.use},
		},
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatalf("a secret's address failed the launch: %v", err)
	}
	p, err := startProxyWithResolver(context.Background(), ds, hostResolver{
		"api.provider.example": net.ParseIP("93.184.216.30"), "registry.example": net.ParseIP("127.0.0.1"),
		"loop.example": net.ParseIP("127.0.0.1"), "own.example": own, "meta.example": net.ParseIP("169.254.169.254"),
		facturasHost: net.ParseIP(facturasIP),
	}, withCredential(policy))
	if err != nil {
		t.Fatalf("a refused secret address failed the launch: %v", err)
	}
	defer p.close()
	var secretAt []string
	for _, d := range p.destinations {
		if d.secret {
			secretAt = append(secretAt, d.address())
		}
		if slices.Contains([]string{"loop.example", "own.example", "meta.example", "gone.example", "127.0.0.1", "localhost", "plain.example", "path.example"}, d.host) {
			t.Fatalf("a refused secret address became a destination of the session: %+v", d)
		}
	}
	if want := []string{facturasHost + ":443"}; !slices.Equal(secretAt, want) {
		t.Fatalf("the secret is added at %v, want only %v", secretAt, want)
	}
	// The other host of the session that resolves to loopback stays a destination, as it
	// was, and takes no secret.
	if !slices.ContainsFunc(p.destinations, func(d destination) bool { return d.host == "registry.example" && !d.secret }) {
		t.Fatalf("the session lost a destination it had, or a loopback one takes a secret: %+v", p.destinations)
	}
	// More addresses than a session may hold refuse the launch: nothing is dropped silently.
	many := Policy{Providers: []string{"https://api.provider.example"}}
	for i := 0; i <= MaxSecretDoors; i++ {
		many.Secrets = append(many.Secrets, door("env/n", "s"+strings.Repeat("x", i+1)+".example", uses))
	}
	if _, err := destinations(many); err == nil {
		t.Fatalf("%d secret addresses were admitted, over the bound of %d", len(many.Secrets), MaxSecretDoors)
	}
}

// The helper that bridges the session's network receives the policy in its arguments. A
// secret's entry is not in it: not the stand-in's digest, not the address, not the name.
func TestSecretEntriesStayOutOfTheHelperArguments(t *testing.T) {
	uses := &secretUses{value: secretValue}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(secretStandIn))
	for _, text := range []string{secretStandIn, secretValue, secretName, facturasHost, hex.EncodeToString(digest[:]),
		base64.StdEncoding.EncodeToString(digest[:]), base64.RawURLEncoding.EncodeToString(digest[:])} {
		if strings.Contains(string(raw), text) {
			t.Fatalf("the policy's JSON holds %q: %s", text, raw)
		}
	}
	if uses.asks() != 0 {
		t.Fatal("writing the policy asked for the secret")
	}
}

// The proxy checks the service's certificate against the authorities the server trusts. A
// service whose authority the server does not hold gets no byte of the secret, and the
// agent reads why and what an administrator does.
func TestServiceTheServerDoesNotTrustGetsNoSecretAndSaysWhy(t *testing.T) {
	service := newFacturas(t, facturasHost)
	uses := &secretUses{value: secretValue}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	// The server's trust store is left as it is: it does not hold the lab's authority.
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)})
	code, body, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn))
	if code != http.StatusBadGateway || !strings.Contains(body, "does not trust the certificate of "+facturasHost) || !strings.Contains(body, "trust store") {
		t.Fatalf("a service the server does not trust = %d %q, want 502 with the reason and what an administrator does", code, body)
	}
	if strings.Contains(body, secretValue) || strings.Contains(body, secretStandIn) {
		t.Fatalf("the answer carries the secret or the stand-in: %q", body)
	}
	if n := len(service.requests()); n != 0 {
		t.Fatalf("the service received %d requests over a connection the server did not trust", n)
	}
	// The same service under a name its certificate does not carry is not trusted either.
	other := newFacturas(t, "other.lab.example")
	p = startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(other.Server)}, other.authority)
	if code, body, _ := sessionRequest(t, p, http.MethodGet, "https://"+facturasHost+"/doc", bearer(secretStandIn)); code != http.StatusBadGateway || !strings.Contains(body, "does not trust the certificate") {
		t.Fatalf("a certificate for another name = %d %q, want 502 with the reason", code, body)
	}
	if n := len(other.requests()); n != 0 {
		t.Fatalf("the service received %d requests under a name its certificate does not carry", n)
	}
}

// A session with no granted secret and no pinned key has no guard at all, as before.
func TestSessionWithNoSecretHasNoGuard(t *testing.T) {
	policy := Policy{Providers: []string{"https://api.provider.example"}}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxyWithResolver(context.Background(), ds, hostResolver{"api.provider.example": net.ParseIP("93.184.216.30")}, withCredential(policy))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if p.guard != nil {
		t.Fatal("a session with no secret and no pinned key got a credential guard")
	}
}

// newIPFacturas starts a TLS test service whose leaf certificate carries an IP SAN for ip,
// matching a private-network HTTPS endpoint such as https://10.254.205.20:18443.
func newIPFacturas(t *testing.T, ip string) *facturas {
	t.Helper()
	parsed := net.ParseIP(ip)
	if parsed == nil {
		t.Fatalf("invalid fixture IP %q", ip)
	}
	f := &facturas{upstream: &upstream{}, token: secretValue}
	f.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.upstream.mu.Lock()
		f.seen = append(f.seen, seenRequest{header: r.Header.Clone(), url: r.URL.String()})
		f.upstream.mu.Unlock()
		scheme, bearerTok, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "bearer") || bearerTok != f.token {
			http.Error(w, "unknown token", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "invoice-ok\n")
	}))
	authorityKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	authority := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Lab IP authority"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	authorityDER, err := x509.CreateCertificate(rand.Reader, authority, authority, &authorityKey.PublicKey, authorityKey)
	if err != nil {
		t.Fatal(err)
	}
	if f.authority, err = x509.ParseCertificate(authorityDER); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: ip}, IPAddresses: []net.IP{parsed},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, f.authority, &key.PublicKey, authorityKey)
	if err != nil {
		t.Fatal(err)
	}
	f.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	f.StartTLS()
	t.Cleanup(f.Close)
	return f
}

// Regression test: a secret registered at a private-network HTTPS IP:port
// surfaces an explicit 502 trust-store error and invokes both SecretDoor.OnTLSError and
// Policy.OnTLSError when the upstream certificate is untrusted (both with and without the
// stand-in header, never leaking the secret or stand-in), and delivers the real secret once
// the server trusts the service's CA.
func TestPrivateNetworkSecretTargetUntrustedAndTrustedTLS(t *testing.T) {
	const targetIP = "10.254.205.20"
	const targetAddr = "https://" + targetIP + ":18443"
	service := newIPFacturas(t, targetIP)
	uses := &secretUses{value: secretValue}

	var mu sync.Mutex
	var doorEvents, policyEvents []string
	record := func(dst *[]string) func(host, detail string) {
		return func(host, detail string) {
			mu.Lock()
			*dst = append(*dst, host+"|"+detail)
			mu.Unlock()
		}
	}

	door := SecretDoor{
		Name:          secretName,
		Address:       targetAddr,
		StandInSHA256: sha256.Sum256([]byte(secretStandIn)),
		Use:           uses.use,
		OnTLSError:    record(&doorEvents),
	}
	policy := Policy{
		Providers:  []string{"https://api.provider.example"},
		Secrets:    []SecretDoor{door},
		OnTLSError: record(&policyEvents),
	}
	names := hostResolver{
		"api.provider.example": net.ParseIP("93.184.216.30"),
		targetIP:               net.ParseIP(targetIP),
	}
	carried := map[string]string{targetIP + ":18443": listenerAddress(service.Server)}

	// 1. Untrusted upstream cert with stand-in header: 502 + explicit trust-store message + callbacks.
	untrustedProxy := startSecretProxy(t, policy, names, carried)
	code, body, _ := sessionRequest(t, untrustedProxy, http.MethodGet, targetAddr+"/v1/invoices", bearer(secretStandIn))
	if code != http.StatusBadGateway || !strings.Contains(body, "does not trust the certificate of "+targetIP) || !strings.Contains(body, "trust store") {
		t.Fatalf("untrusted secret request = %d %q, want 502 with trust-store diagnostic", code, body)
	}
	if strings.Contains(body, secretValue) || strings.Contains(body, secretStandIn) {
		t.Fatalf("untrusted secret response leaked value or stand-in: %q", body)
	}
	if len(service.requests()) != 0 {
		t.Fatalf("untrusted upstream received %d requests, want 0", len(service.requests()))
	}
	mu.Lock()
	gotDoor, gotPolicy := slices.Clone(doorEvents), slices.Clone(policyEvents)
	doorEvents, policyEvents = nil, nil
	mu.Unlock()
	if len(gotDoor) != 1 || !strings.Contains(gotDoor[0], targetIP+"|unknown certificate authority") {
		t.Fatalf("SecretDoor.OnTLSError = %v, want 1 unknown certificate authority event for %s", gotDoor, targetIP)
	}
	if len(gotPolicy) != 1 || !strings.Contains(gotPolicy[0], targetIP+"|unknown certificate authority") {
		t.Fatalf("Policy.OnTLSError = %v, want 1 unknown certificate authority event for %s", gotPolicy, targetIP)
	}

	// 2. Untrusted upstream cert WITHOUT stand-in header on the secret's destination: still 502 + callbacks.
	code, body, _ = sessionRequest(t, untrustedProxy, http.MethodGet, targetAddr+"/health", nil)
	if code != http.StatusBadGateway || !strings.Contains(body, "does not trust the certificate of "+targetIP) {
		t.Fatalf("untrusted non-stand-in request to secret destination = %d %q, want 502 with trust-store diagnostic", code, body)
	}
	mu.Lock()
	gotDoor, gotPolicy = slices.Clone(doorEvents), slices.Clone(policyEvents)
	doorEvents, policyEvents = nil, nil
	mu.Unlock()
	if len(gotDoor) != 1 || len(gotPolicy) != 1 {
		t.Fatalf("non-stand-in untrusted callbacks: door=%v policy=%v, want 1 each", gotDoor, gotPolicy)
	}

	// 3. Trusted CA: 200 OK, real secret injected, zero TLS errors.
	trustedProxy := startSecretProxy(t, policy, names, carried, service.authority)
	code, body, _ = sessionRequest(t, trustedProxy, http.MethodGet, targetAddr+"/v1/invoices", bearer(secretStandIn))
	if code != http.StatusOK || !strings.Contains(body, "invoice-ok") {
		t.Fatalf("trusted secret request = %d %q, want 200 invoice-ok", code, body)
	}
	if len(service.requests()) != 1 {
		t.Fatalf("trusted upstream received %d requests, want 1", len(service.requests()))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(doorEvents) != 0 || len(policyEvents) != 0 {
		t.Fatalf("trusted request emitted TLS errors: door=%v policy=%v", doorEvents, policyEvents)
	}
}
