// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

const routeRulesProbeEnv = "OLIVARES_TEST_ROUTE_RULES_PROBE"

// The session's route refuses every cloud metadata service on every port, except the DNS of one the
// host names as its resolver. The kernel says so here, in a network namespace of the test's own,
// where the main table, which routes whatever no rule refuses, answers EHOSTUNREACH: that tells a
// refusal (EACCES) from a route, and no packet leaves.
func TestTheRouteRefusesTheMetadataServicesButTheHostsResolver(t *testing.T) {
	if os.Getenv(routeRulesProbeEnv) == "" {
		ctx, cancel := context.WithTimeout(t.Context(), testHangBound)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), routeRulesProbeEnv+"=1")
		// The session helper writes the rules as root of its own user namespace; so does the probe.
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		}
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
			t.Fatalf("in a network namespace of its own: %v\n%s", err, out)
		}
		return
	}
	mainTableUnreachable(t)
	// A resolver named twice gets one rule: the kernel refuses a second one alike.
	conf := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(conf, []byte("# Azure, and Google Cloud over IPv6\nnameserver 168.63.129.16\nnameserver ::ffff:168.63.129.16\n"+
		"nameserver fd20:ce::254\nnameserver fe80::1%eth0\nnameserver 192.0.2.53\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := allowSessionNetwork(metadataNameservers(conf)); err != nil {
		t.Fatal(err)
	}
	if err := prohibitRoutes(networkGuard{}.routePrefixes()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		address string
		want    error
	}{
		{"169.254.169.254:80", unix.EACCES}, {"169.254.169.254:53", unix.EACCES},
		{"[fd00:ec2::254]:80", unix.EACCES}, {"[fd00:ec2::254]:53", unix.EACCES},
		{"[fd00:ec2::23]:80", unix.EACCES}, {"[fd00:ec2::23]:53", unix.EACCES},
		{"[fd20:ce::254]:80", unix.EACCES}, {"[fd20:ce::254]:53", unix.EHOSTUNREACH},
		{"[fd00:c1::a9fe:a9fe]:80", unix.EACCES}, {"[fd00:c1::a9fe:a9fe]:53", unix.EACCES},
		{"[fd00:a9fe:a9fe::1]:80", unix.EACCES}, {"[fd00:a9fe:a9fe::1]:53", unix.EACCES},
		{"[fd00:42::42]:80", unix.EACCES}, {"[fd00:42::42]:53", unix.EACCES},
		{"100.100.100.200:80", unix.EACCES}, {"100.100.100.200:53", unix.EACCES}, {"100.96.0.96:80", unix.EACCES},
		{"168.63.129.16:80", unix.EACCES}, {"168.63.129.16:32526", unix.EACCES}, {"168.63.129.16:53", unix.EHOSTUNREACH},
		{"192.0.0.192:80", unix.EACCES}, {"192.0.0.192:53", unix.EACCES},
		// The stack's DNS is kept the same way; nobody's address is not refused.
		{routeDNS + ":80", unix.EACCES}, {routeDNS + ":53", unix.EHOSTUNREACH},
		{"192.0.2.1:80", unix.EHOSTUNREACH}, {"[2001:db8::1]:80", unix.EHOSTUNREACH},
	} {
		if err := askRouteTo(t, netip.MustParseAddrPort(tc.address)); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.address, err, tc.want)
		}
	}
}

// askRouteTo connects a datagram socket to a, which sends nothing: the kernel only looks for a route.
func askRouteTo(t *testing.T, a netip.AddrPort) error {
	t.Helper()
	family, to := unix.AF_INET, unix.Sockaddr(&unix.SockaddrInet4{Port: int(a.Port())})
	if a.Addr().Is4() {
		to.(*unix.SockaddrInet4).Addr = a.Addr().As4()
	} else {
		family, to = unix.AF_INET6, &unix.SockaddrInet6{Port: int(a.Port()), Addr: a.Addr().As16()}
	}
	fd, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if family == unix.AF_INET6 {
		// This namespace has no IPv6 address, and without a source the kernel stops before the route.
		if err := errors.Join(unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_FREEBIND, 1),
			unix.Bind(fd, &unix.SockaddrInet6{Addr: netip.MustParseAddr("2001:db8::2").As16()})); err != nil {
			t.Fatal(err)
		}
	}
	return unix.Connect(fd, to)
}

// mainTableUnreachable gives the namespace's main table the route «unreachable default», for IPv4
// and for IPv6.
func mainTableUnreachable(t *testing.T) {
	t.Helper()
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	for _, family := range []uint8{unix.AF_INET, unix.AF_INET6} {
		var request bytes.Buffer
		if err := binary.Write(&request, binary.NativeEndian, struct {
			Header unix.NlMsghdr
			Route  unix.RtMsg
		}{
			unix.NlMsghdr{Len: unix.SizeofNlMsghdr + unix.SizeofRtMsg, Type: unix.RTM_NEWROUTE,
				Flags: unix.NLM_F_REQUEST | unix.NLM_F_ACK | unix.NLM_F_CREATE | unix.NLM_F_EXCL},
			unix.RtMsg{Family: family, Table: unix.RT_TABLE_MAIN, Protocol: unix.RTPROT_STATIC, Type: unix.RTN_UNREACHABLE},
		}); err != nil {
			t.Fatal(err)
		}
		if err := unix.Sendto(fd, request.Bytes(), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 4096)
		n, _, err := unix.Recvfrom(fd, reply, 0)
		if err != nil || n < unix.SizeofNlMsghdr+4 {
			t.Fatalf("the kernel's answer: %d bytes, %v", n, err)
		}
		if errno := -int32(binary.NativeEndian.Uint32(reply[unix.SizeofNlMsghdr:])); errno != 0 {
			t.Fatalf("unreachable default, family %d: %v", family, unix.Errno(errno))
		}
	}
}
