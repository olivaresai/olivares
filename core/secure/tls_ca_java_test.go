// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// emptyConstraintNames counts the names of cert's NameConstraints that are empty. The Java
// runtime refuses every one of them (RFC822Name, DNSName and URIName: «may not be null or
// empty») and with it the whole certificate, so a program on Java cannot call a server whose
// authority holds one, whatever it trusts.
func emptyConstraintNames(t *testing.T, cert *x509.Certificate) int {
	t.Helper()
	type subtree struct{ Base asn1.RawValue }
	empty := 0
	for _, extension := range cert.Extensions {
		if !extension.Id.Equal(asn1.ObjectIdentifier{2, 5, 29, 30}) {
			continue
		}
		var constraints struct {
			Permitted []subtree `asn1:"optional,tag:0"`
			Excluded  []subtree `asn1:"optional,tag:1"`
		}
		if rest, err := asn1.Unmarshal(extension.Value, &constraints); err != nil || len(rest) != 0 {
			t.Fatalf("the NameConstraints do not parse: %v", err)
		}
		for _, name := range slices.Concat(constraints.Permitted, constraints.Excluded) {
			if len(name.Base.Bytes) == 0 {
				empty++
			}
		}
	}
	return empty
}

func TestTheLocalCAHoldsNoNameThatJavaRefuses(t *testing.T) {
	ca, _, _, _, err := buildLocalTLSCA([]string{"ai.example.lan"}, []net.IP{net.ParseIP("192.168.1.20")})
	if err != nil {
		t.Fatal(err)
	}
	if n := emptyConstraintNames(t, ca); n != 0 {
		t.Errorf("a new authority holds %d empty names, which Java refuses", n)
	}
}

// serverUpTo105 leaves the TLS files that a server of 1.0.5 or earlier left in use for a year:
// an authority that excludes the empty email address and the empty URI name, and a leaf bundled
// with it. It returns that authority, which the organization's devices trust.
func serverUpTo105(t *testing.T, cert, key string, dns []string, ips []net.IP) *x509.Certificate {
	t.Helper()
	caKey, caKeyPEM, err := newTLSKey()
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "Olivares AI local CA"})
	if err != nil {
		t.Fatal(err)
	}
	tmpl.IsCA, tmpl.MaxPathLenZero = true, true
	tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	tmpl.NotBefore, tmpl.NotAfter = time.Now().AddDate(-1, 0, 0), time.Now().AddDate(9, 0, 0)
	tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	tmpl.PermittedDNSDomainsCritical = true
	tmpl.PermittedDNSDomains, tmpl.PermittedIPRanges = localTLSConstraints(dns, ips)
	tmpl.ExcludedEmailAddresses, tmpl.ExcludedURIDomains = []string{""}, []string{""}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if emptyConstraintNames(t, ca) != 2 {
		t.Fatal("the fixture is not the authority of 1.0.5: it holds no empty names")
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	leafKey, leafKeyPEM, err := newTLSKey()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := localLeafBundle(ca, caKey, leafKey, caPEM, dns, ips)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		path  string
		data  []byte
		write func(string, []byte) error
	}{
		{key + ".ca", caKeyPEM, writeSecret}, {key, leafKeyPEM, writeSecret},
		{cert + ".ca", caPEM, writeTLSCertificate}, {cert, bundle, writeTLSCertificate},
	} {
		if err := f.write(f.path, f.data); err != nil {
			t.Fatal(err)
		}
	}
	return ca
}

