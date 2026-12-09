// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

// The LAN address the tests' machine has (TEST-NET-2: never a real host's).
const addressLAN = "198.51.100.10"

// onTheLAN stands in a machine named ai3, with no fully qualified name, at addressLAN.
func onTheLAN(t *testing.T) {
	t.Helper()
	fqdnMachine(t, "ai3", "127.0.0.1 localhost\n", noDNS)
	old := lanAddresses
	lanAddresses = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr(addressLAN)} }
	t.Cleanup(func() { lanAddresses = old })
}

// A declared address never takes the machine's names out of the certificate: a machine that trusts
// the server's authority verifies it by the declared name, by the machine's name and by its LAN address.
func TestADeclaredAddressKeepsTheMachinesNamesInTheCertificate(t *testing.T) {
	onTheLAN(t)
	for _, declared := range []string{"ai3.larkspur.example", addressLAN, "ai3.local"} {
		t.Run(declared, func(t *testing.T) {
			cert, key := tlsPair(t)
			if _, _, err := EnsureTLSCertForHost(cert, key, declared, false); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{declared, "ai3", "ai3.local", addressLAN, "localhost", "127.0.0.1"} {
				if err := verifiesUnder(t, cert, name); err != nil {
					t.Errorf("declared %s: the server is not verified as %s: %v", declared, name, err)
				}
			}
		})
	}
}

// The authority made for this machine does not cover a name an administrator saves: the save makes
// a new authority, limited to exactly the certificate's names and addresses, published as one
// journaled step with its record (already audited by the save), and the next start keeps it.
func TestSavingAnUncoveredAddressMakesANewAuthorityForItAndTheLAN(t *testing.T) {
	onTheLAN(t)
	cert, key := tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
		t.Fatal(err)
	}
	oldCA, leafKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key)
	const saved = "ai3.larkspur.example"
	// The start before the save: the kept authority leaves the name out and records it.
	if _, _, err := EnsureTLSCertForHost(cert, key, saved, false); err != nil {
		t.Fatal(err)
	}
	if got := UncoveredNames(cert); !slices.Equal(got, []string{saved}) {
		t.Fatalf("uncovered names = %v, want %s", got, saved)
	}

	r, replaced, err := CoverHostWithNewLocalCA(cert, key, saved)
	if err != nil || !replaced {
		t.Fatalf("CoverHostWithNewLocalCA = %v %v, want a new authority", replaced, err)
	}
	if bytes.Equal(oldCA, readTLSFixture(t, cert+".ca")) {
		t.Fatal("the authority that does not cover the saved name was kept")
	}
	if r.OldSHA256 == "" || r.NewSHA256 == "" || r.OldSHA256 == r.NewSHA256 {
		t.Errorf("the replacement reports %+v, want the old and the new fingerprints", r)
	}
	if !bytes.Equal(leafKey, readTLSFixture(t, key)) {
		t.Error("the certificate's key changed: a pin on it would break")
	}
	// Exactly the certificate's names and addresses: no range, no zone, nothing else.
	ca, leaf := caOf(t, cert), servedLeaf(t, cert, key)
	if got, want := slices.Sorted(slices.Values(ca.PermittedDNSDomains)), slices.Sorted(slices.Values(leaf.DNSNames)); !slices.Equal(got, want) {
		t.Errorf("the new authority permits %v, want exactly the certificate's %v", got, want)
	}
	var gotIPs, wantIPs []string
	for _, n := range ca.PermittedIPRanges {
		if ones, bits := n.Mask.Size(); ones != bits {
			t.Errorf("the new authority permits the range %s", n)
		}
		gotIPs = append(gotIPs, n.IP.String())
	}
	for _, ip := range leaf.IPAddresses {
		wantIPs = append(wantIPs, ip.String())
	}
	slices.Sort(gotIPs)
	slices.Sort(wantIPs)
	if !slices.Equal(gotIPs, wantIPs) {
		t.Errorf("the new authority permits the addresses %v, want exactly the certificate's %v", gotIPs, wantIPs)
	}
	for _, name := range []string{saved, "ai3", "ai3.local", addressLAN, "localhost", "::1"} {
		if err := verifiesUnder(t, cert, name); err != nil {
			t.Errorf("under the new authority the server is not verified as %s: %v", name, err)
		}
	}
	if got := UncoveredNames(cert); got != nil {
		t.Errorf("names still uncovered after the replacement: %v", got)
	}
	rotation, ok := ReadCARotation(cert)
	if !ok || !rotation.Recorded || time.Since(rotation.At) > time.Minute {
		t.Errorf("rotation record = %+v ok=%v, want one for the new authority, already audited", rotation, ok)
	}
	// The restart keeps what the save made.
	newCA, newLeaf := readTLSFixture(t, cert+".ca"), readTLSFixture(t, cert)
	if created, _, err := EnsureTLSCertForHost(cert, key, saved, false); err != nil || created {
		t.Fatalf("the restart after the save = created %v, %v; want the saved pair kept", created, err)
	}
	if !bytes.Equal(newCA, readTLSFixture(t, cert+".ca")) || !bytes.Equal(newLeaf, readTLSFixture(t, cert)) {
		t.Error("the restart changed what the save made")
	}
}

