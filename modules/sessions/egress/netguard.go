// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"
)

// THE NETWORK IS THE ORGANISATION'S; THE SERVER ITSELF IS NOT.
//
// A session reaches the organisation's network and the internet (proxy_open.go). It never reaches
// the server it runs on, nor what the server alone can reach: the proxy runs in the engine, so a
// destination is refused, after its name resolved and as it is connected, when it is
//   - the server's own loopback (or the unspecified address, which connects to the server itself);
//   - a cloud metadata service (metadataAddrs), which hands the server's cloud credentials to
//     whoever asks;
//   - any other link-local address (169.254.0.0/16, fe80::/10), which only this machine's own
//     link reaches;
//   - an address of the server's own interfaces, whatever listens there;
//   - an address inside a container network the engine is attached to (a Compose or bridge
//     network, where a database is published to the engine and not to the organisation's LAN);
// and an IPv4-mapped IPv6 form of any of these. The refusal names which, never an address. The
// server's addresses and networks are read again for each dial (at most hostNetworkTTL old), so a
// DHCP renewal or a network created during a session counts; when they cannot be read, the dial is
// refused.

// The categories a refusal names.
const (
	refusedLoopback  = "the server's own loopback"
	refusedMetadata  = "the cloud metadata service"
	refusedLinkLocal = "a link-local address of the server's own link"
	refusedOwn       = "the server's own network"
	refusedContainer = "the server's container network"
	// refusedUnreadable is a dial refused because the server's own addresses could not be read:
	// without them no destination can be told apart from the server, so none is reached (fail closed).
	refusedUnreadable = "the server's own network could not be read"
)

// metadataAddrs are the fixed addresses of the clouds' metadata and host-control services: the one
// list, which the proxy, the session's route and the grants (GrantRefused) all read.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),    // AWS, Azure, Google Cloud, Oracle Cloud and others
	netip.MustParseAddr("fd00:ec2::254"),      // AWS EC2 over IPv6, a unique local address
	netip.MustParseAddr("fd00:ec2::23"),       // AWS EKS Pod Identity over IPv6, a unique local address
	netip.MustParseAddr("fd20:ce::254"),       // Google Compute Engine over IPv6, a unique local address
	netip.MustParseAddr("fd00:c1::a9fe:a9fe"), // Oracle Cloud over IPv6, a unique local address
	netip.MustParseAddr("fd00:a9fe:a9fe::1"),  // Akamai (Linode) over IPv6, a unique local address
	netip.MustParseAddr("fd00:42::42"),        // Scaleway over IPv6, a unique local address
	netip.MustParseAddr("100.100.100.200"),    // Alibaba Cloud ECS, in the shared (CGNAT) range
	netip.MustParseAddr("168.63.129.16"),      // Azure's wire server, a public address
	netip.MustParseAddr("192.0.0.192"),        // Oracle Cloud's earlier address
}

// networkGuard is what the server holds: its own addresses and the container networks it is
// attached to.
type networkGuard struct {
	own     []netip.Addr
	private []netip.Prefix
}

// refuses names why a session may not reach ip, or "" when it may. An address written with a zone
// (fd00::1%eth0) is that address: the kernel heeds a zone on a link-local one only.
func (g networkGuard) refuses(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	switch {
	case !ip.IsValid() || ip.IsLoopback() || ip.IsUnspecified():
		return refusedLoopback
	case slices.Contains(metadataAddrs, ip):
		return refusedMetadata
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
		return refusedLinkLocal
	case slices.Contains(g.own, ip):
		return refusedOwn
	}
	for _, p := range g.private {
		if p.Contains(ip) {
			return refusedContainer
		}
	}
	return ""
}

// inContainer reports whether the engine runs in a container (Docker, Podman).
func inContainer() bool {
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	return os.Getenv("container") != ""
}

