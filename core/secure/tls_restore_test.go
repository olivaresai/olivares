// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"path/filepath"
	"slices"
	"testing"
)

// Journey 1's restore: IT backs up server A, restores it on a second clean machine B and points A's
// name at B. B starts from A's TLS files: the certificate A served, its key, A's own authority
// (limited to A's names) and that authority's key. Every device trusts that authority for A's
// names, so B serves the certificate A had, at A's names, and never one for loopback alone. B's own
// names, which the authority does not permit, stay out of the leaf (a leaf naming one would not
// verify at all) and are recorded, so the console names them. No start re-issues anything, on
// either machine.

// The two machines: A, which its authority is made for, and B, which shares with A only localhost,
// loopback and one address both have (their hypervisor's NAT address).
var (
	restoreShared = net.ParseIP("203.0.113.15")
	restoreADNS   = []string{"localhost", "olivares", "olivares.local", "olivares.corp.example"}
	restoreAIPs   = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback, net.ParseIP("192.0.2.10"), restoreShared}
	restoreBDNS   = []string{"localhost", "olivares2", "olivares2.local"}
	restoreBIPs   = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback, net.ParseIP("198.51.100.10"), restoreShared}
)

// assertReachedAsA checks that the served leaf verifies, under the authority beside it as the only
// root, for every name and address of A, and names nothing of B's that the authority does not permit.
func assertReachedAsA(t *testing.T, cert, key string) {
	t.Helper()
	names := slices.Clone(restoreADNS)
	for _, ip := range restoreAIPs {
		names = append(names, ip.String())
	}
	for _, name := range names {
		if err := verifiesUnder(t, cert, name); err != nil {
			t.Errorf("a device that trusts the restored authority does not reach the server at %s: %v", name, err)
		}
	}
	leaf := servedLeaf(t, cert, key)
	if slices.Contains(leaf.DNSNames, "olivares2") || slices.Contains(leaf.DNSNames, "olivares2.local") ||
		slices.ContainsFunc(leaf.IPAddresses, net.ParseIP("198.51.100.10").Equal) {
		t.Errorf("the leaf names B's names, which the restored authority does not permit: %v %v", leaf.DNSNames, leaf.IPAddresses)
	}
}

func TestARestoredServerServesTheCertificateTheServerHad(t *testing.T) {
	cert, key := tlsPair(t)
	// A's first start: its own authority and the certificate it serves.
	if _, _, err := ensureTLSCert(cert, key, restoreADNS, restoreAIPs); err != nil {
		t.Fatal(err)
	}
	restored := map[string][]byte{}
	for _, path := range []string{cert, key, cert + ".ca", key + ".ca"} {
		restored[path] = readTLSFixture(t, path)
	}
	pin, err := SPKIPin(cert)
	if err != nil {
		t.Fatal(err)
	}

	// B's first start, over the files the restore put back.
	changed, _, err := ensureTLSCert(cert, key, restoreBDNS, restoreBIPs)
	if err != nil {
		t.Fatal(err)
	}
	assertReachedAsA(t, cert, key)
	for path, want := range restored {
		if !bytes.Equal(want, readTLSFixture(t, path)) {
			t.Errorf("B's first start changed the restored %s", filepath.Base(path))
		}
	}
	if changed {
		t.Error("B's first start re-issued the certificate the server had")
	}
	if after, err := SPKIPin(cert); err != nil || after != pin {
		t.Errorf("the --pin-sha256 value changed: %s -> %s, %v", pin, after, err)
	}
	if got, want := UncoveredNames(cert), []string{"olivares2", "olivares2.local", "198.51.100.10"}; !slices.Equal(got, want) {
		t.Errorf("uncovered names = %v, want B's names the restored authority does not permit, %v", got, want)
	}
	if _, ok := ReadCARotation(cert); ok {
		t.Error("a rotation record was written")
	}

	// Every later start issues nothing: on B, and at A's names again.
	if changed, _, err := ensureTLSCert(cert, key, restoreBDNS, restoreBIPs); err != nil || changed {
		t.Errorf("B's second start: changed=%v, %v; want nothing re-issued", changed, err)
	}
	if changed, _, err := ensureTLSCert(cert, key, restoreADNS, restoreAIPs); err != nil || changed {
		t.Errorf("a start at A's names: changed=%v, %v; want nothing re-issued", changed, err)
	}
	if !bytes.Equal(restored[cert], readTLSFixture(t, cert)) {
		t.Error("the served certificate is no longer the one the server had")
	}
	if got := UncoveredNames(cert); len(got) != 0 {
		t.Errorf("uncovered names = %v at A's names, want none", got)
	}
}

