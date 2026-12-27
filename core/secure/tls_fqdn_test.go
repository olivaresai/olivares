// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// fqdnMachine makes this test's machine: its host name, its /etc/hosts and its resolver.
func fqdnMachine(t *testing.T, host, hosts string, lookup func(context.Context, string) (string, error)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(path, []byte(hosts), 0o644); err != nil {
		t.Fatal(err)
	}
	oldHost, oldFile, oldLookup, oldTime := osHostname, hostsFile, fqdnLookup, fqdnLookupTime
	osHostname = func() (string, error) { return host, nil }
	hostsFile, fqdnLookup, fqdnLookupTime = path, lookup, 200*time.Millisecond
	t.Cleanup(func() { osHostname, hostsFile, fqdnLookup, fqdnLookupTime = oldHost, oldFile, oldLookup, oldTime })
}

func noDNS(context.Context, string) (string, error) { return "", errors.New("no DNS") }

func servedLeaf(t *testing.T, certPath, keyPath string) *x509.Certificate {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

// People open the server by the name `hostname -f` gives, and the package prints it where the
// machine has no address. A fresh install's own certificate carries that name, and its authority permits it, whether /etc/hosts or DNS
// qualifies the host name.
func TestAFreshInstallsCertificateCarriesTheAddressTheInstallPrints(t *testing.T) {
	cases := map[string]struct {
		hosts  string
		lookup func(context.Context, string) (string, error)
		want   string
	}{
		"/etc/hosts": {"127.0.0.1 localhost\n127.0.1.1\tolivares.brezo.internal olivares # this machine\n", noDNS, "olivares.brezo.internal"},
		"DNS search domain": {"127.0.0.1 localhost\n", func(context.Context, string) (string, error) {
			return "olivares.corp.example.", nil
		}, "olivares.corp.example"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fqdnMachine(t, "olivares", c.hosts, c.lookup)
			dir := t.TempDir()
			certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
			if _, _, err := EnsureTLSCert(certPath, keyPath); err != nil {
				t.Fatal(err)
			}
			leaf := servedLeaf(t, certPath, keyPath)
			if !slices.Contains(leaf.DNSNames, c.want) || !slices.Contains(leaf.DNSNames, "olivares") {
				t.Fatalf("leaf names %v, want %s beside the host name", leaf.DNSNames, c.want)
			}
			ca := localCACertificate(certPath + ".ca")
			if ca == nil || !caLimited(ca) || !dnsPermitted(ca, c.want) {
				t.Fatalf("the new authority does not permit %s", c.want)
			}
		})
	}
}

// Only a qualified name of this very host counts, and a resolver that does not answer delays
// the start by its short bound only.
func TestOnlyThisHostsQualifiedNameIsAdded(t *testing.T) {
	for answer, want := range map[string]string{
		"olivares.corp.example.": "olivares.corp.example",
		"other.corp.example.":    "",
		"olivares.":              "",
		"olivares.localdomain":   "",
	} {
		fqdnMachine(t, "olivares", "", func(context.Context, string) (string, error) { return answer, nil })
		if got := machineFQDN(); got != want {
			t.Errorf("resolver answers %q: machineFQDN = %q, want %q", answer, got, want)
		}
	}
	fqdnMachine(t, "olivares", "127.0.1.1 other.example olivares\n", noDNS)
	if got := machineFQDN(); got != "" {
		t.Errorf("/etc/hosts names another host first: machineFQDN = %q, want none", got)
	}
	fqdnMachine(t, "olivares.brezo.internal", "", noDNS)
	if got := machineFQDN(); got != "olivares.brezo.internal" {
		t.Errorf("a qualified host name: machineFQDN = %q", got)
	}
	fqdnMachine(t, "olivares", "", func(ctx context.Context, _ string) (string, error) { <-ctx.Done(); return "", ctx.Err() })
	start := time.Now()
	if got := machineFQDN(); got != "" || time.Since(start) > 2*time.Second {
		t.Fatalf("a resolver that never answers: %q after %v", got, time.Since(start))
	}
}

