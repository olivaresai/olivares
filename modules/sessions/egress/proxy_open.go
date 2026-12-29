// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
)

// THE NETWORK IS THE ORGANISATION'S.
//
// «Which addresses a session reaches on the network is decided by the
// organisation's own router, firewall, DNS and Linux, not by Olivares AI.» A session's children, its
// tool and its terminal, reach through this proxy whatever the host reaches: a destination the
// session's policy does not list is passed through as it is, a CONNECT as an opaque tunnel and a
// plain request forwarded as sent. The proxy stays for what it is for: the organization's provider
// key never enters the session. It is written in place of the session's token only on a request to
// the bound provider (a listed, keyed destination), and the session's token is refused on a plain
// request to any other host. Inside an opaque tunnel the proxy reads nothing; there the token is
// worth nothing, since only this proxy, inside the session, turns it into the key.

// openDialTimeout bounds the connection to a destination the policy does not list.
const openDialTimeout = 10 * time.Second

// refusedDestination is the refusal of a destination on the server itself (netguard.go): it names
// which, never the address.
type refusedDestination struct{ what string }

func (r refusedDestination) Error() string {
	if r.what == refusedUnreadable {
		return "session destination denied: " + r.what
	}
	return "session destination denied: " + r.what + " is not the organisation's network"
}

// dialOffHost returns how the proxy reaches a destination the policy does not list: never the
// server itself (netguard.go), as the server's network is at the dial. The address is checked as it
// is connected, after the name resolved, so a name that resolves there is refused as well; a dial
// for which the server's network cannot be read is refused.
func dialOffHost(guards *guardSource) func(ctx context.Context, network, address string) (net.Conn, error) {
	return dialOffHostWith(guards, nil)
}

// dialOffHostWith is dialOffHost with the resolver names go to (nil: the system's).
func dialOffHostWith(guards *guardSource, resolver *net.Resolver) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		d := &net.Dialer{Timeout: openDialTimeout, Resolver: resolver, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return refusedDestination{refusedLoopback}
			}
			guard, err := guards.current()
			if err != nil {
				return refusedDestination{refusedUnreadable}
			}
			if what := guard.refuses(ip); what != "" {
				return refusedDestination{what}
			}
			return nil
		}}
		return d.DialContext(ctx, network, address)
	}
}

// refusal is the 403 a refused destination answers, or "" for any other dial error.
func refusal(err error) string {
	var r refusedDestination
	if errors.As(err, &r) {
		return r.Error()
	}
	return ""
}

// serveOpen passes a request to a destination the session's policy does not list.
func (p *proxy) serveOpen(w http.ResponseWriter, r *http.Request) {
	// The run's stamp is the engine's proof that a request comes from this session's proxy to a
	// control endpoint: it never travels anywhere else.
	r.Header.Del(OriginHeader)
	if r.Method == http.MethodConnect {
		p.serveOpenTunnel(w, r)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "session proxy: send an absolute http:// request, or CONNECT for https", http.StatusBadRequest)
		return
	}
	if p.guard != nil {
		if header := p.guard.carriesToken(r); header != "" {
			p.guard.refuse(r.URL.Hostname(), header, true)
			http.Error(w, "session credential denied", http.StatusForbidden)
			return
		}
	}
	// A plain HTTP Upgrade (a WebSocket on port 80) is not relayed: wss:// goes as a CONNECT tunnel.
	if r.Header.Get("Upgrade") != "" {
		http.Error(w, "session proxy: use wss:// (a CONNECT tunnel) for WebSockets", http.StatusBadRequest)
		return
	}
	r.Header.Del("Proxy-Authorization")
	via, err := p.upstream.via(r.Context(), r.URL)
	if why := refusal(err); why != "" {
		http.Error(w, why, http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "session destination unavailable", http.StatusBadGateway)
		return
	}
	transport := p.openTransport()
	if via != nil {
		transport = p.upstreamTransport(via)
	}
	forward := &httputil.ReverseProxy{
		Rewrite:   func(pr *httputil.ProxyRequest) { pr.Out.URL = pr.In.URL; pr.Out.Host = pr.In.Host },
		Transport: transport,
		ErrorLog:  log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if why := refusal(err); why != "" {
				http.Error(w, why, http.StatusForbidden)
				return
			}
			http.Error(w, "session destination unavailable", http.StatusBadGateway)
		},
	}
	if p.listeners[r.URL.Host] == nil {
		// What a service of the engine for this session answers is no provider's quota.
		w = p.observeResponseHeaders(w, r.URL.Hostname())
	}
	forward.ServeHTTP(streamingWriter{w}, r)
}

// dialOpen reaches a destination the policy does not list: a service of the engine for this session
// at its exact address (listener.go), and any other over the organization's network.
func (p *proxy) dialOpen(ctx context.Context, network, address string) (net.Conn, error) {
	l := p.listeners[address]
	if l == nil {
		return p.openDial(ctx, network, address)
	}
	ctx, cancel := context.WithTimeout(ctx, openDialTimeout)
	defer cancel()
	return l.dial(ctx)
}

// serveOpenTunnel relays a CONNECT to any host and port as an opaque tunnel.
func (p *proxy) serveOpenTunnel(w http.ResponseWriter, r *http.Request) {
	if _, _, err := net.SplitHostPort(r.Host); err != nil {
		http.Error(w, "session proxy: CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), openDialTimeout)
	upstream, err := p.dialOpenTunnel(ctx, r.Host)
	cancel()
	if why := refusal(err); why != "" {
		http.Error(w, why, http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "session destination unavailable", http.StatusBadGateway)
		return
	}
	tracked, err := p.track(upstream)
	if err != nil {
		_ = upstream.Close()
		http.Error(w, "session destination unavailable", http.StatusBadGateway)
		return
	}
	defer tracked.Close()
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := buffered.Flush(); err != nil {
		return
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(tracked, buffered.Reader); _ = tracked.Close(); close(done) }()
	_, _ = io.Copy(client, tracked)
	_ = client.Close()
	_ = tracked.Close()
	<-done
}

// openTransport forwards plain requests to destinations the policy does not list, dialing
// through the same open dialer as the tunnels, with no proxy of its own.
func (p *proxy) openTransport() http.RoundTripper {
	p.openOnce.Do(func() {
		p.openRT = airgap.GuardTransport(&http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				c, err := p.dialOpen(ctx, network, address)
				if err != nil {
					return nil, err
				}
				return p.track(c)
			},
			ResponseHeaderTimeout: time.Minute,
			IdleConnTimeout:       time.Minute,
		})
	})
	return p.openRT
}
