// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
)

// The settings of air-gap mode. A server in that mode passes both to every plugin it starts:
// EnvAirgap as "1", and EnvAirgapAllowCIDRs as the allowed prefixes, separated by commas.
// A server that is not in that mode passes neither.
const (
	EnvAirgap           = "OLIVARES_AIRGAP"
	EnvAirgapAllowCIDRs = "OLIVARES_AIRGAP_ALLOW_CIDRS"
)

// ErrAirgapBlocked is what every AirgapRefusal wraps.
var ErrAirgapBlocked = errors.New("airgap: outbound network connection blocked by air-gap mode")

// AirgapFence is the rule of air-gap mode: an outbound connection stays on this machine or goes
// to an address in Allow.
type AirgapFence struct {
	Allow []netip.Prefix
	// LookupIP resolves a host name. Nil means net.DefaultResolver.LookupNetIP.
	LookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// AirgapRefusal is a connection that an AirgapFence refused.
type AirgapRefusal struct {
	Address string // as it was asked for
	Host    string
	Port    string
	IP      string // the address outside the fence, when one is known
	Reason  string
	Err     error // why the host name did not resolve, when that is the reason
}

func (r *AirgapRefusal) Error() string {
	text := ErrAirgapBlocked.Error() + ": " + r.Address
	if r.IP != "" {
		text += " (" + r.IP + ")"
	}
	text += ": " + r.Reason
	if r.Err != nil {
		text += ": " + r.Err.Error()
	}
	return text
}

func (r *AirgapRefusal) Unwrap() []error {
	if r.Err == nil {
		return []error{ErrAirgapBlocked}
	}
	return []error{ErrAirgapBlocked, r.Err}
}

// Allows reports whether the fence lets a connection go to ip.
func (f AirgapFence) Allows(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || slices.ContainsFunc(f.Allow, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// Pin returns the address to dial for a connection to addr, or the refusal. A host name is
// resolved once, every address it has must be allowed, and the address to dial is one of them:
// what the name resolves to afterwards changes nothing.
func (f AirgapFence) Pin(ctx context.Context, network, addr string) (string, *AirgapRefusal) {
	switch network {
	case "unix", "unixgram", "unixpacket": // never leaves this machine
		return addr, nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", &AirgapRefusal{Address: addr, Host: addr, Reason: "malformed host:port"}
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", &AirgapRefusal{Address: addr, Port: port, Reason: "empty host"}
	}

	var ips []netip.Addr
	outside := "resolved IP not in loopback or allowlist"
	literal, notLiteral := netip.ParseAddr(host)
	switch {
	case notLiteral == nil:
		ips, outside = []netip.Addr{literal}, "destination IP not in loopback or allowlist"
	case strings.EqualFold(strings.TrimSuffix(host, "."), "localhost"):
		ips = []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})} // without asking the DNS
	default:
		ips, err = f.lookup(ctx, network, host)
		if err != nil || len(ips) == 0 {
			return "", &AirgapRefusal{
				Address: addr, Host: host, Port: port, Err: err,
				Reason: "hostname resolution failed or blocked in air-gap mode",
			}
		}
	}
	for _, ip := range ips {
		if !f.Allows(ip) {
			return "", &AirgapRefusal{Address: addr, Host: host, Port: port, IP: ip.Unmap().String(), Reason: outside}
		}
	}
	return net.JoinHostPort(ips[0].Unmap().String(), port), nil
}

func (f AirgapFence) lookup(ctx context.Context, network, host string) ([]netip.Addr, error) {
	lookup := f.LookupIP
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	switch network {
	case "tcp4", "udp4":
		return lookup(ctx, "ip4", host)
	case "tcp6", "udp6":
		return lookup(ctx, "ip6", host)
	}
	return lookup(ctx, "ip", host)
}
