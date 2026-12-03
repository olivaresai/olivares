// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bufio"
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// The machine's fully qualified name, as `hostname -f` gives it: the package prints
// https://<that name>:8443/setup after install, so the server's own certificate must carry it.
// A short host name is qualified the way the C library does: its canonical name in /etc/hosts
// (the first name of the line that lists it), else the resolver's canonical name for it with
// the system's search domains, asked once with a short bound so a start never waits on DNS.
var (
	osHostname = os.Hostname
	hostsFile  = "/etc/hosts"
	fqdnLookup = func(ctx context.Context, host string) (string, error) {
		return net.DefaultResolver.LookupCNAME(ctx, host)
	}
	fqdnLookupTime = 2 * time.Second
)

// machineFQDN is this machine's fully qualified name, or "" when it has none: a host name that
// already has a dot is its own; a short one is qualified as above, and only by a name whose
// first label is the host name itself.
func machineFQDN() string {
	host, err := osHostname()
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if err != nil || host == "" || host == "localhost" {
		return ""
	}
	if strings.Contains(host, ".") {
		return host
	}
	if name := hostsCanonical(host); name != "" {
		return name
	}
	ctx, cancel := context.WithTimeout(context.Background(), fqdnLookupTime)
	defer cancel()
	name, err := fqdnLookup(ctx, host)
	if err != nil {
		return ""
	}
	return qualifies(host, name)
}

// hostsCanonical is the canonical name /etc/hosts gives host: the first name on a line that
// lists host among its names.
func hostsCanonical(host string) string {
	f, err := os.Open(hostsFile)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, name := range fields[1:] {
			if strings.EqualFold(name, host) {
				return qualifies(host, fields[1])
			}
		}
	}
	return ""
}

// qualifies returns name, lowercased and without a final dot, when it is a qualified name of
// host (its first label is host and it has a dot), and "" otherwise.
func qualifies(host, name string) string {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	first, rest, dotted := strings.Cut(name, ".")
	if !dotted || rest == "" || first != host || strings.HasPrefix(rest, "localdomain") || name == "localhost.localdomain" {
		return ""
	}
	return name
}

// MachinePasskeyName is the name of this machine a passkey can hold when the server declares no
// address: its fully qualified name (the one the package prints after install), else, for a host
// name of one label, its mDNS name, <host>.local. Both are on the leaf the server makes for
// itself (machineTLSNames). "" when the machine has neither (no host name, or localhost).
func MachinePasskeyName() string {
	if fqdn := machineFQDN(); fqdn != "" {
		return fqdn
	}
	host, err := osHostname()
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if err != nil || host == "" || host == "localhost" {
		return ""
	}
	if !strings.Contains(host, ".") {
		return host + ".local"
	}
	return host
}