// narrowLeaf writes what an earlier version's start on B left: a leaf from the restored authority,
// with the same key, for dns and ips only.
func narrowLeaf(t *testing.T, cert, key string, dns []string, ips []net.IP) {
	t.Helper()
	ca := caOf(t, cert)
	caKey, err := localTLSKey(key + ".ca")
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := localTLSKey(key)
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "olivares"})
	if err != nil {
		t.Fatal(err)
	}
	tpl.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	tpl.DNSNames, tpl.IPAddresses = dns, ips
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, leafKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	bundle := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), readTLSFixture(t, cert+".ca")...)
	if err := writeTLSCertificate(cert, bundle); err != nil {
		t.Fatal(err)
	}
}

// A restored server whose first start ran an earlier version serves a leaf that version took down to
// the names of B its authority permits: localhost, loopback and the shared address. The next start
// gives the leaf A's names back, from the same authority and with the same key, so a pin holds.
func TestARestoredServerWhoseLeafAnEarlierStartNarrowedGetsItsNamesBack(t *testing.T) {
	cert, key := tlsPair(t)
	if _, _, err := ensureTLSCert(cert, key, restoreADNS, restoreAIPs); err != nil {
		t.Fatal(err)
	}
	ca, caKey, leafKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key+".ca"), readTLSFixture(t, key)
	narrowLeaf(t, cert, key, []string{"localhost"}, []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback, restoreShared})

	changed, _, err := ensureTLSCert(cert, key, restoreBDNS, restoreBIPs)
	if err != nil || !changed {
		t.Fatalf("the start after the narrowed leaf: changed=%v, %v; want the leaf re-issued", changed, err)
	}
	assertReachedAsA(t, cert, key)
	for path, want := range map[string][]byte{cert + ".ca": ca, key + ".ca": caKey, key: leafKey} {
		if !bytes.Equal(want, readTLSFixture(t, path)) {
			t.Errorf("giving the leaf its names back changed %s", filepath.Base(path))
		}
	}
	if changed, _, err := ensureTLSCert(cert, key, restoreBDNS, restoreBIPs); err != nil || changed {
		t.Errorf("the next start: changed=%v, %v; want nothing re-issued", changed, err)
	}
}

// The same restore through the start's own entry and the machines' host names: A is olivares,
// qualified in its /etc/hosts as olivares.corp.example; B is olivares2. Both have this test machine's
// LAN addresses, as the shared address above.
func TestARestoredServerOnAMachineWithAnotherHostNameKeepsTheServersNames(t *testing.T) {
	fqdnMachine(t, "olivares", "127.0.0.1 localhost\n127.0.1.1\tolivares.corp.example olivares\n", noDNS)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := EnsureTLSCert(cert, key); err != nil {
		t.Fatal(err)
	}
	served, ca := readTLSFixture(t, cert), readTLSFixture(t, cert+".ca")

	fqdnMachine(t, "olivares2", "127.0.0.1 localhost\n127.0.1.1\tolivares2.corp.example olivares2\n", noDNS)
	changed, _, err := EnsureTLSCert(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"olivares", "olivares.local", "olivares.corp.example", "localhost", "127.0.0.1"} {
		if err := verifiesUnder(t, cert, name); err != nil {
			t.Errorf("a device that trusts the restored authority does not reach the server at %s: %v", name, err)
		}
	}
	if changed || !bytes.Equal(served, readTLSFixture(t, cert)) {
		t.Errorf("B's start re-issued the certificate the server had (changed=%v)", changed)
	}
	if !bytes.Equal(ca, readTLSFixture(t, cert+".ca")) {
		t.Error("B's start replaced the restored authority")
	}
	if got := UncoveredNames(cert); !slices.Contains(got, "olivares2") || !slices.Contains(got, "olivares2.local") {
		t.Errorf("uncovered names = %v, want B's host name and mDNS name among them", got)
	}
	if changed, _, err := EnsureTLSCert(cert, key); err != nil || changed {
		t.Errorf("B's second start: changed=%v, %v; want nothing re-issued", changed, err)
	}
}