// verifiesWith reports whether a device that trusts only this authority accepts the leaf served
// from cert for name, with the rest of the served file as the handshake gives it.
func verifiesWith(t *testing.T, root *x509.Certificate, cert, name string) error {
	t.Helper()
	roots, served := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(root)
	first, rest := pem.Decode(readTLSFixture(t, cert))
	served.AppendCertsFromPEM(rest)
	leaf, err := x509.ParseCertificate(first.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: served, DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

// A server that made its authority with 1.0.5 or earlier writes that authority's certificate
// again at its next start, with no name Java refuses. It is the same authority: the devices that
// trust the certificate it replaces keep trusting the server, a pin on the leaf holds, and the
// console keeps the record of an earlier rotation. The next start changes nothing.
func TestAnAuthorityJavaRefusesIsWrittenAgainAndKeepsItsTrust(t *testing.T) {
	cert, key := tlsPair(t)
	dns, ips := localTLSNames(publicHostDNS)
	old := serverUpTo105(t, cert, key, dns, ips)
	oldPEM := readTLSFixture(t, cert+".ca")
	record := CARotation{At: time.Now().AddDate(0, -3, 0).UTC().Truncate(time.Second), Names: []string{publicHostDNS}, Recorded: true}
	if err := writeCARotation(caRotationPath(cert), record, old); err != nil {
		t.Fatal(err)
	}
	pin, err := SPKIPin(cert)
	if err != nil {
		t.Fatal(err)
	}

	if created, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil || !created {
		t.Fatalf("the start after the update: created=%v, %v", created, err)
	}
	assertWholePair(t, cert, key, publicHostDNS)
	now := caOf(t, cert)
	if n := emptyConstraintNames(t, now); n != 0 {
		t.Errorf("the authority still holds %d names that Java refuses", n)
	}
	if !bytes.Equal(now.RawSubject, old.RawSubject) || !bytes.Equal(now.RawSubjectPublicKeyInfo, old.RawSubjectPublicKeyInfo) || !bytes.Equal(now.SubjectKeyId, old.SubjectKeyId) {
		t.Error("the authority has another name or key: every device would have to trust the server again")
	}
	if !now.NotBefore.Equal(old.NotBefore) || !now.NotAfter.Equal(old.NotAfter) {
		t.Errorf("valid from %v to %v, want the dates of the certificate it replaces, %v to %v", now.NotBefore, now.NotAfter, old.NotBefore, old.NotAfter)
	}
	if now.SerialNumber.Cmp(old.SerialNumber) == 0 {
		t.Error("two certificates of one issuer share a serial number, which a browser refuses")
	}
	if !slices.Equal(now.PermittedDNSDomains, old.PermittedDNSDomains) || len(now.PermittedIPRanges) != len(old.PermittedIPRanges) ||
		!now.PermittedDNSDomainsCritical || !now.MaxPathLenZero || !slices.Equal(now.ExtKeyUsage, old.ExtKeyUsage) || now.KeyUsage != old.KeyUsage {
		t.Errorf("the authority is limited to other names or uses: %v %v", now.PermittedDNSDomains, now.PermittedIPRanges)
	}
	for who, root := range map[string]*x509.Certificate{"a device that trusts the certificate of 1.0.5": old, "a device that installs it now": now} {
		if err := verifiesWith(t, root, cert, publicHostDNS); err != nil {
			t.Errorf("%s refuses the server: %v", who, err)
		}
	}
	if again, err := SPKIPin(cert); err != nil || again != pin {
		t.Errorf("the pin changed from %s to %s (%v)", pin, again, err)
	}
	if r, ok := ReadCARotation(cert); !ok || !r.At.Equal(record.At) || !r.Recorded || !slices.Equal(r.Names, record.Names) {
		t.Errorf("the record of the earlier rotation = %+v, %v; want %+v", r, ok, record)
	}
	if !LocalCARewritten(oldPEM, cert) {
		t.Error("the start does not say that the authority has another certificate")
	}

	after := [][]byte{readTLSFixture(t, cert), readTLSFixture(t, cert+".ca")}
	if created, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil || created {
		t.Fatalf("the second start: created=%v, %v; want nothing changed", created, err)
	}
	if !bytes.Equal(after[0], readTLSFixture(t, cert)) || !bytes.Equal(after[1], readTLSFixture(t, cert+".ca")) {
		t.Error("the second start changed the certificates")
	}
	if LocalCARewritten(after[1], cert) {
		t.Error("the second start says that the authority has another certificate")
	}
}

// Stopped anywhere while it writes the certificate again, the next start finishes with one whole
// pair of the same authority and the record of its rotation.
func TestAnInterruptedRewriteOfTheAuthorityIsFinishedByTheNextStart(t *testing.T) {
	for _, step := range []string{"rewrite-record", "rewrite-ca", "rewritten"} {
		t.Run(step, func(t *testing.T) {
			cert, key := tlsPair(t)
			dns, ips := localTLSNames(publicHostDNS)
			old := serverUpTo105(t, cert, key, dns, ips)
			if err := writeCARotation(caRotationPath(cert), CARotation{At: time.Now().UTC(), Recorded: true}, old); err != nil {
				t.Fatal(err)
			}
			injectFault(t, step)
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); !errors.Is(err, errInjected) {
				t.Fatalf("the fault at %s did not reach the start: %v", step, err)
			}
			tlsPublishFault = nil
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
				t.Fatalf("the start after a fault at %s: %v", step, err)
			}
			assertWholePair(t, cert, key, publicHostDNS)
			if n := emptyConstraintNames(t, caOf(t, cert)); n != 0 {
				t.Errorf("the authority still holds %d names that Java refuses", n)
			}
			if err := verifiesWith(t, old, cert, publicHostDNS); err != nil {
				t.Errorf("a device that trusts the old certificate refuses the server: %v", err)
			}
			if _, ok := ReadCARotation(cert); !ok {
				t.Error("the record of the earlier rotation is lost")
			}
		})
	}
}

