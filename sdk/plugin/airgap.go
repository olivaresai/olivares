// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// keepAirgap puts this process behind the air-gap fence of the server that started it. The
// server's own fence stops at its own process, so it passes the two settings and the plugin
// applies the same rule. That covers http.DefaultTransport and whatever sdk/netbind wraps:
// WrapOutboundTransport for a transport of the plugin's own, GuardOutboundDialer for a
// connection that is not HTTP. A socket the plugin opens in another way is not covered.
func keepAirgap() {
	if on, _ := strconv.ParseBool(os.Getenv(netbind.EnvAirgap)); !on {
		return
	}
	var fence netbind.AirgapFence
	for _, entry := range strings.Split(os.Getenv(netbind.EnvAirgapAllowCIDRs), ",") {
		if prefix, err := netip.ParsePrefix(entry); err == nil { // what is not a prefix allows nothing
			fence.Allow = append(fence.Allow, prefix)
		}
	}

	stderr := os.Stderr // the server logs what comes here; goplugin.Serve replaces os.Stderr
	guard := func(base netbind.DialContextFunc) netbind.DialContextFunc {
		if base == nil {
			base = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		}
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			pinned, refused := fence.Pin(ctx, network, addr)
			if refused != nil {
				_, _ = fmt.Fprintf(stderr, "[WARN] airgap.egress.blocked: %v\n", refused)
				return nil, refused
			}
			return base(ctx, network, pinned)
		}
	}
	netbind.RegisterOutboundDialerWrapper(guard)
	netbind.RegisterOutboundTransportWrapper(func(tr *http.Transport) *http.Transport {
		tr.Proxy = nil // a proxy would dial the destination in our place
		tr.DialContext = guard(tr.DialContext)
		return tr
	})

	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		netbind.WrapOutboundTransport(standard) // in place: a client may hold it already
	} else {
		http.DefaultTransport = netbind.WrapOutboundTransport(&http.Transport{})
	}
}
