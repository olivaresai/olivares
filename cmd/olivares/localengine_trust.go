// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// On the engine's own host, `olivares login` with no --server finds the engine and trusts the
// certificate of its data directory. Given one of that engine's own addresses with --server
// (https://127.0.0.1:8443, as the backup guide says, or the host's name), every command refused the
// same certificate as untrusted (exit 6), measured on Community 1.0.1 on Debian 13 and AlmaLinux 10.
// localEngineTrust is the one rule every command that reaches an engine shares (cliTransport): an
// address that names this machine's engine is trusted through that engine's certificate, exactly as
// the form without --server is. Nothing else changes: any other address is verified as before, and the
// trust added is this engine's own chain, so whatever else answers on such an address with another
// certificate is still refused.

// localEngineTrust reports the engine on this machine whose certificate the CLI may trust for server,
// and the name to check it as ("" checks server's host), when server names that engine: its listener's
// scheme and port, and a host that is a loopback address (localhost, 127.0.0.1, ::1), the address the
// engine declared, or a name or address its certificate lists that resolves to this machine only. A
// caller that brings its own trust (--ca-cert, --pin-sha256, --insecure, a saved sign-in's) does not
// ask.
func localEngineTrust(server string) (engine servedEngine, serverName string, ok bool) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(server), "/"))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return servedEngine{}, "", false
	}
	engine = localServedEngineFor()
	if engine.origin == "" || engine.caCert == "" {
		return servedEngine{}, "", false
	}
	serverName, ok = servedEngineMatches(server, engine)
	if !ok {
		return servedEngine{}, "", false
	}
	return engine, serverName, true
}

// servedEngineMatches reports whether server names engine on this machine: its listener's
// scheme and port, and a host that is a loopback address, the address the engine declared,
// or a name or address its certificate lists that resolves to this machine only.
func servedEngineMatches(server string, engine servedEngine) (serverName string, ok bool) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(server), "/"))
	if err != nil || u.Scheme == "" || u.Hostname() == "" || engine.origin == "" {
		return "", false
	}
	o, err := url.Parse(engine.origin)
	if err != nil || !strings.EqualFold(o.Scheme, u.Scheme) || cliURLPort(o) != cliURLPort(u) {
		return "", false
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	switch {
	case isLoopbackCLIHost(host):
		// The listener on this machine, by any of its loopback names: checked as the name the
		// no-argument form checks it as when the certificate does not list this one.
		if engine.leaf != nil && engine.leaf.VerifyHostname(host) != nil {
			serverName = engine.serverName
			if serverName == "" && engine.leaf.VerifyHostname(o.Hostname()) == nil {
				serverName = o.Hostname()
			}
		}
		return serverName, true
	case engine.declared != "" && sameHostName(host, engine.declared):
		return "", true
	case certificateListsName(engine.names, host) && hostIsThisMachine(host):
		return "", true
	}
	return "", false
}

// sameHostName compares two hosts: addresses as addresses, names without case.
func sameHostName(a, b string) bool {
	a, b = strings.TrimSuffix(a, "."), strings.TrimSuffix(b, ".")
	if ia, ib := net.ParseIP(a), net.ParseIP(b); ia != nil || ib != nil {
		return ia != nil && ib != nil && ia.Equal(ib)
	}
	return strings.EqualFold(a, b)
}

// certificateListsName reports whether host is one of names, the names and addresses a certificate
// lists by name (servedEngine.names).
func certificateListsName(names []string, host string) bool {
	for _, name := range names {
		if sameHostName(name, host) {
			return true
		}
	}
	return false
}

// hostIsThisMachine reports whether every address host has is this machine's: a loopback address or
// one of its interfaces'. A certificate may list other servers (several hosts, a shared company
// certificate): a name that leads anywhere else is not this engine.
func hostIsThisMachine(host string) bool {
	var addrs []net.IP
	if ip := net.ParseIP(host); ip != nil {
		addrs = []net.IP{ip}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		found, err := lookupHostIPs(ctx, host)
		if err != nil || len(found) == 0 {
			return false
		}
		addrs = found
	}
	own := thisMachineIPs()
	for _, ip := range addrs {
		if ip.IsLoopback() {
			continue
		}
		mine := false
		for _, o := range own {
			if o.Equal(ip) {
				mine = true
				break
			}
		}
		if !mine {
			return false
		}
	}
	return true
}

// lookupHostIPs resolves a host name with the resolver the CLI dials with. A variable so a test can
// stand for one.
var lookupHostIPs = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// thisMachineIPs lists the addresses of this machine's interfaces. A variable so a test can stand for
// a machine.
var thisMachineIPs = func() []net.IP {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n.IP)
		}
	}
	return out
}

// localEngineTrustSaid holds the origins this process already said it trusts the local engine's
// certificate for: a command that makes several requests says it once.
var localEngineTrustSaid sync.Map

// sayLocalEngineTrust is the one line a command prints when it trusts the engine on this machine's
// certificate for an address it was given.
func sayLocalEngineTrust(w io.Writer, server, caCert string) {
	if w == nil {
		return
	}
	if _, said := localEngineTrustSaid.LoadOrStore(server+"\x00"+caCert, true); said {
		return
	}
	_, _ = fmt.Fprintf(w, "%s is the engine on this machine: trusting its certificate (%s)\n", server, caCert)
}
