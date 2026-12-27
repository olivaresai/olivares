// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/sdk/netbind"
)

func init() {
	netbind.RegisterOutboundTransportWrapper(GuardTransport)
	netbind.RegisterOutboundDialerWrapper(func(base netbind.DialContextFunc) netbind.DialContextFunc {
		if base == nil {
			return netbind.DialContextFunc(GuardDialer(nil))
		}
		return netbind.DialContextFunc(GuardDialer(DialContextFunc(base)))
	})
}

// activeGuard stores the process-wide DialGuard installed by GuardDefaultTransport
// so custom *http.Transport instances wrapped by GuardTransport / GuardDialer share
// the exact configured allowlist, audit hook, and blocked counter.
var activeGuard atomic.Pointer[DialGuard]

// ErrAirgapEgressBlocked is returned when a dial attempt is refused by the
// OLIVARES_AIRGAP=1 fail-closed zero-egress fence.
var ErrAirgapEgressBlocked = netbind.ErrAirgapBlocked

// BlockedEvent describes one blocked outbound dial attempt for structured audit logging.
type BlockedEvent struct {
	Subsystem string    `json:"subsystem,omitempty"`
	Network   string    `json:"network"`
	Address   string    `json:"address"`
	Host      string    `json:"host"`
	Port      string    `json:"port,omitempty"`
	IP        string    `json:"ip,omitempty"`
	Reason    string    `json:"reason"`
	Time      time.Time `json:"time"`
}

// DialContextFunc matches net.Dialer.DialContext.
type DialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// DialContext calls f, so a guarded dialer goes wherever a net.Dialer does.
func (f DialContextFunc) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return f(ctx, network, addr)
}

// LookupIPFunc resolves a hostname into IP addresses (defaults to net.DefaultResolver.LookupNetIP).
type LookupIPFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

// DialGuardConfig configures a fail-closed air-gap DialGuard.
type DialGuardConfig struct {
	// Subsystem labels blocked audit events (e.g. "http-default", "engine").
	Subsystem string
	// AllowCIDRs lists explicitly permitted non-loopback destinations (e.g., local LAN
	// inference servers or on-prem LDAP/OIDC IdPs). Loopback is always permitted.
	AllowCIDRs []netip.Prefix
	// BaseDialer is invoked only for verified allowed IP addresses. Defaults to net.Dialer.
	BaseDialer DialContextFunc
	// LookupIP resolves hostnames when addr is not an IP literal. Defaults to net.DefaultResolver.LookupNetIP.
	LookupIP LookupIPFunc
	// OnBlocked is called synchronously whenever an outbound dial is refused.
	OnBlocked func(BlockedEvent)
}

// totalEgressBlocked tracks blocked dial attempts across the process for
// Prometheus exposition (olivares_airgap_egress_blocked_total) and status reporting.
var totalEgressBlocked atomic.Int64

// TotalEgressBlocked returns the cumulative count of outbound dial attempts blocked
// by air-gap dial guards in this process.
func TotalEgressBlocked() int64 {
	return totalEgressBlocked.Load()
}

// DialGuard enforces fail-closed zero-egress dialing in air-gap mode.
// Only loopback addresses, Unix domain sockets, and explicitly configured AllowCIDRs
// are permitted. Hostnames are resolved once and dialed by their verified IP to prevent
// DNS rebinding. The rule is netbind.AirgapFence, the same one a plugin's process keeps.
type DialGuard struct {
	subsystem string
	fence     netbind.AirgapFence
	baseDial  DialContextFunc
	onBlocked func(BlockedEvent)
	blocked   atomic.Int64
}

// NewDialGuard constructs a DialGuard with the given configuration.
func NewDialGuard(cfg DialGuardConfig) *DialGuard {
	base := cfg.BaseDialer
	if base == nil {
		d := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		base = d.DialContext
	}
	return &DialGuard{
		subsystem: cfg.Subsystem,
		fence:     netbind.AirgapFence{Allow: slices.Clone(cfg.AllowCIDRs), LookupIP: cfg.LookupIP},
		baseDial:  base,
		onBlocked: cfg.OnBlocked,
	}
}

// BlockedCount returns the number of dial attempts blocked by this guard instance.
func (g *DialGuard) BlockedCount() int64 {
	return g.blocked.Load()
}

// AllowAddr reports whether addr (IPv4 or IPv6) is permitted by this guard.
// Loopback addresses are always permitted; all other addresses require an explicit
// match in AllowCIDRs.
func (g *DialGuard) AllowAddr(addr netip.Addr) bool {
	return g.fence.Allows(addr)
}

// DialContext verifies the destination against the air-gap allowlist before dialing.
func (g *DialGuard) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return g.dialWithBase(ctx, network, addr, g.baseDial)
}

func (g *DialGuard) dialWithBase(ctx context.Context, network, addr string, base DialContextFunc) (net.Conn, error) {
	if base == nil {
		base = g.baseDial
	}
	pinned, refused := g.fence.Pin(ctx, network, addr)
	if refused != nil {
		g.recordBlock(network, refused)
		return nil, refused
	}
	return base(ctx, network, pinned)
}

