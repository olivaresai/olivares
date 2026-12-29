// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// A session reads the host's /etc/resolv.conf. A resolver the host names on its own loopback
// (systemd-resolved's 127.0.0.53, a local dnsmasq or unbound) is, inside the session's namespace,
// the session's own loopback, where nothing answers: the namespace helper answers there instead,
// relaying each query to the stack's DNS address, which the stack forwards to the host's resolver.
// A resolver on the network is reached over the route as it is. One that is a cloud's metadata
// service too (Azure's 168.63.129.16, Google Cloud's and Oracle Cloud's 169.254.169.254) is refused
// but for DNS: its port 53 stays routed (allowSessionNetwork).
//
// The file can be replaced while the session runs: NetworkManager writes a new one and renames it
// over the old. The session may read the file that was there when it started, not the new one: a
// Landlock grant is on the file, and one on /etc would open the server's configuration in it. A
// resolver that may not read the file asks 127.0.0.1 (resolv.conf(5); glibc, musl and Go alike), so
// the helper always answers there (fallbackNameserver), from the nameservers the file names now
// (currentResolvers).
// ponytail: a short name is then completed with the domain of the server's own host name, not with
// the new file's search list; a view of /etc of the session's own, if that list is ever needed.

// resolvConf is the file the session's resolver reads; a variable for tests.
var resolvConf = "/etc/resolv.conf"

const (
	// fallbackNameserver is where a resolver that cannot read resolv.conf asks.
	fallbackNameserver = "127.0.0.1:53"
	// stackDNS is where the stack answers with the host's resolver.
	stackDNS = routeDNS + ":53"
)

// loopbackNameservers are the nameservers of resolv.conf on a loopback address, each with DNS's
// port 53.
func loopbackNameservers(path string) []string {
	var out []string
	for _, ip := range nameservers(path) {
		if ip.IsLoopback() {
			out = append(out, net.JoinHostPort(ip.String(), "53"))
		}
	}
	return out
}

// metadataNameservers are the nameservers of resolv.conf that are a cloud metadata service too,
// each once.
func metadataNameservers(path string) []netip.Prefix {
	var out []netip.Prefix
	for _, ip := range nameservers(path) {
		if p := netip.PrefixFrom(ip, ip.BitLen()); slices.Contains(metadataAddrs, ip) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// nameservers are the addresses resolv.conf names. A scoped one (fe80::1%eth0) is left out: it is
// never loopback nor a metadata service.
func nameservers(path string) []netip.Addr {
	f, err := os.Open(path) // #nosec G304 -- the system resolver configuration
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []netip.Addr
	s := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		if ip, err := netip.ParseAddr(fields[1]); err == nil && ip.Zone() == "" {
			out = append(out, ip.Unmap())
		}
	}
	return out
}

// currentResolvers are where a query to fallbackNameserver goes, read for each query: the
// nameservers the file at path names now, in its order, a loopback one through the stack; and last
// the stack, which also reaches one that the session's own route is refused.
func currentResolvers(path string) []string {
	var out []string
	for _, ip := range nameservers(path) {
		to := net.JoinHostPort(ip.String(), "53")
		if ip.IsLoopback() {
			to = stackDNS
		}
		if !slices.Contains(out, to) {
			out = append(out, to)
		}
	}
	if !slices.Contains(out, stackDNS) {
		out = append(out, stackDNS)
	}
	return out
}

// startSessionDNS answers DNS on the session's own loopback: on each loopback nameserver of the file
// at path, through the stack, and on fallbackNameserver, from the file as it is at each query.
func startSessionDNS(path string) (func(), error) {
	named := slices.DeleteFunc(loopbackNameservers(path), func(a string) bool { return a == fallbackNameserver })
	stopNamed, err := startDNSRelays(named, func() []string { return []string{stackDNS} })
	if err != nil {
		return nil, err
	}
	stopFallback, err := startDNSRelays([]string{fallbackNameserver}, func() []string { return currentResolvers(path) })
	if err != nil {
		stopNamed()
		return nil, err
	}
	return func() { stopFallback(); stopNamed() }, nil
}

// dnsRelayTimeout bounds one relayed UDP query, over all the resolvers it is sent to; a resolver
// retries on its own.
const dnsRelayTimeout = 5 * time.Second

// startDNSRelays listens on every address (a loopback nameserver and port 53), over UDP and TCP, and
// relays each query to the first of upstreams that answers. It returns a function that closes them.
// An IPv6 loopback the namespace does not have is skipped; any other failure is returned.
func startDNSRelays(addresses []string, upstreams func() []string) (func(), error) {
	var closers []func()
	closeAll := func() {
		for _, c := range closers {
			c()
		}
	}
	for _, address := range addresses {
		ns, _, _ := net.SplitHostPort(address)
		pc, err := netbind.ListenPacket(context.Background(), "udp", address, netbind.Policy{Component: "sessions", Purpose: "session DNS relay"})
		if err != nil {
			if net.ParseIP(ns).To4() == nil && (errors.Is(err, unix.EADDRNOTAVAIL) || errors.Is(err, unix.EAFNOSUPPORT)) {
				continue
			}
			closeAll()
			return nil, err
		}
		closers = append(closers, func() { _ = pc.Close() })
		go relayDNSPackets(pc, upstreams)
		l, err := netbind.Listen(context.Background(), "tcp", address, netbind.Policy{Component: "sessions", Purpose: "session DNS relay"})
		if err != nil {
			closeAll()
			return nil, err
		}
		closers = append(closers, func() { _ = l.Close() })
		go relayDNSStreams(l, upstreams)
	}
	return closeAll, nil
}

func relayDNSPackets(pc net.PacketConn, upstreams func() []string) {
	buf := make([]byte, 65535)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				logRelayFailure("DNS read", err)
			}
			return
		}
		query := append([]byte(nil), buf[:n]...)
		go func() {
			to := upstreams()
			for _, upstream := range to {
				if answer, err := askDNS(upstream, query, dnsRelayTimeout/time.Duration(len(to))); err == nil {
					_, _ = pc.WriteTo(answer, from)
					return
				}
			}
		}()
	}
}

