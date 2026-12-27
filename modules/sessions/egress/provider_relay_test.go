// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// providerHost is the provider's name in these tests: one httptest's certificate is valid for, and
// which only the server's resolver knows.
const providerHost = "example.com"

// relayedSession is a session on another node: the proxy its server keeps for its provider, the
// policy and the proxy of its node, and the tool there.
type relayedSession struct {
	relay  *proxy
	policy Policy
	node   *proxy
	tool   *http.Client
}

// relaySession starts policy's session on another node, where names resolves what the node reaches
// itself. Every provider of policy is relayed unless it says otherwise.
func relaySession(t *testing.T, policy Policy, provider *httptest.Server, names hostResolver) *relayedSession {
	t.Helper()
	if policy.Relayed == nil {
		policy.Relayed = slices.Concat(policy.Providers, policy.PublicProviders)
	}
	relay, err := startRelay(t.Context(), policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(relay.close)
	if provider != nil && provider.TLS != nil {
		roots := x509.NewCertPool()
		roots.AddCert(provider.Certificate())
		relay.transport.TLSClientConfig.RootCAs = roots
	}
	s := &relayedSession{relay: relay, policy: relayedPolicy(policy, relay)}
	s.policy.Resolver = names
	ds, err := destinations(s.policy)
	if err != nil {
		t.Fatal(err)
	}
	if s.node, err = startPolicyProxy(t.Context(), s.policy, ds, withCredential(s.policy), withOpenNetwork(true)); err != nil {
		t.Fatalf("the node's proxy did not start: %v", err)
	}
	t.Cleanup(s.node.close)
	s.tool = proxyClient(t, s.node)
	s.tool.Timeout = testHangBound
	return s
}

// namedProvider is a provider served by handler under providerHost, over TLS or not, its URL and
// the server's resolver.
func namedProvider(t *testing.T, scheme string, handler http.Handler) (*httptest.Server, string, hostResolver) {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	if scheme == "https" {
		server.StartTLS()
	} else {
		server.Start()
	}
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return server, scheme + "://" + net.JoinHostPort(providerHost, port), hostResolver{providerHost: net.ParseIP("127.0.0.1")}
}

func post(t *testing.T, client *http.Client, target, body string, header http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("POST %s: reading the answer: %v", target, err)
	}
	return resp.StatusCode, string(answer)
}

// A session on another node runs on the organization's key without its node ever having it: the
// provider gets the key and exactly the request the tool made, the policy that crosses to the node
// holds neither the key nor its digest, and an answer that repeats the key reaches the tool with
// the session's token in its place.
func TestARelayedSessionReachesItsProviderOnAKeyItsNodeNeverHolds(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			type got struct{ host, uri, key, body string }
			var mu sync.Mutex
			var reached []got
			provider, address, names := namedProvider(t, scheme, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				reached = append(reached, got{r.Host, r.RequestURI, r.Header.Get("X-Api-Key"), string(body)})
				mu.Unlock()
				_, _ = io.WriteString(w, "your key is "+r.Header.Get("X-Api-Key"))
			}))
			seen := &refusals{}
			policy := swapPolicy([]string{address}, seen)
			policy.Resolver = names
			var quota []string
			policy.OnResponseHeaders = func(host string, _ http.Header) { mu.Lock(); quota = append(quota, host); mu.Unlock() }
			// The node's resolver knows no name: what is relayed is resolved by the server.
			s := relaySession(t, policy, provider, hostResolver{})

			if s.policy.ProviderKey != nil || s.policy.CredentialSHA256 != ([sha256.Size]byte{}) || s.policy.OnRefusal != nil || s.policy.OnResponseHeaders != nil {
				t.Fatalf("the node's policy holds what is the server's: %+v", s.policy)
			}
			raw, err := json.Marshal(s.policy)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte(sessionToken))
			for _, secret := range append(keyForms(heldKey), hex.EncodeToString(digest[:])) {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("the policy that crosses to the node holds the key or its digest: %s", raw)
				}
			}

			const uri = "/v1/files/a%2Fb?beta=true&q=%20x"
			for range 2 { // a second request finds the provider as the first did
				code, answer := post(t, s.tool, address+uri, `{"model":"m"}`, http.Header{"X-Api-Key": {sessionToken}})
				if code != http.StatusOK || answer != "your key is "+sessionToken {
					t.Fatalf("a relayed request = %d %q, want 200 and the key replaced by the token", code, answer)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			want := got{strings.TrimPrefix(address, scheme+"://"), uri, heldKey, `{"model":"m"}`}
			if len(reached) != 2 || reached[0] != want || reached[1] != want {
				t.Fatalf("the provider received %+v, want twice %+v", reached, want)
			}
			if !slices.Equal(quota, []string{providerHost, providerHost}) {
				t.Fatalf("the server observed the answers of %v, want both", quota)
			}
			if len(seen.all()) != 0 {
				t.Fatalf("the session's own token was refused: %v", seen.all())
			}
		})
	}
}

