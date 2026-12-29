// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
)

// A SESSION ON ANOTHER NODE REACHES ITS PROVIDER THROUGH THE SERVER THAT STARTED IT.
//
// The organization's provider key stays in the server (Policy.ProviderKey), and so does what is
// decided on each request to a provider: the models a person may use, the content policy, the
// report of a key that is not the session's. A session on an enrolled node keeps all of it because
// its provider's hosts (Policy.Relayed) are not reached from that node. The node's session proxy
// decrypts the tool's request, as it does on any host, and sends it over the connection the node
// holds to its server (Policy.ProviderDial) to a session proxy which that server keeps for the run.
// The key never crosses to the node, and the token the session holds is worth nothing anywhere
// else. Every other host of the session is reached from the node, on the node's own network.

// RelayProvider starts, for a session that will run on another node, the proxy that carries its
// requests to the hosts policy relays, and returns the policy for that node: policy without its key
// and without what only this engine may decide, and with the connection to that proxy. The proxy
// ends with ctx, the run's. A policy that relays nothing is returned as it is.
func RelayProvider(ctx context.Context, policy *Policy) (*Policy, error) {
	if policy == nil || len(policy.Relayed) == 0 {
		return policy, nil
	}
	relay, err := startRelay(ctx, *policy)
	if err != nil {
		return nil, err
	}
	node := relayedPolicy(*policy, relay)
	return &node, nil
}

// startRelay starts the session proxy of the hosts policy relays, and of no other. The bound
// provider must be one of them: a proxy puts the key on requests to its first provider.
func startRelay(ctx context.Context, policy Policy) (*proxy, error) {
	relayed := func(hosts []string) (out []string) {
		for _, host := range hosts {
			if slices.Contains(policy.Relayed, host) {
				out = append(out, host)
			}
		}
		return out
	}
	relay := Policy{
		Providers: relayed(policy.Providers), PublicProviders: relayed(policy.PublicProviders), PublicOnly: policy.PublicOnly,
		ProviderOffServer: policy.ProviderOffServer,
		CredentialSHA256:  policy.CredentialSHA256, ProviderKey: policy.ProviderKey, OnRefusal: policy.OnRefusal,
		UseModel: policy.UseModel, ContentInspector: policy.ContentInspector, ResponseInspector: policy.ResponseInspector,
		OnResponseHeaders: policy.OnResponseHeaders, OnTLSError: policy.OnTLSError, Resolver: policy.Resolver,
	}
	if len(relay.Providers) == 0 || relay.Providers[0] != policy.Providers[0] {
		return nil, errors.New("session egress relays its bound provider or no host")
	}
	ds, err := destinations(relay)
	if err != nil {
		return nil, err
	}
	return startPolicyProxy(ctx, relay, ds, withCredential(relay))
}

// relayedPolicy is policy as the session's node gets it, with relay as its provider's.
func relayedPolicy(policy Policy, relay *proxy) Policy {
	policy.ProviderKey, policy.CredentialSHA256, policy.Secrets, policy.OnRefusal = nil, [sha256.Size]byte{}, nil, nil
	policy.UseModel, policy.ContentInspector, policy.ResponseInspector = nil, nil, nil
	policy.OnResponseHeaders, policy.OnTLSError, policy.Resolver = nil, nil, nil
	policy.ProviderDial = func(ctx context.Context) (net.Conn, error) {
		return dialSessionProxy(ctx, relay.socket, relay.key)
	}
	return policy
}

// relayIdleTimeout closes an idle connection to the relay well before the relay's own server
// would (a minute), so no request is sent on one that is closing.
const relayIdleTimeout = 30 * time.Second

// withProviderDial makes the proxy send the requests to its relayed destinations through dial.
func withProviderDial(dial func(context.Context) (net.Conn, error)) proxyOption {
	return func(p *proxy) {
		p.relayRT = airgap.GuardTransport(&http.Transport{
			Proxy: nil,
			// The address is serveRelayed's placeholder; dial is the only way out.
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				c, err := dial(ctx)
				if err != nil {
					return nil, err
				}
				return p.track(c)
			},
			DisableCompression: true, // the tool's Accept-Encoding goes on as it is
			IdleConnTimeout:    relayIdleTimeout,
		})
	}
}

// serveRelayed sends a request to one of the provider's hosts to the relay, in the absolute form a
// proxy is sent, so the relay checks the very host the tool asked for.
func (p *proxy) serveRelayed(w http.ResponseWriter, r *http.Request) {
	target := &url.URL{Scheme: "http", Host: "127.0.0.1", Opaque: r.URL.Scheme + "://" + r.Host + r.URL.EscapedPath(),
		ForceQuery: r.URL.ForceQuery, RawQuery: r.URL.RawQuery}
	forward := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL, pr.Out.Host = target, pr.In.Host
			// This proxy answers the tool's Expect itself, as it reads the body.
			pr.Out.Header.Del("Expect")
		},
		Transport: p.relayRT,
		ErrorLog:  log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "session destination unavailable: this node reaches the provider through its Olivares AI server, which did not answer", http.StatusBadGateway)
		},
	}
	forward.ServeHTTP(streamingWriter{w}, r)
}