// hostNetworkGuard reads the engine's interfaces: every address of them is the server's own; the
// network of a container bridge (containerBridges) is a container network; and an engine in a
// container with a network of its own (no container bridge of the host in sight) is on container
// networks only, so each of its interfaces' networks is one. An engine in a container on the
// host's network sees the host's interfaces, its bridges among them, and is treated as the host. An interface or address list that cannot be read
// is an error: the guard is never built from part of the server.
func hostNetworkGuard() (networkGuard, error) {
	var g networkGuard
	ifaces, err := net.Interfaces()
	if err != nil {
		return g, err
	}
	containerOnly := inContainer()
	names := make([]string, len(ifaces))
	for i, iface := range ifaces {
		names[i] = iface.Name
	}
	bridges, err := containerBridges(names)
	if err != nil {
		return networkGuard{}, err
	}
	if len(bridges) > 0 {
		containerOnly = false
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return networkGuard{}, err
		}
		loopback := iface.Flags&net.FlagLoopback != 0
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			g.own = append(g.own, ip)
			ones, _ := n.Mask.Size()
			if !loopback && !ip.IsLinkLocalUnicast() && (bridges[iface.Name] || containerOnly) {
				g.private = append(g.private, netip.PrefixFrom(ip, ones).Masked())
			}
		}
	}
	return g, nil
}

// hostNetworkTTL is how old the server's addresses may be when a dial is checked against them.
const hostNetworkTTL = time.Second

var (
	hostNetworkMu   sync.Mutex
	readHostNetwork = hostNetworkGuard
	// hostNetworkGen changes each time a test names the server's network (SetHostNetworkForTest):
	// every source reads again, keeping nothing read before.
	hostNetworkGen uint64
)

// guardSource gives each dial the server's network as it is now: read again when the last read is
// older than ttl, never kept after a failed read.
type guardSource struct {
	mu   sync.Mutex
	read func() (networkGuard, error)
	ttl  time.Duration
	at   time.Time
	gen  uint64
	g    networkGuard
	ok   bool
}

// hostGuardSource reads the engine's own interfaces (readHostNetwork).
func hostGuardSource() *guardSource {
	return &guardSource{ttl: hostNetworkTTL, read: func() (networkGuard, error) {
		hostNetworkMu.Lock()
		read := readHostNetwork
		hostNetworkMu.Unlock()
		return read()
	}}
}

// staticGuardSource always gives g: for a test that names the server's network.
func staticGuardSource(g networkGuard) *guardSource {
	return &guardSource{ttl: time.Hour, read: func() (networkGuard, error) { return g, nil }}
}

// current is the server's network no older than ttl, or the read's error.
func (s *guardSource) current() (networkGuard, error) {
	hostNetworkMu.Lock()
	gen := hostNetworkGen
	hostNetworkMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ok && s.gen == gen && time.Since(s.at) < s.ttl {
		return s.g, nil
	}
	g, err := s.read()
	if err != nil {
		s.ok = false
		return networkGuard{}, err
	}
	s.g, s.at, s.gen, s.ok = g, time.Now(), gen, true
	return g, nil
}

// SetHostNetworkForTest makes the server's own addresses and container networks what a test says,
// so a test can put a server of the organisation's network on this host's own address. It returns
// the function that restores the host's. Tests only.
func SetHostNetworkForTest(own []netip.Addr, private []netip.Prefix) (restore func()) {
	hostNetworkMu.Lock()
	defer hostNetworkMu.Unlock()
	saved := readHostNetwork
	readHostNetwork = func() (networkGuard, error) { return networkGuard{own: own, private: private}, nil }
	hostNetworkGen++
	return func() {
		hostNetworkMu.Lock()
		defer hostNetworkMu.Unlock()
		readHostNetwork = saved
		hostNetworkGen++
	}
}

// routePrefixes are the networks a session's own route (route_linux.go) is refused, as prohibit routes
// in its namespace: link-local, IPv4 and IPv6 (the session's own 169.254.1.0/24 stays routed), the
// metadata services, every address the server holds, its link-local ones included (an IPv6 fe80
// address pasta reaches on its interface, an IPv4 one inside 169.254.1.0/24, which a /32 refuses
// within the session's own network), and its container networks. The session's loopback is its
// own; the host's is never mapped into it.
func (g networkGuard) routePrefixes() []netip.Prefix {
	out := []netip.Prefix{netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fe80::/10")}
	for _, m := range metadataAddrs {
		out = append(out, netip.PrefixFrom(m, m.BitLen()))
	}
	for _, a := range g.own {
		if a.IsLoopback() {
			continue
		}
		a = a.WithZone("")
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return append(out, g.private...)
}