// Every decision on a provider request is the server's, wherever the session runs: another key is
// refused and reported, and a model the organization does not allow never reaches the provider.
func TestTheServerDecidesEachRelayedRequest(t *testing.T) {
	provider, address, names := namedProvider(t, "https", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("a refused request reached the provider: %s", r.URL)
	}))
	seen := &refusals{}
	policy := swapPolicy([]string{address}, seen)
	policy.Resolver = names
	policy.UseModel = func(_ context.Context, model string) error {
		if model == "forbidden-model" {
			return errors.New("your organization does not let you use the model forbidden-model here")
		}
		return nil
	}
	s := relaySession(t, policy, provider, hostResolver{})
	if code, _ := post(t, s.tool, address+"/v1/messages", `{"model":"m"}`, http.Header{"X-Api-Key": {otherKey}}); code != http.StatusForbidden {
		t.Errorf("another key = %d, want 403", code)
	}
	if want := []Refusal{{Host: providerHost, Header: "X-Api-Key"}}; !slices.Equal(seen.all(), want) {
		t.Errorf("reported %v, want %v", seen.all(), want)
	}
	code, answer := post(t, s.tool, address+"/v1/messages", `{"model":"forbidden-model"}`, http.Header{"X-Api-Key": {sessionToken}, "Content-Type": {"application/json"}})
	if code != http.StatusForbidden || !strings.Contains(answer, "forbidden-model") {
		t.Errorf("a model the organization does not allow = %d %s, want 403 naming it", code, answer)
	}
}

// An answer streams through the relay as it is written, also while the request is still going up,
// and one the provider breaks off reaches the tool as cut.
func TestARelayedAnswerStreamsAndABrokenOneIsCut(t *testing.T) {
	provider, address, names := namedProvider(t, "https", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cut" {
			breakingOff(t).ServeHTTP(w, r)
			return
		}
		_ = http.NewResponseController(w).EnableFullDuplex()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		body, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, "data: request="+string(body)+"\n\n")
	}))
	policy := swapPolicy([]string{address}, &refusals{})
	policy.Resolver = names
	s := relaySession(t, policy, provider, hostResolver{})

	upload, more := io.Pipe()
	defer more.Close()
	req, _ := http.NewRequest(http.MethodPost, address+"/v1/messages", upload)
	req.Header.Set("Authorization", "Bearer "+sessionToken)
	go func() { _, _ = io.WriteString(more, `{"stream":`) }()
	type answer struct {
		resp *http.Response
		err  error
	}
	got := make(chan answer, 1)
	go func() { resp, err := s.tool.Do(req); got <- answer{resp, err} }()
	var a answer
	select {
	case a = <-got:
	case <-time.After(testHangBound):
		t.Fatal("no answer while the request was still going up: the relay waited for the whole request")
	}
	if a.err != nil {
		t.Fatal(a.err)
	}
	defer a.resp.Body.Close()
	reader := bufio.NewReader(a.resp.Body)
	if line, err := reader.ReadString('\n'); err != nil || line != "data: first\n" {
		t.Fatalf("first event = %q, %v", line, err)
	}
	if _, err := io.WriteString(more, `true}`); err != nil {
		t.Fatalf("the rest of the request did not go up after the first event: %v", err)
	}
	_ = more.Close()
	if rest, err := io.ReadAll(reader); err != nil || string(rest) != "\ndata: request={\"stream\":true}\n\n" {
		t.Fatalf("the rest of the answer = %q, %v", rest, err)
	}

	resp, err := s.tool.Get(address + "/cut")
	if err != nil {
		t.Fatal(err)
	}
	readsCut(t, resp, "a relayed answer")
}

