// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// engineCA makes the engine's pair in a data directory, as the engine does at its first start, and
// returns the paths of its CA certificate and CA key.
func engineCA(t *testing.T) (caPath, caKeyPath string) {
	t.Helper()
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	dns := []string{"localhost", "server.example"}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("192.168.1.20")}
	if _, _, err := ensureTLSCert(cert, key, dns, ips); err != nil {
		t.Fatal(err)
	}
	return cert + ".ca", key + ".ca"
}

func rootsOf(t *testing.T, caPath string) *x509.CertPool {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(readTLSFixture(t, caPath)) {
		t.Fatalf("no certificate in %s", caPath)
	}
	return roots
}

func leafOf(t *testing.T, cert, key string) *x509.Certificate {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

// The second server's pair verifies, for every name it carries, with the one CA the operator trusts for
// the engine, and no second CA is made beside it.
func TestSignedByTLSCertVerifiesWithTheEnginesCA(t *testing.T) {
	caPath, caKeyPath := engineCA(t)
	caBefore, caKeyBefore := readTLSFixture(t, caPath), readTLSFixture(t, caKeyPath)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	dns := []string{"localhost", "server.example"}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("192.168.1.20")}
	created, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, ips)
	if err != nil || !created {
		t.Fatalf("created=%v, %v", created, err)
	}
	leaf, roots := leafOf(t, cert, key), rootsOf(t, caPath)
	for _, name := range []string{"localhost", "127.0.0.1", "server.example", "192.168.1.20"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("the engine's CA does not verify %q: %v", name, err)
		}
	}
	for _, own := range []string{cert + ".ca", key + ".ca"} {
		if _, err := os.Stat(own); !os.IsNotExist(err) {
			t.Errorf("a second CA was made: %s (%v)", own, err)
		}
	}
	if !bytes.Equal(caBefore, readTLSFixture(t, caPath)) || !bytes.Equal(caKeyBefore, readTLSFixture(t, caKeyPath)) {
		t.Error("signing changed the engine's CA")
	}
	if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("private key custody: %v, %v", info, err)
	}
}

// A changed address or host name is re-issued from the same CA and the same key; an unchanged host is
// left as it is.
func TestSignedByTLSCertReissuesFromTheSameCAWhenNamesChange(t *testing.T) {
	// The engine's CA is one from before the limit, which permits every name.
	engineDir := t.TempDir()
	caPath, caKeyPath := filepath.Join(engineDir, "tls.crt.ca"), filepath.Join(engineDir, "tls.key.ca")
	writeUnlimitedLocalCA(t, caPath, caKeyPath)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	dns := []string{"localhost", "server.example"}
	first := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("192.168.1.20")}
	if _, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, first); err != nil {
		t.Fatal(err)
	}
	keyBefore := readTLSFixture(t, key)
	second := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("192.168.1.21")}
	changed, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, second)
	if err != nil || !changed {
		t.Fatalf("a changed address: changed=%v, %v", changed, err)
	}
	leaf, roots := leafOf(t, cert, key), rootsOf(t, caPath)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "192.168.1.21"}); err != nil {
		t.Errorf("the new address is not verified by the engine's CA: %v", err)
	}
	if leaf.VerifyHostname("192.168.1.20") == nil {
		t.Error("the old address is still in the certificate")
	}
	if !bytes.Equal(keyBefore, readTLSFixture(t, key)) {
		t.Error("the re-issue changed the console's key")
	}
	changed, _, err = ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, second)
	if err != nil || changed {
		t.Fatalf("an unchanged host was re-issued: changed=%v, %v", changed, err)
	}
}

// The engine's CA is the engine's to make. When it does not exist yet, nothing is made and nothing is
// written: a second CA would split the operator's trust.
func TestSignedByTLSCertNeverMakesACA(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	missing := t.TempDir()
	_, _, err := ensureTLSCertSignedBy(cert, key, filepath.Join(missing, "tls.crt.ca"), filepath.Join(missing, "tls.key.ca"), []string{"localhost"}, nil)
	if err == nil {
		t.Fatal("signed without a CA")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("files written without a CA: %v, %v", entries, err)
	}
}

// A pair the operator installed, or a self-signed one made on request, is not the engine's to replace.
func TestSignedByTLSCertLeavesAnotherCAsPairIntact(t *testing.T) {
	caPath, caKeyPath := engineCA(t)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	writeOldTLSFixture(t, cert, key, "operator.example", "Operator")
	certBefore, keyBefore := readTLSFixture(t, cert), readTLSFixture(t, key)
	changed, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, []string{"localhost"}, nil)
	if err != nil || changed {
		t.Fatalf("another CA's pair: changed=%v, %v", changed, err)
	}
	if !bytes.Equal(certBefore, readTLSFixture(t, cert)) || !bytes.Equal(keyBefore, readTLSFixture(t, key)) {
		t.Error("another CA's pair was replaced")
	}
}

