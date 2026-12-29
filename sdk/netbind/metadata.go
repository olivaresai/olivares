// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"net"
	"net/netip"
	"slices"
)

// metadataAddrs are the fixed addresses of the clouds' metadata and host-control services,
// which hand the machine's own cloud credentials to whoever asks. A connector may not import
// the engine, which keeps the same list in core/egress: a test there holds the two equal.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),    // AWS, Azure, Google Cloud, Oracle Cloud and others
	netip.MustParseAddr("fd00:ec2::254"),      // AWS EC2 over IPv6
	netip.MustParseAddr("fd00:ec2::23"),       // AWS EKS Pod Identity over IPv6
	netip.MustParseAddr("fd20:ce::254"),       // Google Compute Engine over IPv6
	netip.MustParseAddr("fd00:c1::a9fe:a9fe"), // Oracle Cloud over IPv6
	netip.MustParseAddr("fd00:a9fe:a9fe::1"),  // Akamai (Linode) over IPv6
	netip.MustParseAddr("fd00:42::42"),        // Scaleway over IPv6
	netip.MustParseAddr("100.100.100.200"),    // Alibaba Cloud ECS
	netip.MustParseAddr("100.96.0.96"),        // BytePlus and Volcengine ECS
	netip.MustParseAddr("168.63.129.16"),      // Azure's wire server
	netip.MustParseAddr("192.0.0.192"),        // Oracle Cloud's earlier address
}

// MetadataAddrs returns the clouds' metadata and host-control addresses, a copy.
func MetadataAddrs() []netip.Addr { return slices.Clone(metadataAddrs) }

// MetadataAddress reports whether ip is one of MetadataAddrs, or carries one (InnerIPv4).
func MetadataAddress(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(InnerIPv4(ip))
	return ok && slices.Contains(metadataAddrs, a)
}

// nat64Prefix is NAT64's well-known prefix (RFC 6052).
var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

// InnerIPv4 returns the IPv4 address that ip carries, or ip itself. The forms are the IPv4-mapped
// one, NAT64's well-known prefix, 6to4 (2002::/16) and the old IPv4-compatible one (::/96): a
// translator or a tunnel delivers a packet for such an address to the IPv4 one, so who judges an
// address judges that one.
func InnerIPv4(ip net.IP) net.IP {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return ip
	}
	a = a.Unmap()
	if !a.Is6() || a.IsLoopback() || a.IsUnspecified() {
		return a.AsSlice()
	}
	b := a.AsSlice()
	switch {
	case nat64Prefix.Contains(a), [12]byte(b[:12]) == [12]byte{}:
		return b[12:]
	case b[0] == 0x20 && b[1] == 0x02:
		return b[2:6]
	}
	return b
}