// askDNS sends query to upstream over UDP and returns its answer, within timeout.
func askDNS(upstream string, query []byte, timeout time.Duration) ([]byte, error) {
	c, err := net.DialTimeout("udp", upstream, timeout)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	if _, err := c.Write(query); err != nil {
		return nil, err
	}
	answer := make([]byte, 65535)
	n, err := c.Read(answer)
	return answer[:n], err
}

// dialDNS connects to the first of upstreams that accepts, over TCP, within dnsRelayTimeout.
func dialDNS(upstreams []string) (net.Conn, error) {
	err := errors.New("no resolver")
	for _, upstream := range upstreams {
		var c net.Conn
		if c, err = net.DialTimeout("tcp", upstream, dnsRelayTimeout/time.Duration(len(upstreams))); err == nil {
			return c, nil
		}
	}
	return nil, err
}

func relayDNSStreams(l net.Listener, upstreams func() []string) {
	for {
		client, err := l.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				logRelayFailure("DNS accept", err)
			}
			return
		}
		go func() {
			defer client.Close()
			server, err := dialDNS(upstreams())
			if err != nil {
				return
			}
			defer server.Close()
			done := make(chan struct{})
			go func() { _, _ = io.Copy(server, client); _ = server.(*net.TCPConn).CloseWrite(); close(done) }()
			_, _ = io.Copy(client, server)
			<-done
		}()
	}
}

// waitRouted waits until the namespace has its route: an interface other than loopback that is up
// and holds the session's address. The stack has configured it before it answers; this holds the
// tool back until the kernel shows it.
func waitRouted(deadline time.Time) error {
	for {
		ifaces, err := net.Interfaces()
		if err != nil {
			return err
		}
		for _, iface := range ifaces {
			if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if n, ok := a.(*net.IPNet); ok && n.IP.Equal(net.ParseIP(routeGuestAddress)) {
					return nil
				}
			}
		}
		if time.Now().After(deadline) {
			return errors.New("the session's network interface did not come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
