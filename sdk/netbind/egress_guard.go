// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

// DialContextFunc matches net.Dialer.DialContext.
type DialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type (
	outboundTransportWrapper func(*http.Transport) *http.Transport
	outboundDialerWrapper    func(DialContextFunc) DialContextFunc
)

var (
	registeredTransportWrapper atomic.Pointer[outboundTransportWrapper]
	registeredDialerWrapper    atomic.Pointer[outboundDialerWrapper]
)

// RegisterOutboundTransportWrapper installs the process-wide outbound *http.Transport
// guard (registered by core/airgap when linked into the engine binary). Passing nil
// clears any registered wrapper.
func RegisterOutboundTransportWrapper(fn func(*http.Transport) *http.Transport) {
	if fn == nil {
		registeredTransportWrapper.Store(nil)
		return
	}
	w := outboundTransportWrapper(fn)
	registeredTransportWrapper.Store(&w)
}

// RegisterOutboundDialerWrapper installs the process-wide outbound dialer guard
// (registered by core/airgap when linked into the engine binary). Passing nil
// clears any registered wrapper.
func RegisterOutboundDialerWrapper(fn func(DialContextFunc) DialContextFunc) {
	if fn == nil {
		registeredDialerWrapper.Store(nil)
		return
	}
	w := outboundDialerWrapper(fn)
	registeredDialerWrapper.Store(&w)
}

// WrapOutboundTransport applies the registered process-wide outbound transport guard
// (such as the OLIVARES_AIRGAP=1 zero-egress fence) to tr. When called before a guard is
// registered (for example during package initialization of connectors that do not import
// core/airgap), DialContext and Proxy defer to the registered guard at request time.
func WrapOutboundTransport(tr *http.Transport) *http.Transport {
	if tr == nil {
		return nil
	}
	if w := registeredTransportWrapper.Load(); w != nil && *w != nil {
		return (*w)(tr)
	}
	origDial := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		base := origDial
		if base == nil {
			base = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		}
		if dw := registeredDialerWrapper.Load(); dw != nil && *dw != nil {
			return (*dw)(base)(ctx, network, addr)
		}
		return base(ctx, network, addr)
	}
	if origProxy := tr.Proxy; origProxy != nil {
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			if w := registeredTransportWrapper.Load(); w != nil && *w != nil {
				var probe http.Transport
				probe.Proxy = origProxy
				wrapped := (*w)(&probe)
				if wrapped.Proxy == nil {
					return nil, nil
				}
				return wrapped.Proxy(req)
			}
			return origProxy(req)
		}
	}
	return tr
}

// GuardOutboundDialer wraps base with the registered process-wide outbound dialer guard.
// When no guard is registered, base is returned unchanged.
func GuardOutboundDialer(base DialContextFunc) DialContextFunc {
	if w := registeredDialerWrapper.Load(); w != nil && *w != nil {
		return (*w)(base)
	}
	return base
}