func TestLocalLANAddressesExcludesContainerAndVirtualBridges(t *testing.T) {
	cidr := func(raw string) net.Addr {
		t.Helper()
		_, ipnet, err := net.ParseCIDR(raw)
		if err != nil {
			t.Fatal(err)
		}
		ip, _, err := net.ParseCIDR(raw)
		if err != nil {
			t.Fatal(err)
		}
		ipnet.IP = ip
		return ipnet
	}
	got := localLANAddressesFromInterfaces([]localNetInterface{
		{name: "lo", up: true, addrs: []net.Addr{cidr("127.0.0.1/8")}},
		{name: "docker0", up: true, addrs: []net.Addr{cidr("172.17.0.1/16")}},
		{name: "br-0123456789ab", up: true, addrs: []net.Addr{cidr("172.18.0.1/16")}},
		{name: "veth1a2b3c", up: true, addrs: []net.Addr{cidr("172.19.0.2/16")}},
		{name: "podman0", up: true, addrs: []net.Addr{cidr("10.88.0.1/16")}},
		{name: "cni-podman0", up: true, addrs: []net.Addr{cidr("10.89.0.1/24")}},
		{name: "virbr0", up: true, addrs: []net.Addr{cidr("192.0.2.1/24")}},
		{name: "flannel.1", up: true, addrs: []net.Addr{cidr("10.244.0.1/32")}},
		{name: "cali1234abcd", up: true, addrs: []net.Addr{cidr("10.244.1.1/32")}},
		{name: "cilium_host", up: true, addrs: []net.Addr{cidr("10.244.2.1/32")}},
		{name: "lxcbr0", up: true, addrs: []net.Addr{cidr("10.0.3.1/24")}},
		{name: "enp0s3", up: false, addrs: []net.Addr{cidr("198.51.100.99/24")}},
		{name: "enp0s2", up: true, addrs: []net.Addr{cidr("198.51.100.10/24"), cidr("fe80::1/64")}},
		{name: "br0", up: true, addrs: []net.Addr{cidr("198.51.100.20/24")}},
		{name: "eth0", up: true, addrs: []net.Addr{cidr("2001:db8::10/64")}},
	})
	want := []netip.Addr{
		netip.MustParseAddr("198.51.100.10"),
		netip.MustParseAddr("198.51.100.20"),
		netip.MustParseAddr("2001:db8::10"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("localLANAddressesFromInterfaces = %v, want %v", got, want)
	}
	fqdnMachine(t, "ai3", "127.0.0.1 localhost\n", noDNS)
	old := lanAddresses
	lanAddresses = func() []netip.Addr { return got }
	t.Cleanup(func() { lanAddresses = old })
	cert, key := tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
		t.Fatal(err)
	}
	dockerIP := net.ParseIP("172.17.0.1")
	ca, leaf := caOf(t, cert), servedLeaf(t, cert, key)
	for _, r := range ca.PermittedIPRanges {
		if r.Contains(dockerIP) {
			t.Errorf("local CA PermittedIPRanges includes Docker bridge %s", dockerIP)
		}
	}
	for _, ip := range leaf.IPAddresses {
		if ip.Equal(dockerIP) {
			t.Errorf("local TLS leaf SAN includes Docker bridge %s", dockerIP)
		}
	}
}

