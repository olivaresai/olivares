// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// THE SESSION'S REFUSALS ARE POLICY-ROUTING RULES.
//
// A refusal is a FIB rule of the session's namespace (the helper holds CAP_NET_ADMIN there; the tool
// holds no capability and its socket filter refuses netlink), not a route: a rule matches the
// destination before any table is consulted, so an IPv6 link-local destination scoped to the
// session's interface (fe80::...%eth0), which a reject route does not match (the kernel looks such a
// destination up by its interface), is refused as well. A refused connection or datagram fails with
// EACCES before it leaves the session. The kernel's local table (priority 0) comes first, so the
// session's own loopback and addresses are untouched.
//
//	 50  a metadata service the host names as its resolver (route_dns_linux.go), its port 53: the
//	     main table
//	100  prohibit each single address: the server's own, the metadata services (also one inside
//	     the session's own network)
//	200  the stack's DNS, 169.254.1.3 port 53, and nothing else of the session's own network: the
//	     main table. The gateway needs no rule (the kernel reaches a next hop by ARP, not by rules),
//	     and pasta, which maps no gateway, would pass a connection to 169.254.1.2 to a host of
//	     that address on the server's own link.
//	300  prohibit each network: link-local, the container networks
//	400  prohibit everything (0.0.0.0/0, ::/0) when the server's network could not be read or the
//	     engine is gone. Its own priority: the kernel takes a rule with no destination length for
//	     the same rule as any other of its priority and action, both when it adds one (EEXIST) and
//	     when it deletes one.

const (
	rulePrefResolver   = 50
	rulePrefSingle     = 100
	rulePrefSession    = 200
	rulePrefNetwork    = 300
	rulePrefEverywhere = 400

	// fib_rule_hdr actions and FIB rule attributes (linux/fib_rules.h).
	frActToTbl    = 1
	frActProhibit = 8
	fraDst        = 1
	fraPriority   = 6
	fraTable      = 15
	fraDportRange = 24
)

// sessionAllowance is the one destination of the session's own network a rule keeps routed: the
// stack's DNS (route_linux.go routeDNS), its port 53, which is every allowance's port.
var sessionAllowance = struct {
	prefix netip.Prefix
	port   uint16
}{netip.MustParsePrefix(routeDNS + "/32"), 53}

// rulePref is the priority of the refusal of p: a single address before the stack's DNS, a network
// after it, everything last.
func rulePref(p netip.Prefix) uint32 {
	switch p.Bits() {
	case p.Addr().BitLen():
		return rulePrefSingle
	case 0:
		return rulePrefEverywhere
	}
	return rulePrefNetwork
}

// allowSessionNetwork adds the rules that keep DNS routed ahead of the refusals: the stack's
// (sessionAllowance), and that of each of resolvers, the host's own among the metadata services.
func allowSessionNetwork(resolvers []netip.Prefix) error {
	if err := changeRules(unix.RTM_NEWRULE, frActToTbl, rulePrefResolver, resolvers); err != nil {
		return err
	}
	return changeRules(unix.RTM_NEWRULE, frActToTbl, rulePrefSession, []netip.Prefix{sessionAllowance.prefix})
}

// prohibitRoutes refuses each prefix in the session's namespace.
func prohibitRoutes(prefixes []netip.Prefix) error {
	for _, p := range prefixes {
		if err := changeRules(unix.RTM_NEWRULE, frActProhibit, rulePref(p), []netip.Prefix{p}); err != nil {
			return err
		}
	}
	return nil
}

// liftRoutes removes the refusal of each prefix.
func liftRoutes(prefixes []netip.Prefix) error {
	for _, p := range prefixes {
		if err := changeRules(unix.RTM_DELRULE, frActProhibit, rulePref(p), []netip.Prefix{p}); err != nil {
			return err
		}
	}
	return nil
}

func changeRules(kind uint16, action byte, pref uint32, prefixes []netip.Prefix) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	for i, p := range prefixes {
		if err := changeRule(fd, kind, action, pref, uint32(i+1), p.Masked()); err != nil {
			return fmt.Errorf("refusal rule %s: %w", p, err)
		}
	}
	return nil
}

// changeRule sends one RTM_NEWRULE or RTM_DELRULE: «to p prohibit» (or «to p lookup main») at pref.
func changeRule(fd int, kind uint16, action byte, pref, seq uint32, p netip.Prefix) error {
	addr := p.Addr().Unmap()
	family := byte(unix.AF_INET6)
	if addr.Is4() {
		family = unix.AF_INET
	}
	dst := addr.AsSlice()
	attrs := []struct {
		kind uint16
		data []byte
	}{{fraDst, dst}, {fraPriority, u32(pref)}}
	if action == frActToTbl {
		ports := make([]byte, 4)
		binary.NativeEndian.PutUint16(ports[0:], sessionAllowance.port)
		binary.NativeEndian.PutUint16(ports[2:], sessionAllowance.port)
		attrs = append(attrs, struct {
			kind uint16
			data []byte
		}{fraTable, u32(unix.RT_TABLE_MAIN)}, struct {
			kind uint16
			data []byte
		}{fraDportRange, ports})
	}
	const hdr = 12 // struct fib_rule_hdr
	msgLen := unix.SizeofNlMsghdr + hdr
	for _, a := range attrs {
		msgLen += rtaAlign(unix.SizeofRtAttr + len(a.data))
	}
	b := make([]byte, msgLen)
	ne := binary.NativeEndian
	ne.PutUint32(b[0:], uint32(msgLen))
	ne.PutUint16(b[4:], kind)
	flags := uint16(unix.NLM_F_REQUEST | unix.NLM_F_ACK)
	if kind == unix.RTM_NEWRULE {
		flags |= unix.NLM_F_CREATE | unix.NLM_F_EXCL
	}
	ne.PutUint16(b[6:], flags)
	ne.PutUint32(b[8:], seq)
	r := b[unix.SizeofNlMsghdr:]
	r[0] = family         // family
	r[1] = byte(p.Bits()) // dst_len
	r[4] = unix.RT_TABLE_UNSPEC
	if action == frActToTbl {
		r[4] = unix.RT_TABLE_MAIN
	}
	r[7] = action
	off := unix.SizeofNlMsghdr + hdr
	for _, a := range attrs {
		l := unix.SizeofRtAttr + len(a.data)
		ne.PutUint16(b[off:], uint16(l))
		ne.PutUint16(b[off+2:], a.kind)
		copy(b[off+unix.SizeofRtAttr:], a.data)
		off += rtaAlign(l)
	}
	if err := unix.Sendto(fd, b, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	reply := make([]byte, 4096)
	for {
		n, _, err := unix.Recvfrom(fd, reply, 0)
		if err != nil {
			return err
		}
		msgs, err := syscall.ParseNetlinkMessage(reply[:n])
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.Header.Seq != seq || m.Header.Type != syscall.NLMSG_ERROR || len(m.Data) < 4 {
				continue
			}
			// Every add and delete is exact: the session's namespace is new, and its helper keeps the
			// one list of what it installed (refusedRoutes). A rule the kernel says exists, or does
			// not, is an error, never taken for done.
			if errno := int32(ne.Uint32(m.Data[0:4])); errno != 0 {
				return unix.Errno(-errno)
			}
			return nil
		}
	}
}

func u32(v uint32) []byte {
	b := make([]byte, 4)
	binary.NativeEndian.PutUint32(b, v)
	return b
}

func rtaAlign(n int) int { return (n + unix.RTA_ALIGNTO - 1) &^ (unix.RTA_ALIGNTO - 1) }