// An install whose authority was limited before its qualified name was one of its names keeps
// that authority, which every device already trusts, and its certificate leaves the name out:
// no device has to trust the server again because of an upgrade.
func TestAnUpgradeKeepsTheAuthorityEveryDeviceTrusts(t *testing.T) {
	fqdnMachine(t, "olivares", "127.0.0.1 localhost\n", noDNS)
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := EnsureTLSCert(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(certPath + ".ca")
	if err != nil {
		t.Fatal(err)
	}
	fqdnMachine(t, "olivares", "127.0.1.1 olivares.brezo.internal olivares\n", noDNS)
	if _, _, err := EnsureTLSCert(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(certPath + ".ca")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("the qualified name replaced the authority every device trusts")
	}
	if leaf := servedLeaf(t, certPath, keyPath); slices.Contains(leaf.DNSNames, "olivares.brezo.internal") {
		t.Fatalf("leaf names %v carry a name the kept authority does not permit", leaf.DNSNames)
	}
}

// The appliance declares its mDNS name (https://<host>.local:8443), the name a passkey needs, and
// the console banner still prints the LAN address and the bare host name answers on the LAN. A
// declared name that is one of this machine's own keeps every name the machine has; a declared
// name of another place is added to them: the LAN still reaches the server by the machine's names.
func TestADeclaredNameOfThisMachineKeepsTheMachinesOtherNames(t *testing.T) {
	fqdnMachine(t, "olivares", "127.0.0.1 localhost\n", noDNS)
	machineDNS, machineIPs := localTLSNames("")
	if !slices.Contains(machineDNS, "olivares") || !slices.Contains(machineDNS, "olivares.local") {
		t.Fatalf("this machine's names = %v, want its host name and its mDNS name", machineDNS)
	}
	for _, declared := range []string{"olivares.local", "OLIVARES.local.", "olivares"} {
		dns, ips := localTLSNames(declared)
		if !slices.Equal(dns, machineDNS) || len(ips) != len(machineIPs) {
			t.Errorf("declared %q: names %v and %d addresses, want the machine's %v and %d", declared, dns, len(ips), machineDNS, len(machineIPs))
		}
	}
	if dns, ips := localTLSNames("console.example.test"); !slices.Equal(dns, append(slices.Clone(machineDNS), "console.example.test")) || len(ips) != len(machineIPs) {
		t.Errorf("a declared name of another place names %v and %d addresses, want the machine's %v, that name, and its %d addresses", dns, len(ips), machineDNS, len(machineIPs))
	}

	fqdnMachine(t, "olivares.corp.example", "127.0.0.1 localhost\n", noDNS)
	if dns, _ := localTLSNames("olivares.corp.example"); !slices.Contains(dns, "olivares.corp.example") || len(dns) < 2 {
		t.Errorf("a declared FQDN that is this machine's names %v, want the machine's names", dns)
	} else if want, _ := localTLSNames(""); !slices.Equal(dns, want) {
		t.Errorf("a declared FQDN that is this machine's names %v, want %v", dns, want)
	}
}

// An install whose authority was made for {localhost, olivares} (an earlier version, the address
// declared as https://olivares:8443) is upgraded to declare https://olivares.local:8443. Its
// authority stays byte for byte, every device keeps trusting it, and the leaf keeps the names it
// permits; olivares.local waits for an administrator to renew the authority.
func TestAnUpgradeKeepsAnAuthorityThatDoesNotPermitTheMDNSName(t *testing.T) {
	fqdnMachine(t, "olivares", "127.0.0.1 localhost\n", noDNS)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	loopback := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	if _, _, err := ensureTLSCert(cert, key, []string{"localhost", "olivares"}, loopback); err != nil {
		t.Fatal(err)
	}
	ca, caKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key+".ca")
	if _, _, err := EnsureTLSCertForHost(cert, key, "olivares.local", false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ca, readTLSFixture(t, cert+".ca")) || !bytes.Equal(caKey, readTLSFixture(t, key+".ca")) {
		t.Fatal("the upgrade replaced the authority every device trusts")
	}
	leaf := servedLeaf(t, cert, key)
	if !slices.Contains(leaf.DNSNames, "olivares") {
		t.Errorf("the leaf lost a name its authority permits: %v", leaf.DNSNames)
	}
	if slices.Contains(leaf.DNSNames, "olivares.local") {
		t.Errorf("the leaf names olivares.local, which its authority does not permit: %v", leaf.DNSNames)
	}
	if names, limited, ok := CAScopeOfFile(cert + ".ca"); !ok || !limited || slices.Contains(names, "olivares.local") {
		t.Errorf("the authority's scope is %v limited=%v ok=%v", names, limited, ok)
	}
	if got := UncoveredNames(cert); !slices.Contains(got, "olivares.local") {
		t.Errorf("uncovered names = %v, want olivares.local among them", got)
	}
}