// The Appliance Console's pair is signed by the engine's authority. It never writes that
// authority; once the engine has, the pair is issued again and carries the certificate Java reads.
func TestTheAppliancePairFollowsAnAuthorityWrittenAgain(t *testing.T) {
	engine, console := t.TempDir(), t.TempDir()
	cert, key := filepath.Join(engine, "tls.crt"), filepath.Join(engine, "tls.key")
	pair, pairKey := filepath.Join(console, "console.crt"), filepath.Join(console, "console.key")
	dns, ips := localTLSNames("")
	serverUpTo105(t, cert, key, dns, ips)
	oldPEM := readTLSFixture(t, cert+".ca")

	if _, _, err := EnsureTLSCertSignedBy(pair, pairKey, cert+".ca", key+".ca"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(oldPEM, readTLSFixture(t, cert+".ca")) {
		t.Fatal("the Appliance Console wrote the engine's authority")
	}
	if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
		t.Fatal(err)
	}
	if created, _, err := EnsureTLSCertSignedBy(pair, pairKey, cert+".ca", key+".ca"); err != nil || !created {
		t.Fatalf("the pair after the engine's start: created=%v, %v; want it issued again", created, err)
	}
	if err := verifiesWith(t, caOf(t, cert), pair, "localhost"); err != nil {
		t.Error(err)
	}
	if !bytes.HasSuffix(readTLSFixture(t, pair), readTLSFixture(t, cert+".ca")) {
		t.Error("the pair does not carry the authority's new certificate")
	}
}

// A step beside the server (the Appliance's console certificate) waits for the authority the server is about to write
// again, and for nothing else: not for one Java reads, not for one the server leaves alone behind a company
// certificate, not for one that is not there.
func TestLocalCAToRewriteIsTrueOnlyUntilTheServersNextStart(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if LocalCAToRewrite(cert) {
		t.Error("an authority that is not there is to be written again")
	}
	dns, ips := localTLSNames("")
	serverUpTo105(t, cert, key, dns, ips)
	if !LocalCAToRewrite(cert) {
		t.Error("the authority of 1.0.5 is not to be written again")
	}
	if _, _, err := EnsureTLSCertForHost(cert, key, "", false); err != nil {
		t.Fatal(err)
	}
	if LocalCAToRewrite(cert) {
		t.Error("the authority is still to be written again after the server's start")
	}

	company, unused := t.TempDir(), t.TempDir()
	cert, key = filepath.Join(company, "tls.crt"), filepath.Join(company, "tls.key")
	serverUpTo105(t, cert, key, dns, ips)
	other := filepath.Join(unused, "tls.crt")
	serverUpTo105(t, other, filepath.Join(unused, "tls.key"), dns, ips)
	if err := os.WriteFile(cert, readTLSFixture(t, other), 0o644); err != nil {
		t.Fatal(err)
	}
	if LocalCAToRewrite(cert) {
		t.Error("an authority that did not sign the certificate in use is to be written again")
	}
}
