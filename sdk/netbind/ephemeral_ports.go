// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"context"
	"log/slog"
	"net"
	"runtime"
	"strconv"
)

type portRange struct {
	low, high int
}

// selinuxNamedEphemeralTCPPorts lists TCP port ranges that SELinux targeted
// and reference policies label with service-specific port types instead of
// ephemeral_port_t (or unreserved_port_t above 60999), even though they fall
// inside Linux's default ephemeral range (32768-60999) or dynamic port range.
//
// When a confined service binds port 0, Linux selects an ephemeral port without
// triggering a name_bind check, and confined peers rely on
// ephemeral_port_t:tcp_socket name_connect. If the kernel hands out one of
// these service-labeled holes (for example 38465, gluster_port_t), peer
// connects fail with an SELinux AVC denial.
//
// Derived from Fedora/RHEL selinux-policy and upstream refpolicy
// policy/modules/kernel/corenetwork.te.in, plus common service modules
// (MySQL X Protocol and GlusterFS brick ports).
var selinuxNamedEphemeralTCPPorts = []portRange{
	{33060, 33060}, // mysqld_port_t (MySQL X Protocol)
	{35357, 35357}, // keystone_port_t
	{38465, 38469}, // gluster_port_t
	{40040, 40040}, // cluster_port_t
	{43273, 43273}, // gear_port_t
	{49000, 49000}, // matahari_port_t
	{49152, 49251}, // virt_migration_port_t (49152-49216) and GlusterFS bricks (49152-49251)
	{50000, 50000}, // hplip_port_t
	{50002, 50002}, // hplip_port_t
	{50006, 50008}, // cluster_port_t
	{50010, 50010}, // hadoop_datanode_port_t
	{51235, 51235}, // certmaster_port_t
	{51954, 51954}, // isns_port_t
	{60000, 60000}, // postgrey_port_t
	{63132, 63164}, // mysqld_port_t
}

const maxEphemeralPortRetries = 64

// hostOS is a variable so that a test can stand in for another system.
var hostOS = runtime.GOOS

// IsReservedSELinuxEphemeralPort reports whether TCP port falls in a known
// SELinux service-specific port assignment overlapping the Linux ephemeral or
// dynamic port range.
func IsReservedSELinuxEphemeralPort(port int) bool {
	for _, r := range selinuxNamedEphemeralTCPPorts {
		if port >= r.low && port <= r.high {
			return true
		}
	}
	return false
}

// isEphemeralTCPRequest reports whether network/addr asks the kernel to pick
// an ephemeral TCP port (port 0 or omitted port after ':').
func isEphemeralTCPRequest(network, addr string) bool {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return false
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return port == "0" || port == ""
}

func boundTCPPort(addr net.Addr) (int, bool) {
	if addr == nil {
		return 0, false
	}
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp.Port, true
	}
	_, portText, err := net.SplitHostPort(addr.String())
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return 0, false
	}
	return port, true
}

// ListenAvoidReservedEphemeral invokes open to acquire a TCP listener. On Linux,
// when network/addr asks the kernel for an ephemeral port (port 0), it retries if
// the assigned port matches IsReservedSELinuxEphemeralPort, holding rejected
// listeners open during the loop so the kernel hands out a distinct port on each
// attempt, and closing them before returning. It does not ask whether the host
// runs SELinux: a container on such a host cannot see it.
//
// Avoiding a labeled port is a preference, never a reason to refuse the bind:
// when the retries run out, or the kernel gives no further socket, the last
// labeled port is used and one warning names it.
//
// Explicit non-zero ports, non-TCP networks and other systems, which have no
// SELinux, pass through to open once.
func ListenAvoidReservedEphemeral(ctx context.Context, network, addr string, open func(ctx context.Context, network, addr string) (net.Listener, error)) (net.Listener, error) {
	if !isEphemeralTCPRequest(network, addr) || hostOS != "linux" {
		return open(ctx, network, addr)
	}
	var rejected []net.Listener
	defer func() {
		for _, r := range rejected {
			_ = r.Close()
		}
	}()
	for len(rejected) < maxEphemeralPortRetries {
		ln, err := open(ctx, network, addr)
		if err != nil {
			if len(rejected) == 0 || ctx.Err() != nil {
				return nil, err
			}
			break
		}
		port, ok := boundTCPPort(ln.Addr())
		if !ok || !IsReservedSELinuxEphemeralPort(port) {
			return ln, nil
		}
		rejected = append(rejected, ln)
	}
	last := rejected[len(rejected)-1]
	rejected = rejected[:len(rejected)-1]
	port, _ := boundTCPPort(last.Addr())
	slog.WarnContext(ctx, "netbind: no ephemeral TCP port without an SELinux service label was available; using a labeled one, and SELinux may deny confined programs that connect to it",
		"port", port, "attempts", len(rejected)+1)
	return last, nil
}