// A pair signed by another installation's local CA is refused, as the engine refuses it, and not
// replaced: the operator decides which trust to keep.
func TestSignedByTLSCertRefusesAnotherInstallationsPair(t *testing.T) {
	caPath, caKeyPath := engineCA(t)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, nil); err != nil {
		t.Fatal(err)
	}
	certBefore := readTLSFixture(t, cert)
	if _, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, []string{"localhost"}, nil); err == nil {
		t.Fatal("another installation's pair was accepted")
	}
	if !bytes.Equal(certBefore, readTLSFixture(t, cert)) {
		t.Error("another installation's pair was replaced")
	}
}

// A key that is already in place, staged by the caller under a name its confinement labels, is the
// key the certificate certifies.
func TestSignedByTLSCertCertifiesAKeyAlreadyInPlace(t *testing.T) {
	caPath, caKeyPath := engineCA(t)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	pemKey, err := NewTLSKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, pemKey, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pemKey, readTLSFixture(t, key)) {
		t.Error("the key in place was replaced")
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		t.Errorf("the certificate does not pair with the key in place: %v", err)
	}
}

// The exported entry takes the names the engine's own leaf takes: this host's, localhost and every LAN
// address.
func TestEnsureTLSCertSignedByNamesTheHostLikeTheEngine(t *testing.T) {
	engineDir := t.TempDir()
	if _, _, err := EnsureTLSCert(filepath.Join(engineDir, "tls.crt"), filepath.Join(engineDir, "tls.key")); err != nil {
		t.Fatal(err)
	}
	caPath, caKeyPath := filepath.Join(engineDir, "tls.crt.ca"), filepath.Join(engineDir, "tls.key.ca")
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := EnsureTLSCertSignedBy(cert, key, caPath, caKeyPath); err != nil {
		t.Fatal(err)
	}
	leaf, roots := leafOf(t, cert, key), rootsOf(t, caPath)
	names := append([]string{"localhost", "127.0.0.1", "::1"}, testLANAddresses(t)...)
	if host, err := os.Hostname(); err == nil && host != "" {
		names = append(names, host)
	}
	for _, name := range names {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("the engine's CA does not verify %q: %v", name, err)
		}
	}
}

// A second server signed by a limited engine CA takes only the names that CA permits: a name it does
// not permit is left out, because a leaf carrying it would not verify at all.
func TestSignedByTLSCertTakesOnlyTheNamesTheLimitedCAPermits(t *testing.T) {
	caPath, caKeyPath := engineCA(t) // limited to localhost, server.example, 127.0.0.1, 192.168.1.20
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	dns := []string{"localhost", "server.example", "other.example"}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("192.168.1.20"), net.ParseIP("192.168.1.21")}
	if _, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, ips); err != nil {
		t.Fatal(err)
	}
	leaf, roots := leafOf(t, cert, key), rootsOf(t, caPath)
	for _, name := range []string{"localhost", "server.example", "127.0.0.1", "192.168.1.20"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("the limited CA does not verify %q: %v", name, err)
		}
	}
	if leaf.VerifyHostname("other.example") == nil || leaf.VerifyHostname("192.168.1.21") == nil {
		t.Errorf("the leaf carries a name its CA does not permit: %v %v", leaf.DNSNames, leaf.IPAddresses)
	}
}

func consoleVerifies(t *testing.T, consoleCert, consoleKey, engineCA, name string) {
	t.Helper()
	leaf, roots := leafOf(t, consoleCert, consoleKey), rootsOf(t, engineCA)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
		t.Errorf("the console's certificate does not verify for %q under the engine's CA: %v", name, err)
	}
}

