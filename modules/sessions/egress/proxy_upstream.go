// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
	coreegress "github.com/olivaresai/olivares/core/egress"
)

// upstreamLookupTimeout bounds the lookup of a name before it goes to the server's proxy. A server
// that goes out only through a proxy may have no answer for an outside name, and the proxy has one.
const upstreamLookupTimeout = 2 * time.Second

// refusedName is a host no lookup here can judge: a number a resolver may read as an address.
const refusedName = "a host written as neither a name nor an address"

// openUpstream is the server's own way out (Policy.Upstream) for what the policy does not list.
type openUpstream struct {
	proxy    *coreegress.Upstream
	guards   *guardSource
	resolver *net.Resolver
}

func withUpstream(upstream *coreegress.Upstream, guards *guardSource, resolver *net.Resolver) proxyOption {
	return func(p *proxy) {
		p.upstream = &openUpstream{proxy: upstream, guards: guards, resolver: resolver}
	}
}

// via is the proxy target goes through, or nil when it is dialed direct, where the dial itself is
// checked (dialOffHost). The proxy makes the connection where it runs, which may be this very
// server, so a target on the server itself is refused before the proxy is asked: its loopback,
// its addresses, its container networks and the metadata services, by address or by a name that
// resolves there. A name this server cannot resolve goes to the proxy, whose own rules decide.
//
// In air-gap mode no destination goes through a proxy (airgap.GuardTransport): the fence decides
// each address at the direct dial, and a proxy on an allowed address would reach any other.
func (u *openUpstream) via(ctx context.Context, target *url.URL) (*url.URL, error) {
	if u == nil || airgap.Active() {
		return nil, nil
	}
	via, err := u.proxy.ProxyFor(target)
	if err != nil || via == nil {
		return nil, err
	}
	return via, u.offHost(ctx, target.Hostname())
}

func (u *openUpstream) offHost(ctx context.Context, name string) error {
	guard, err := u.guards.current()
	if err != nil {
		return refusedDestination{refusedUnreadable}
	}
	if ip, err := netip.ParseAddr(name); err == nil {
		if what := guard.refuses(ip); what != "" {
			return refusedDestination{what}
		}
		return nil
	}
	host, err := coreegress.CanonicalHost(name)
	if err != nil {
		return refusedDestination{refusedName}
	}
	// "0x7f000001" and "127.1" are addresses to the resolver of some proxies.
	if _, err := strconv.ParseUint(host[strings.LastIndexByte(host, '.')+1:], 0, 64); err == nil {
		return refusedDestination{refusedName}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return refusedDestination{refusedLoopback}
	}
	lookup, cancel := context.WithTimeout(ctx, upstreamLookupTimeout)
	defer cancel()
	ips, err := u.resolver.LookupNetIP(lookup, "ip", host)
	if err != nil {
		return ctx.Err()
	}
	for _, ip := range ips {
		if what := guard.refuses(ip); what != "" {
			return refusedDestination{what}
		}
	}
	return nil
}

// dialOpenTunnel connects a CONNECT's destination: through the server's proxy where it names one
// for it, else direct. A service of the engine for this session (listener.go) has a loopback
// address, which no proxy is named for.
func (p *proxy) dialOpenTunnel(ctx context.Context, address string) (net.Conn, error) {
	via, err := p.upstream.via(ctx, &url.URL{Scheme: "https", Host: address})
	if err != nil {
		return nil, err
	}
	if via == nil {
		return p.dialOpen(ctx, "tcp", address)
	}
	return p.upstream.proxy.Dial(ctx, via, address)
}

// upstreamTransport sends plain requests through via, the one proxy the server names for http.
// Every connection it opens is to that proxy, whatever the request names.
func (p *proxy) upstreamTransport(via *url.URL) http.RoundTripper {
	p.upstreamOnce.Do(func() {
		p.upstreamRT = airgap.GuardTransport(&http.Transport{
			Proxy: http.ProxyURL(via),
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				c, err := p.upstream.proxy.DialProxy(ctx, via)
				if err != nil {
					return nil, err
				}
				return p.track(c)
			},
			ResponseHeaderTimeout: time.Minute,
			IdleConnTimeout:       time.Minute,
		})
	})
	return p.upstreamRT
}