// Nothing is replaced when nothing needs it: an authority that covers the saved name (a name or an
// address it was made for), one from before the limit, or a company certificate.
func TestSavingAnAddressReplacesNothingThatCoversItOrIsNotTheServersOwn(t *testing.T) {
	onTheLAN(t)
	for _, covered := range []string{addressLAN, "ai3.local", "AI3.local."} {
		t.Run("covered "+covered, func(t *testing.T) {
			cert, key := tlsPair(t)
			if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
				t.Fatal(err)
			}
			before := readTLSFixture(t, cert+".ca")
			if _, replaced, err := CoverHostWithNewLocalCA(cert, key, covered); err != nil || replaced {
				t.Fatalf("CoverHostWithNewLocalCA(%s) = %v %v, want nothing replaced", covered, replaced, err)
			}
			if !bytes.Equal(before, readTLSFixture(t, cert+".ca")) {
				t.Error("an authority that covers the saved name was replaced")
			}
			if _, ok := ReadCARotation(cert); ok {
				t.Error("a rotation record was written")
			}
		})
	}
	t.Run("an authority from before the limit", func(t *testing.T) {
		cert, key := tlsPair(t)
		writeUnlimitedLocalCA(t, cert+".ca", key+".ca")
		if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
			t.Fatal(err)
		}
		before := readTLSFixture(t, cert+".ca")
		if _, replaced, err := CoverHostWithNewLocalCA(cert, key, "elsewhere.example.test"); err != nil || replaced {
			t.Fatalf("an unlimited authority: replaced %v, %v; want it kept (it signs any name)", replaced, err)
		}
		if !bytes.Equal(before, readTLSFixture(t, cert+".ca")) {
			t.Error("an authority from before the limit was replaced")
		}
	})
	t.Run("a company certificate", func(t *testing.T) {
		cert, key, _ := ownPair(t)
		p := newCompanyPKI(t)
		chainPEM, keyPEM, _ := companyUpload(t, p)
		pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := InstallTLSPair(cert, key, pair, time.Now()); err != nil {
			t.Fatal(err)
		}
		served := readTLSFixture(t, cert)
		if _, replaced, err := CoverHostWithNewLocalCA(cert, key, "elsewhere.example.test"); !errors.Is(err, ErrNoLocalTLSPair) || replaced {
			t.Fatalf("a company certificate: replaced %v, %v; want ErrNoLocalTLSPair", replaced, err)
		}
		if !bytes.Equal(served, readTLSFixture(t, cert)) {
			t.Error("the company certificate was touched")
		}
	})
}

// A save interrupted after the journal's marker is finished by the next start: the new authority,
// its certificate and its record, never half of them.
func TestASaveInterruptedAfterItsMarkerIsFinishedByTheNextStart(t *testing.T) {
	onTheLAN(t)
	cert, key := tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("power cut")
	tlsPublishFault = func(step string) error {
		if step == "rename-ca" {
			return stop
		}
		return nil
	}
	_, _, err := CoverHostWithNewLocalCA(cert, key, "ai3.larkspur.example")
	tlsPublishFault = nil
	if !errors.Is(err, stop) {
		t.Fatalf("CoverHostWithNewLocalCA = %v, want the interruption", err)
	}
	if _, _, err := EnsureTLSCertForHost(cert, key, "ai3.larkspur.example", false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ai3.larkspur.example", addressLAN} {
		if err := verifiesUnder(t, cert, name); err != nil {
			t.Errorf("after the interrupted save, the server is not verified as %s: %v", name, err)
		}
	}
	if _, ok := ReadCARotation(cert); !ok {
		t.Error("the finished replacement left no record")
	}
}

// localTLSNames never lists an address twice when the declared one is the machine's.
func TestADeclaredLANAddressIsNotListedTwice(t *testing.T) {
	onTheLAN(t)
	_, ips := localTLSNames(addressLAN)
	if n := slices.IndexFunc(ips, func(ip net.IP) bool { return ip.Equal(net.ParseIP(addressLAN)) }); n < 0 ||
		slices.IndexFunc(ips[n+1:], func(ip net.IP) bool { return ip.Equal(net.ParseIP(addressLAN)) }) >= 0 {
		t.Errorf("addresses = %v, want %s once", ips, addressLAN)
	}
}