// The console runs at every start. After the engine rotates its CA for an address its CA does not
// cover, or an administrator replaces an older CA, the console's pair is signed by a CA that is no
// longer the engine's: it is re-issued from the new one, not refused for good.
func TestSignedByConsoleIsReissuedAfterAnAdministratorReplacesTheEnginesCA(t *testing.T) {
	engine, console := t.TempDir(), t.TempDir()
	eCert, eKey := filepath.Join(engine, "tls.crt"), filepath.Join(engine, "tls.key")
	cCert, cKey := filepath.Join(console, "tls.crt"), filepath.Join(console, "tls.key")
	if _, _, err := EnsureTLSCertForHost(eCert, eKey, publicHostDNS, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertSignedBy(cCert, cKey, eCert+".ca", eKey+".ca"); err != nil {
		t.Fatal(err)
	}
	consoleVerifies(t, cCert, cKey, eCert+".ca", publicHostDNS)
	consoleKey := readTLSFixture(t, cKey)

	// The engine is named something its CA does not cover: the CA is kept (nothing replaces it on
	// its own), and the console's pair stays valid under it.
	trusted := readTLSFixture(t, eCert+".ca")
	if _, _, err := EnsureTLSCertForHost(eCert, eKey, "other.example.test", false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(trusted, readTLSFixture(t, eCert+".ca")) {
		t.Fatal("renaming the engine replaced its CA")
	}
	if _, _, err := EnsureTLSCertSignedBy(cCert, cKey, eCert+".ca", eKey+".ca"); err != nil {
		t.Fatalf("the console's pair under the kept CA was refused: %v", err)
	}
	consoleVerifies(t, cCert, cKey, eCert+".ca", publicHostDNS)

	// An administrator replaces the CA: the console's pair is re-issued from the new one, same key.
	if err := RetireLocalCA(eCert, eKey); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertForHost(eCert, eKey, "other.example.test", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertSignedBy(cCert, cKey, eCert+".ca", eKey+".ca"); err != nil {
		t.Fatalf("the console's pair, signed by the retired CA, was refused: %v", err)
	}
	consoleVerifies(t, cCert, cKey, eCert+".ca", "other.example.test")
	if !bytes.Equal(consoleKey, readTLSFixture(t, cKey)) {
		t.Error("the console's key changed")
	}
}

// A console made fresh next to an engine named by a DNS alias carries that name: it takes its names
// from the CA the engine made, not from this machine's.
func TestSignedByFreshConsoleCarriesTheNameTheEngineWasDeclared(t *testing.T) {
	engine, console := t.TempDir(), t.TempDir()
	eCert, eKey := filepath.Join(engine, "tls.crt"), filepath.Join(engine, "tls.key")
	cCert, cKey := filepath.Join(console, "tls.crt"), filepath.Join(console, "tls.key")
	if _, _, err := EnsureTLSCertForHost(eCert, eKey, publicHostDNS, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertSignedBy(cCert, cKey, eCert+".ca", eKey+".ca"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{publicHostDNS, "localhost", "127.0.0.1"} {
		consoleVerifies(t, cCert, cKey, eCert+".ca", name)
	}
}

// A pair another installation's CA signed is still refused: only a CA this engine itself replaced is a
// reason to re-issue.
func TestSignedByStillRefusesAnotherInstallationsPair(t *testing.T) {
	engine, other, console := t.TempDir(), t.TempDir(), t.TempDir()
	eCert, eKey := filepath.Join(engine, "tls.crt"), filepath.Join(engine, "tls.key")
	oCert, oKey := filepath.Join(other, "tls.crt"), filepath.Join(other, "tls.key")
	cCert, cKey := filepath.Join(console, "tls.crt"), filepath.Join(console, "tls.key")
	for _, pair := range [][2]string{{eCert, eKey}, {oCert, oKey}} {
		if _, _, err := EnsureTLSCertForHost(pair[0], pair[1], publicHostDNS, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := EnsureTLSCertSignedBy(cCert, cKey, oCert+".ca", oKey+".ca"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTLSCertSignedBy(cCert, cKey, eCert+".ca", eKey+".ca"); err == nil {
		t.Fatal("a pair signed by another installation's CA was adopted")
	}
}

// Cockpit's certificate unit reads the engine's data directory read-only (ProtectSystem=strict; it writes only
// Cockpit's directory). Recovering an unfinished rotation must not try to remove the CA's staging files when none
// exists: on a read-only file system unlink answers EROFS even for a missing file, which failed the unit
// («remove /var/lib/olivares/tls.crt.ca.new: read-only file system»). A staging file that does exist and cannot be
// removed is still an error.
func TestSignedByTLSCertReadsTheEnginesDataDirectoryReadOnly(t *testing.T) {
	caPath, caKeyPath := engineCA(t)
	readOnly := filepath.Dir(caPath)
	restore := removeStaged
	t.Cleanup(func() { removeStaged = restore })
	removeStaged = func(path string) error {
		if filepath.Dir(path) == readOnly {
			return &os.PathError{Op: "remove", Path: path, Err: syscall.EROFS}
		}
		return restore(path)
	}
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	dns, ips := []string{"localhost", "server.example"}, []net.IP{net.ParseIP("127.0.0.1")}
	if created, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, ips); err != nil || !created {
		t.Fatalf("with the engine's directory read-only and nothing staged: created=%v, %v", created, err)
	}
	if err := os.WriteFile(caPath+".new", []byte("staged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ensureTLSCertSignedBy(cert, key, caPath, caKeyPath, dns, ips); err == nil {
		t.Fatal("a staged CA file that cannot be removed was passed over")
	}
}
