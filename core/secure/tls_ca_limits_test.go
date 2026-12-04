// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func leafUnder(t *testing.T, ca *x509.Certificate, caKey crypto.Signer, tmpl *x509.Certificate) *x509.Certificate {
	t.Helper()
	key, _, err := newTLSKey()
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = nil
	base, err := localTLSTemplate(pkix.Name{CommonName: "leaf"})
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber, tmpl.NotBefore, tmpl.NotAfter = base.SerialNumber, base.NotBefore, time.Now().Add(24*time.Hour)
	tmpl.Subject = pkix.Name{CommonName: "leaf"}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, key.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

// People install the local CA as a root, so a leaked CA key must issue TLS server certificates
// for the CA's names and nothing else: no code signing, email or client authentication, no
// email address or URI name.
func TestLocalCAIssuesOnlyServerCertificatesForItsNames(t *testing.T) {
	ca, caKey, _, _, err := buildLocalTLSCA([]string{"ai.example.lan"}, []net.IP{net.ParseIP("192.168.1.20")})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	verify := func(leaf *x509.Certificate, usage x509.ExtKeyUsage, dns string) error {
		_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: dns, KeyUsages: []x509.ExtKeyUsage{usage}})
		return err
	}
	server := leafUnder(t, ca, caKey, &x509.Certificate{DNSNames: []string{"ai.example.lan"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	if err := verify(server, x509.ExtKeyUsageServerAuth, "ai.example.lan"); err != nil {
		t.Fatalf("a TLS server leaf for the CA's own name does not verify: %v", err)
	}
	for _, c := range []struct {
		name  string
		leaf  *x509.Certificate
		usage x509.ExtKeyUsage
	}{
		{"code signing", leafUnder(t, ca, caKey, &x509.Certificate{DNSNames: []string{"ai.example.lan"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}), x509.ExtKeyUsageCodeSigning},
		{"client authentication", leafUnder(t, ca, caKey, &x509.Certificate{DNSNames: []string{"ai.example.lan"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}), x509.ExtKeyUsageClientAuth},
		{"email protection", leafUnder(t, ca, caKey, &x509.Certificate{EmailAddresses: []string{"someone@example.com"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection}}), x509.ExtKeyUsageEmailProtection},
		{"a server leaf naming an email address", leafUnder(t, ca, caKey, &x509.Certificate{DNSNames: []string{"ai.example.lan"}, EmailAddresses: []string{"someone@example.com"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}), x509.ExtKeyUsageServerAuth},
		{"a server leaf naming a URI", leafUnder(t, ca, caKey, &x509.Certificate{DNSNames: []string{"ai.example.lan"}, URIs: []*url.URL{{Scheme: "spiffe", Host: "example.org", Path: "/x"}}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}), x509.ExtKeyUsageServerAuth},
		{"a server leaf for another name", leafUnder(t, ca, caKey, &x509.Certificate{DNSNames: []string{"bank.example.com"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}), x509.ExtKeyUsageServerAuth},
	} {
		dns := ""
		if len(c.leaf.DNSNames) > 0 {
			dns = c.leaf.DNSNames[0]
		}
		if err := verify(c.leaf, c.usage, dns); err == nil {
			t.Errorf("a %s leaf verifies under the local CA, want it refused", c.name)
		}
	}
}

// A deployment upgraded under a CA from before the limit may be reached by its host name or a LAN
// address. Declaring the server's address adds a name to the leaf; it does not drop the others
// while that authority is the one in use.
func TestAnUnlimitedCAKeepsTheHostAndLANNamesWhenAnAddressIsDeclared(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	// The old authority: no NameConstraints, as an earlier version made it.
	caKey, caKeyPEM, err := newTLSKey()
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "Olivares AI local CA"})
	if err != nil {
		t.Fatal(err)
	}
	tmpl.IsCA, tmpl.MaxPathLenZero, tmpl.KeyUsage = true, true, x509.KeyUsageCertSign|x509.KeyUsageCRLSign
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cert+".ca", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSecret(key+".ca", caKeyPEM); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertForHost(cert, key, "ai.example.lan", false); err != nil {
		t.Fatal(err)
	}
	pair, err := loadLeaf(cert)
	if err != nil {
		t.Fatal(err)
	}
	wantDNS, wantIPs := localTLSNames("")
	if err := pair.VerifyHostname("ai.example.lan"); err != nil {
		t.Errorf("the declared name is not in the leaf: %v", err)
	}
	for _, name := range wantDNS {
		if err := pair.VerifyHostname(name); err != nil {
			t.Errorf("the leaf lost %q under an unlimited CA: %v", name, err)
		}
	}
	for _, ip := range wantIPs {
		if err := pair.VerifyHostname(ip.String()); err != nil {
			t.Errorf("the leaf lost the address %s under an unlimited CA: %v", ip, err)
		}
	}
}

func loadLeaf(path string) (*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	return x509.ParseCertificate(block.Bytes)
}