func (g *DialGuard) recordBlock(network string, refused *netbind.AirgapRefusal) {
	g.blocked.Add(1)
	totalEgressBlocked.Add(1)
	if g.onBlocked != nil {
		g.onBlocked(BlockedEvent{
			Subsystem: g.subsystem,
			Network:   network,
			Address:   refused.Address,
			Host:      refused.Host,
			Port:      refused.Port,
			IP:        refused.IP,
			Reason:    refused.Reason,
			Time:      time.Now().UTC(),
		})
	}
}

// WrapTransport returns a cloned http.Transport whose DialContext is protected by
// a DialGuard and whose Proxy is explicitly disabled so HTTP_PROXY / HTTPS_PROXY
// pointing inside an allowed CIDR cannot tunnel arbitrary external hosts past the guard.
// If base is nil, http.DefaultTransport is cloned when possible.
func WrapTransport(base *http.Transport, cfg DialGuardConfig) (*http.Transport, *DialGuard) {
	var tr *http.Transport
	if base != nil {
		tr = base.Clone()
	} else if def, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = def.Clone()
	} else {
		tr = &http.Transport{}
	}
	if cfg.BaseDialer == nil && tr.DialContext != nil {
		cfg.BaseDialer = tr.DialContext
	}
	guard := NewDialGuard(cfg)
	tr.Proxy = nil
	tr.DialContext = guard.DialContext
	return tr, guard
}

// GuardDialer wraps base so that whenever air-gap mode is active, every outbound
// dial is verified against the active process-wide DialGuard (or an on-demand
// fail-closed guard built from OLIVARES_AIRGAP_ALLOW_CIDRS) before invoking base.
// When air-gap mode is inactive, base is called directly.
func GuardDialer(base DialContextFunc) DialContextFunc {
	if base == nil {
		d := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		base = d.DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !Active() {
			return base(ctx, network, addr)
		}
		if g := activeGuard.Load(); g != nil {
			return g.dialWithBase(ctx, network, addr, base)
		}
		return NewDialGuard(DialGuardConfig{
			Subsystem:  "airgap-guarded",
			AllowCIDRs: allowedInForce(),
			BaseDialer: base,
		}).DialContext(ctx, network, addr)
	}
}

// allowedInForce returns the addresses that air-gap mode allows in this process: those of the
// installed guard, or those of the environment before a server installs one.
func allowedInForce() []netip.Prefix {
	if g := activeGuard.Load(); g != nil {
		return g.fence.Allow
	}
	allow, err := AllowCIDRsFrom(os.Getenv)
	if err != nil {
		// Fail closed on invalid OLIVARES_AIRGAP_ALLOW_CIDRS: loopback only.
		return nil
	}
	return allow
}

// PluginEnv returns the settings a plugin needs to keep this process's fence, as sdk/netbind
// defines them, and nothing outside air-gap mode. A plugin is another process: it inherits
// neither the guard nor the environment.
func PluginEnv() []string {
	if !Active() {
		return nil
	}
	var allow []string
	for _, prefix := range allowedInForce() {
		allow = append(allow, prefix.String())
	}
	return []string{EnvAirgap + "=1", EnvAirgapAllowCIDRs + "=" + strings.Join(allow, ",")}
}

// CheckAddress says whether the fence lets this process connect to addr (host:port): nil, or the
// error a guarded dial would return. It connects to nothing. It is for a library that dials by
// itself and takes no dialer; every other client is guarded where it dials.
func CheckAddress(ctx context.Context, addr string) error {
	_, err := GuardDialer(func(context.Context, string, string) (net.Conn, error) { return nil, nil })(ctx, "tcp", addr)
	return err
}

// GuardTransport protects a custom *http.Transport with the process-wide air-gap
// zero-egress fence. When air-gap mode is active, proxy resolution is disabled and
// every dial is checked through GuardDialer; when inactive, the transport behaves
// identically to its original configuration.
func GuardTransport(tr *http.Transport) *http.Transport {
	if tr == nil {
		tr = &http.Transport{}
	}
	origProxy := tr.Proxy
	if Active() {
		tr.Proxy = nil
	} else if origProxy != nil {
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			if Active() {
				return nil, nil
			}
			return origProxy(req)
		}
	}
	tr.DialContext = GuardDialer(tr.DialContext)
	return tr
}

// FenceDefaultTransport puts http.DefaultTransport behind the fence when the environment asks
// for air-gap mode, and does nothing otherwise. A process calls it before it makes any client:
// GuardDefaultTransport runs only in a server, late in its start, so a command and a client the
// server had made by then kept an open transport. The guard installed later decides the dials
// of the clients made here as well.
func FenceDefaultTransport() {
	if !Active() {
		return
	}
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		http.DefaultTransport = GuardTransport(tr.Clone())
	}
}

// GuardDefaultTransport installs a fail-closed DialGuard on http.DefaultTransport
// and registers it as the process-wide guard for all GuardTransport / GuardDialer sites.
// Call this once at process startup when OLIVARES_AIRGAP=1 is active.
func GuardDefaultTransport(cfg DialGuardConfig) *DialGuard {
	if cfg.Subsystem == "" {
		cfg.Subsystem = "http-default"
	}
	tr, guard := WrapTransport(nil, cfg)
	activeGuard.Store(guard)
	SetActive(true)
	http.DefaultTransport = tr
	return guard
}