// Only the provider goes through the server. Every other host of the session is reached from its
// node, and the relay serves none of them.
func TestARelayServesOnlyTheHostsItRelays(t *testing.T) {
	provider, address, names := namedProvider(t, "http", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	other := newUpstream(t, false)
	_, port, _ := net.SplitHostPort(other.Listener.Addr().String())
	registry := "http://" + net.JoinHostPort("registry.example", port)
	names["registry.example"] = net.ParseIP("127.0.0.1")
	policy := swapPolicy([]string{address, registry}, &refusals{})
	policy.Relayed, policy.Resolver = []string{address}, names
	s := relaySession(t, policy, provider, hostResolver{"registry.example": net.ParseIP("127.0.0.1")})
	if code, _ := post(t, s.tool, registry+"/package", "", nil); code != http.StatusOK || len(other.requests()) != 1 {
		t.Fatalf("a host that is not relayed = %d with %d requests there, want 200 from the node itself", code, len(other.requests()))
	}
	if code, _ := post(t, proxyClient(t, s.relay), registry+"/package", "", nil); code != http.StatusForbidden || len(other.requests()) != 1 {
		t.Fatalf("the relay carried a request to a host it does not relay: %d", code)
	}
}

// The relay lives as long as its run: once that ends, the node's connection reaches nothing, and
// the tool is told the provider is not reachable rather than left waiting.
func TestARelayEndsWithItsRun(t *testing.T) {
	_, address, names := namedProvider(t, "http", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	policy := swapPolicy([]string{address}, &refusals{})
	policy.Relayed, policy.Resolver = policy.Providers, names
	run, end := context.WithCancel(context.Background())
	defer end()
	node, err := RelayProvider(run, &policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(policy.ProviderKey) == 0 || policy.ProviderDial != nil {
		t.Fatal("starting the relay changed the server's own policy")
	}
	ds, err := destinations(*node)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(t.Context(), *node, ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	tool := proxyClient(t, p)
	if code, _ := post(t, tool, address+"/v1/messages", "{}", http.Header{"X-Api-Key": {sessionToken}}); code != http.StatusOK {
		t.Fatalf("while the run lives = %d, want 200", code)
	}
	end()
	for deadline := time.Now().Add(testHangBound); ; time.Sleep(10 * time.Millisecond) {
		code, answer := post(t, tool, address+"/v1/messages", "{}", http.Header{"X-Api-Key": {sessionToken}})
		if code == http.StatusBadGateway && strings.Contains(answer, "Olivares AI server") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the run ended = %d %q, want 502 naming the server", code, answer)
		}
	}
}

// What cannot be relayed as it was asked for is refused, never reached from the node with a token
// the provider does not know, and a session that relays nothing gets its policy as it is.
func TestARelayIsStartedOnlyForItsBoundProvider(t *testing.T) {
	local := &Policy{Providers: []string{"http://127.0.0.1:1"}}
	if got, err := RelayProvider(t.Context(), local); err != nil || got != local {
		t.Fatalf("a policy that relays nothing = %p, %v; want it as it is", got, err)
	}
	if got, err := RelayProvider(t.Context(), nil); err != nil || got != nil {
		t.Fatalf("no policy = %v, %v", got, err)
	}
	second := swapPolicy([]string{"http://127.0.0.1:1", "http://127.0.0.1:2"}, &refusals{})
	second.Relayed = []string{"http://127.0.0.1:2"}
	if _, err := RelayProvider(t.Context(), &second); err == nil {
		t.Fatal("a relay without the bound provider would give another host its key")
	}
	node := Policy{Providers: []string{"http://127.0.0.1:1"}, Relayed: []string{"http://127.0.0.1:1"}}
	ds, err := destinations(node)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := startPolicyProxy(t.Context(), node, ds); err == nil {
		p.close()
		t.Fatal("a relayed provider with no connection to its server was reached from the node")
	}
}
