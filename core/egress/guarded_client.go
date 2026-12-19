// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
)

// GuardedClient is the outbound client for an endpoint someone other than the operator
// supplied (a webhook subscription, a notification destination): timeout on the whole
// request, TLS ≥ 1.2, redirects refused, and a dial-time SSRF guard that re-checks the
// CONCRETE resolved IP (closing the DNS-rebinding TOCTOU, the mcp/a2a pattern). No proxy,
// deliberately: a proxy would be dialed INSTEAD of the endpoint, so the dial-time guard would
// check the proxy's IP and the endpoint guard would be void (the mcp/a2a guarded clients omit
// Proxy for the same reason).
//
// It moved here unchanged from the eventing module (modules/eventing/dispatch.go), which
// still sends through it, so a build without that module reaches the same one: one
// definition, never a copy. A copy is what an earlier CLI client was, and it failed exactly
// the way the engine's own pin first failed: it refused any dial address that was not
// already an IP literal, while an http.Transport hands its dialer "hostname:port", and it
// carried a smaller reserved-address set than CheckDialIP.
func GuardedClient(allowLoopback bool, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("eventing: refusing dial to unparseable address")
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("eventing: refusing dial to non-IP address")
			}
			return CheckDialIP(ip, allowLoopback)
			// NOTE: the operator-authorization lift is applied in DialContext below,
			// which has the context this hook does not.
		},
	}
	// liftedDialer keeps every guard EXCEPT the reserved-address refusal, and is
	// selected per address by perAddressDialer.
	liftedDialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Client{
		Timeout: timeout,
		Transport: airgap.GuardTransport(&http.Transport{
			// The pin check runs BEFORE the dial, on the concrete address the
			// transport is about to connect to. The Control hook above cannot do
			// this job: it is handed no context, so it cannot know which request an
			// address belongs to, and the transport is one shared instance for every
			// tenant. Together they answer two different questions — Control asks
			// "is this address category ever dialable", this asks "is this the
			// machine THIS delivery was authorized to reach".
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				// The floor yields PER ADDRESS, and only for one the operator wrote a
				// CIDR rule for. DialPinned substitutes a pinned address, so the
				// decision is made on the concrete address about to be dialed rather
				// than on a property of the request.
				return DialPinned(ctx, perAddressDialer{floor: dialer, lifted: liftedDialer}, network, addr)
			},
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			// Connection reuse is DISABLED on this client, and it is the pin that
			// requires it rather than a preference for fresh sockets.
			//
			// A pooled connection is keyed by host:port and skips DialContext
			// entirely, so the pin — which lives in the request context and is read
			// by the dialer — is simply not consulted for a reused connection. That
			// is not theoretical: the first version of this transport bounded reuse
			// with an idle timeout instead, and the pin test demonstrated the hole
			// by connecting a request whose pin did not cover the address, on a
			// connection an earlier authorized request had opened.
			//
			// An idle timeout does not fix it, it only shortens it. The cost of
			// closing it properly is a handshake per delivery, which this client can
			// afford: deliveries are durable, retried and measured in events per
			// minute, and an egress control that a connection pool can bypass is not
			// a control.
			DisableKeepAlives: true,
		}),
		// Redirects are refused, and that is LOAD-BEARING for the destination
		// policy rather than merely tidy: the policy decides the first hop. If this
		// ever returned nil, a 302 would carry the delivery to a host nothing
		// authorized — the pin would refuse an off-pin address, but a redirect to
		// another name resolving inside the pin would not be caught by it.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// CheckDialIP rejects reserved/internal destinations: private (RFC 1918 / ULA), link-local
// (the cloud metadata service lives there), multicast, unspecified, the reserved ranges of
// ReservedAddress (CGNAT/TEST-NET/benchmark/class-E/NAT64), and loopback unless explicitly
// allowed (tests / single-box development). IPv4-mapped IPv6 is unmapped first so
// ::ffff:10.0.0.1 cannot mask a private IPv4 target.
func CheckDialIP(ip net.IP, allowLoopback bool) error {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() {
		if allowLoopback {
			return nil
		}
		return fmt.Errorf("eventing: refusing dial to loopback address")
	}
	// The classification is ReservedAddress's, not a copy. The eventing module used to
	// hold its own table while the policy layer held a NARROWER one, so an operator could
	// write a rule the policy accepted and this guard refused forever, with nothing
	// saying why.
	if ReservedAddress(ip) {
		return fmt.Errorf("eventing: refusing dial to reserved address")
	}
	return nil
}

// perAddressDialer picks the guarded dialer for ONE address: the lifted one when the
// operator authorized that exact address by CIDR, the floor-enforcing one otherwise.
//
// The choice is per address rather than per request because a destination can resolve to
// several, and a rule that names one of them says nothing about the others. Its DialContext
// re-reads the decision for whatever address DialPinned finally substitutes, so a multi-homed
// destination cannot get the lift for an address the operator did not write by trying the
// authorized one first.
type perAddressDialer struct{ floor, lifted *net.Dialer }

func (d perAddressDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if ReservedAuthorizedFor(ctx, addr) {
		return d.lifted.DialContext(ctx, network, addr)
	}
	return d.floor.DialContext(ctx, network, addr)
}