// DHCP gives the server another LAN address. The authority is kept byte for byte: a LAN address
// never makes it grow, and the leaf keeps the names it permits.
func TestADHCPAddressChangeKeepsTheAuthority(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	names := []string{"localhost", "olivares", "olivares.local"}
	at := func(lan string) []net.IP { return []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback, net.ParseIP(lan)} }
	if _, _, err := ensureTLSCert(cert, key, names, at("192.168.77.80")); err != nil {
		t.Fatal(err)
	}
	ca, caKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key+".ca")
	if _, _, err := ensureTLSCert(cert, key, names, at("192.168.77.81")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ca, readTLSFixture(t, cert+".ca")) || !bytes.Equal(caKey, readTLSFixture(t, key+".ca")) {
		t.Fatal("a new DHCP address replaced the authority")
	}
	leaf := servedLeaf(t, cert, key)
	if !slices.Equal(leaf.DNSNames, names) {
		t.Errorf("the leaf names %v, want %v", leaf.DNSNames, names)
	}
	if slices.ContainsFunc(leaf.IPAddresses, func(ip net.IP) bool { return ip.Equal(net.ParseIP("192.168.77.81")) }) {
		t.Error("the leaf names the new address, which the kept authority does not permit")
	}
	if _, ok := ReadCARotation(cert); ok {
		t.Error("a rotation record was written")
	}
	// The address the authority does not permit is recorded: it makes an administrator's
	// replacement available and is what the console names. Back on the old address, nothing is.
	if got := UncoveredNames(cert); !slices.Equal(got, []string{"192.168.77.81"}) {
		t.Errorf("uncovered names = %v, want the new address", got)
	}
	if _, _, err := ensureTLSCert(cert, key, names, at("192.168.77.80")); err != nil {
		t.Fatal(err)
	}
	if got := UncoveredNames(cert); len(got) != 0 {
		t.Errorf("uncovered names = %v after the address came back, want none", got)
	}
}

// DHCP gives the server another LAN address its kept authority already permits: the leaf already
// names it, as it names every address the authority was made for, so no device notices, nothing is
// re-issued, and the authority stays byte for byte. The address the server left stays named too: a
// device still using it verifies, as it does after a restore onto another machine.
func TestADHCPAddressChangeUnderACoveringAuthorityKeepsTheLeaf(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	names := []string{"localhost", "olivares", "olivares.local"}
	loopback := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	both := append(slices.Clone(loopback), net.ParseIP("192.168.77.80"), net.ParseIP("192.168.77.81"))
	if _, _, err := ensureTLSCert(cert, key, names, both); err != nil {
		t.Fatal(err)
	}
	ca, served := readTLSFixture(t, cert+".ca"), readTLSFixture(t, cert)
	changed, _, err := ensureTLSCert(cert, key, names, append(slices.Clone(loopback), net.ParseIP("192.168.77.81")))
	if err != nil || changed {
		t.Fatalf("the new address: changed=%v, %v; want the leaf as it is", changed, err)
	}
	if !bytes.Equal(ca, readTLSFixture(t, cert+".ca")) {
		t.Fatal("an address the authority permits replaced it")
	}
	if !bytes.Equal(served, readTLSFixture(t, cert)) {
		t.Error("an address the leaf already names re-issued it")
	}
	for _, address := range []string{"192.168.77.81", "192.168.77.80"} {
		if err := verifiesUnder(t, cert, address); err != nil {
			t.Errorf("the leaf does not verify at %s under the kept authority: %v", address, err)
		}
	}
	if got := UncoveredNames(cert); len(got) != 0 {
		t.Errorf("uncovered names = %v, want none", got)
	}
}

// A fresh install that declares its mDNS name makes an authority that permits it, the bare host
// name and the fully qualified name when there is one, from the start.
func TestAFreshInstallsAuthorityPermitsTheMDNSName(t *testing.T) {
	fqdnMachine(t, "olivares", "127.0.0.1 localhost\n127.0.1.1\tolivares.corp.example olivares\n", noDNS)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := EnsureTLSCertForHost(cert, key, "olivares.local", false); err != nil {
		t.Fatal(err)
	}
	names, limited, ok := CAScopeOfFile(cert + ".ca")
	if !ok || !limited {
		t.Fatalf("the fresh authority's scope: limited=%v ok=%v", limited, ok)
	}
	for _, want := range []string{"olivares.local", "olivares", "olivares.corp.example"} {
		if !slices.Contains(names, want) {
			t.Errorf("the fresh authority does not permit %s: %v", want, names)
		}
	}
	// A declared-name install serves only what its authority permits: nothing to replace.
	if got := UncoveredNames(cert); len(got) != 0 {
		t.Errorf("uncovered names = %v, want none", got)
	}
}

// The name a passkey can hold on a server that declares no address: the fully qualified
// name, else the mDNS name of a one-label host, both on the leaf
// the server makes for itself; none for localhost.
func TestMachinePasskeyName(t *testing.T) {
	for _, tc := range []struct{ host, hosts, want string }{
		{"ai.larkspur.example", "", "ai.larkspur.example"},
		{"olivares", "", "olivares.local"},
		{"olivares", "10.0.0.5 olivares.larkspur.example olivares\n", "olivares.larkspur.example"},
		{"localhost", "", ""},
	} {
		fqdnMachine(t, tc.host, tc.hosts, noDNS)
		if got := MachinePasskeyName(); got != tc.want {
			t.Errorf("host %q, hosts %q: MachinePasskeyName = %q, want %q", tc.host, tc.hosts, got, tc.want)
		}
		if tc.want != "" {
			if dns, _ := machineTLSNames(); !slices.Contains(dns, tc.want) {
				t.Errorf("host %q: %q is not on the server's own leaf %v", tc.host, tc.want, dns)
			}
		}
	}
}
