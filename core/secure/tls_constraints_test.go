// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A client that installs the server's local CA trusts it for this server's names and for
// nothing else: the CA key lives on the server, so a stolen key must not be able to
// vouch for any other site. The CA carries NameConstraints that permit exactly how the
// LAN reaches this server (the declared DNS name, or the declared IP address alone) and
// localhost and loopback.

// verifiesUnder reports whether the leaf in cert, with the CA bundle in the same file as
// the only root, is valid for name.
func verifiesUnder(t *testing.T, cert, name string) error {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(readTLSFixture(t, cert+".ca")) {
		t.Fatal("no CA certificate beside the pair")
	}
	pair, err := tls.LoadX509KeyPair(cert, cert[:len(cert)-len(".crt")]+".key")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

func tlsPair(t *testing.T) (cert, key string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
}

func caOf(t *testing.T, cert string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(readTLSFixture(t, cert+".ca"))
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func TestANewLocalCAIsLimitedToAServerNamedByDNS(t *testing.T) {
	cert, key := tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{publicHostDNS, "localhost", "127.0.0.1", "::1"} {
		if err := verifiesUnder(t, cert, name); err != nil {
			t.Errorf("the CA does not vouch for %q: %v", name, err)
		}
	}
	// A certificate the same CA key signs for another name is refused by a client that trusts only the CA.
	if err := forgedLeafVerifies(t, cert, key, []string{"bank.example.test"}, nil); err == nil {
		t.Error("a leaf for another name verifies under the server's CA")
	}
	if err := forgedLeafVerifies(t, cert, key, nil, []net.IP{net.ParseIP("192.0.2.99")}); err == nil {
		t.Error("a leaf for another address verifies under the server's CA")
	}
}

func TestANewLocalCAIsLimitedToAServerNamedByIPAddress(t *testing.T) {
	onTheLAN(t)
	cert, key := tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, publicHostIPv4, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{publicHostIPv4, "localhost", "127.0.0.1", "::1"} {
		if err := verifiesUnder(t, cert, name); err != nil {
			t.Errorf("the CA does not vouch for %q: %v", name, err)
		}
	}
	// Exactly that address: its neighbor in the same /24 is not covered.
	if err := forgedLeafVerifies(t, cert, key, nil, []net.IP{net.ParseIP("192.0.2.18")}); err == nil {
		t.Error("the address next to the server's verifies: the CA permits a range, not the address")
	}
	if err := forgedLeafVerifies(t, cert, key, []string{"other.example.test"}, nil); err == nil {
		t.Error("a DNS name verifies under a CA made for an IP address")
	}
	// That address and the machine's own names and LAN address, by which the LAN still reaches it.
	want := []string{"ai3", "ai3.local", addressLAN, publicHostIPv4}
	scope, limited, ok := CAScopeOfFile(cert + ".ca")
	if !ok || !limited || !slices.Equal(scope, want) {
		t.Errorf("the CA reports its scope as %v limited=%v ok=%v, want %v", scope, limited, ok, want)
	}
}

// forgedLeafVerifies signs a leaf for dns and ips with the CA key on disk, as an attacker who
// holds the server's files could, and verifies it for its first name against the CA only.
func forgedLeafVerifies(t *testing.T, cert, key string, dns []string, ips []net.IP) error {
	t.Helper()
	ca := caOf(t, cert)
	caKey, err := localTLSKey(key + ".ca")
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := localTLSTemplate(pkix.Name{CommonName: "forged"})
	if err != nil {
		t.Fatal(err)
	}
	tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	tpl.DNSNames, tpl.IPAddresses = dns, ips
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, leafKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	name := ""
	switch {
	case len(dns) > 0:
		name = dns[0]
	case len(ips) > 0:
		name = ips[0].String()
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

func TestAChangeInsideTheConstraintsKeepsTheCA(t *testing.T) {
	cert, key := tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
		t.Fatal(err)
	}
	trusted := readTLSFixture(t, cert+".ca")
	caKey := readTLSFixture(t, key+".ca")
	// A server that moves to a subdomain of the name its CA already permits needs no new trust.
	if _, _, err := EnsureTLSCertForHost(cert, key, "admin."+publicHostDNS, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(trusted, readTLSFixture(t, cert+".ca")) || !bytes.Equal(caKey, readTLSFixture(t, key+".ca")) {
		t.Error("an address the CA covers minted a new CA")
	}
	if err := verifiesUnder(t, cert, "admin."+publicHostDNS); err != nil {
		t.Errorf("the re-issued leaf does not verify under the unchanged CA: %v", err)
	}
	if changed, _, err := EnsureTLSCertForHost(cert, key, "admin."+publicHostDNS, false); err != nil || changed {
		t.Errorf("the same address re-issued the certificate: changed=%v, %v", changed, err)
	}
}

// An address outside the authority's names never replaces it: every device trusts that authority,
// and a new one would make every device trust the server again without anyone asking. The
// authority stays byte for byte, the leaf names what it permits, and the new address waits for an
// administrator to renew the authority (RetireLocalCA, POST /v1/server/ca/replace).
func TestAnAddressOutsideTheConstraintsKeepsTheCA(t *testing.T) {
	for _, tc := range []struct{ name, first, second string }{
		{"DNS name to another DNS name", publicHostDNS, "other.example.test"},
		{"DNS name to an IP address", publicHostDNS, publicHostIPv4},
		{"IP address to another IP address", publicHostIPv4, "192.0.2.18"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cert, key := tlsPair(t)
			if _, _, err := EnsureTLSCertForHost(cert, key, tc.first, false); err != nil {
				t.Fatal(err)
			}
			oldCA, oldCAKey, leafKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key+".ca"), readTLSFixture(t, key)
			if _, _, err := EnsureTLSCertForHost(cert, key, tc.second, false); err != nil {
				t.Fatalf("changing the address: %v", err)
			}
			if !bytes.Equal(oldCA, readTLSFixture(t, cert+".ca")) || !bytes.Equal(oldCAKey, readTLSFixture(t, key+".ca")) {
				t.Fatal("an address the CA does not cover replaced the CA")
			}
			if !bytes.Contains(readTLSFixture(t, cert), bytes.TrimSpace(oldCA)) {
				t.Error("the served bundle no longer carries the authority every device trusts")
			}
			if err := verifiesUnder(t, cert, "localhost"); err != nil {
				t.Errorf("the leaf does not verify under the kept CA: %v", err)
			}
			pair, err := tls.LoadX509KeyPair(cert, key)
			if err != nil {
				t.Fatal(err)
			}
			leaf, _ := x509.ParseCertificate(pair.Certificate[0])
			if slices.Contains(leaf.DNSNames, tc.second) || slices.ContainsFunc(leaf.IPAddresses, func(ip net.IP) bool { return ip.String() == tc.second }) {
				t.Errorf("the leaf names %s, which the kept CA does not permit", tc.second)
			}
			if _, ok := ReadCARotation(cert); ok {
				t.Error("a rotation record was written")
			}
			if !bytes.Equal(leafKey, readTLSFixture(t, key)) {
				t.Error("the leaf key changed")
			}
		})
	}
}

func TestAnOlderUnlimitedCAKeepsWorkingAndIsReportedAsUnlimited(t *testing.T) {
	cert, key := tlsPair(t)
	writeUnlimitedLocalCA(t, cert+".ca", key+".ca")
	if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
		t.Fatal(err)
	}
	oldCA := readTLSFixture(t, cert+".ca")
	if _, limited, _ := CAScopeOfFile(cert + ".ca"); limited {
		t.Fatal("the older CA is reported as limited")
	}
	// A new address is served by the same CA: nobody is made to trust again on their own.
	if _, _, err := EnsureTLSCertForHost(cert, key, "elsewhere.example.test", false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(oldCA, readTLSFixture(t, cert+".ca")) {
		t.Error("an older unlimited CA was replaced without being asked")
	}
	if err := verifiesUnder(t, cert, "elsewhere.example.test"); err != nil {
		t.Errorf("the older CA no longer vouches for the new address: %v", err)
	}
	// Replacing it is explicit: retire it, and the next start makes a limited one.
	if err := RetireLocalCA(cert, key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertForHost(cert, key, "elsewhere.example.test", false); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(oldCA, readTLSFixture(t, cert+".ca")) {
		t.Fatal("retiring the older CA kept it")
	}
	if names, limited, ok := CAScopeOfFile(cert + ".ca"); !ok || !limited || !slices.Contains(names, "elsewhere.example.test") {
		t.Errorf("the replacement reports its scope as %v limited=%v ok=%v, want it limited to the declared host among the machine's names", names, limited, ok)
	}
	if err := verifiesUnder(t, cert, "elsewhere.example.test"); err != nil {
		t.Errorf("the replacement does not vouch for the server: %v", err)
	}
}

// A declared host is where browsers reach the server; the LAN still reaches it by the machine's
// names and addresses, so the declared host is added to them and never replaces them.
func TestADeclaredHostIsAddedToTheMachinesNamesAndAddresses(t *testing.T) {
	machineDNS, machineIPs := localTLSNames("")
	dns, ips := localTLSNames(publicHostDNS)
	if !slices.Equal(dns, append(slices.Clone(machineDNS), publicHostDNS)) {
		t.Errorf("DNS names = %v, want the machine's %v and the declared host", dns, machineDNS)
	}
	if len(ips) != len(machineIPs) {
		t.Errorf("a declared DNS host names the addresses %v, want the machine's %v", ips, machineIPs)
	}
	dns, ips = localTLSNames(publicHostIPv4)
	if !slices.Equal(dns, machineDNS) || len(ips) != len(machineIPs)+1 || !ips[len(ips)-1].Equal(net.ParseIP(publicHostIPv4)) {
		t.Errorf("a declared IP host names %v and %v, want the machine's names and addresses and the declared address", dns, ips)
	}
}

func TestACAWithoutConstraintsPermitsEveryName(t *testing.T) {
	ca := &x509.Certificate{}
	if !caPermits(ca, []string{"anything.example"}, []net.IP{net.ParseIP("10.0.0.1")}) {
		t.Error("a CA with no NameConstraints must permit every name")
	}
}

// writeUnlimitedLocalCA writes a CA the way versions before the name limit did: no
// NameConstraints, the same subject.
func writeUnlimitedLocalCA(t *testing.T, certPath, keyPath string) {
	t.Helper()
	key, keyPEM, err := newTLSKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeSecret(keyPath, keyPEM); err != nil {
		t.Fatal(err)
	}
	tpl, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "Olivares AI local CA"})
	if err != nil {
		t.Fatal(err)
	}
	tpl.IsCA, tpl.MaxPathLenZero = true, true
	tpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	tpl.NotAfter = time.Now().AddDate(10, 0, 0)
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTLSCertificate(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(certPath); err != nil {
		t.Fatal(err)
	}
}
