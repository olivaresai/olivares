// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The company's own certificate (B4 way B): an administrator uploads a chain and its key, the
// engine checks them and serves them from the TLS files, so the hot reload serves them with no
// restart. An invalid upload writes nothing; going back to the server's own authority is one call.

const companyHost = "ai.corp.example"

type companyPKI struct {
	root, inter       *x509.Certificate
	rootKey, interKey crypto.Signer
}

func newCompanyKey(t *testing.T) crypto.Signer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func issueCompanyCert(t *testing.T, tmpl, parent *x509.Certificate, pub crypto.PublicKey, signer crypto.Signer) *x509.Certificate {
	t.Helper()
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl.SerialNumber = serial
	if parent == nil {
		parent = tmpl
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newCompanyPKI(t *testing.T) companyPKI {
	t.Helper()
	now := time.Now()
	p := companyPKI{rootKey: newCompanyKey(t), interKey: newCompanyKey(t)}
	p.root = issueCompanyCert(t, &x509.Certificate{Subject: pkix.Name{CommonName: "Corp Root CA", Organization: []string{"Corp"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(10 * 365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}, nil, p.rootKey.Public(), p.rootKey)
	p.inter = issueCompanyCert(t, &x509.Certificate{Subject: pkix.Name{CommonName: "Corp Issuing CA", Organization: []string{"Corp"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(5 * 365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}, p.root, p.interKey.Public(), p.rootKey)
	return p
}

// leaf issues a server certificate from the intermediate for names, valid from notBefore to notAfter.
func (p companyPKI) leaf(t *testing.T, key crypto.Signer, names []string, notBefore, notAfter time.Time) *x509.Certificate {
	t.Helper()
	return issueCompanyCert(t, &x509.Certificate{Subject: pkix.Name{CommonName: names[0], Organization: []string{"Corp"}},
		DNSNames: names, NotBefore: notBefore, NotAfter: notAfter, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, p.inter, key.Public(), p.interKey)
}

func pemCerts(certs ...*x509.Certificate) []byte {
	var out []byte
	for _, c := range certs {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	return out
}

func pemKey(t *testing.T, key crypto.Signer) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// companyUpload is a valid upload for companyHost: the leaf, the intermediate and the root.
func companyUpload(t *testing.T, p companyPKI) (chainPEM, keyPEM []byte, leaf *x509.Certificate) {
	t.Helper()
	key := newCompanyKey(t)
	leaf = p.leaf(t, key, []string{companyHost}, time.Now().Add(-time.Hour), time.Now().Add(90*24*time.Hour))
	return pemCerts(leaf, p.inter, p.root), pemKey(t, key), leaf
}

// serveAndDial serves the loader on loopback and dials it trusting only roots, as a browser that
// has the company's root and not the server's own authority.
func serveAndDial(t *testing.T, loader *CertificateLoader, roots *x509.CertPool, name string) ([]*x509.Certificate, error) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: loader.GetCertificate, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.(*tls.Conn).Handshake()
		conn.Close()
	}()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", ln.Addr().String(),
		&tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates, nil
}

func ownPair(t *testing.T) (cert, key string, loader *CertificateLoader) {
	t.Helper()
	cert, key = tlsPair(t)
	if _, _, err := EnsureTLSCertForHost(cert, key, companyHost, false); err != nil {
		t.Fatal(err)
	}
	loader, err := NewCertificateLoader(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key, loader
}

func TestAnUploadedPairIsServedByTheSameLoader(t *testing.T) {
	cert, key, loader := ownPair(t)
	ownKey := readTLSFixture(t, key)
	p := newCompanyPKI(t)
	chainPEM, keyPEM, leaf := companyUpload(t, p)
	pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
	if err != nil {
		t.Fatalf("a valid company pair was refused: %v", err)
	}
	if err := InstallTLSPair(cert, key, pair, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The same loader, never rebuilt: a browser that trusts only the company's root reaches the server.
	roots := x509.NewCertPool()
	roots.AddCert(p.root)
	peers, err := serveAndDial(t, loader, roots, companyHost)
	if err != nil {
		t.Fatalf("a client trusting only the company's root does not reach the server: %v", err)
	}
	if !bytes.Equal(peers[0].Raw, leaf.Raw) || len(peers) != 2 || !bytes.Equal(peers[1].Raw, p.inter.Raw) {
		t.Errorf("served chain = %d certificates, want the leaf and the intermediate without the root", len(peers))
	}
	served, ok := loader.Served()
	if !ok || served.FingerprintSHA256 != pair.Summary().FingerprintSHA256 || !strings.Contains(served.Issuer, "Corp Issuing CA") {
		t.Errorf("Served() = %+v, want the company certificate", served)
	}
	if _, _, ok := loader.LocalCA(); ok {
		t.Error("the server still offers its own authority while the company certificate is served")
	}
	// The key is kept like every TLS key: 0600, beside the certificate.
	if info, err := os.Stat(key); err != nil {
		t.Error(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Errorf("the uploaded key's mode = %v, want 0600", info.Mode().Perm())
	}
	// The server's own pair is kept to come back to.
	if got := readTLSFixture(t, key+".local"); !bytes.Equal(got, ownKey) {
		t.Error("the server's own key was not kept beside the uploaded one")
	}
	for _, left := range []string{cert + ".upload", key + ".upload"} {
		if _, err := os.Stat(left); !os.IsNotExist(err) {
			t.Errorf("%s is left behind", filepath.Base(left))
		}
	}
	// A start keeps the uploaded pair: it is not the engine's own to renew.
	before := readTLSFixture(t, cert)
	if _, _, err := EnsureTLSCertForHost(cert, key, companyHost, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readTLSFixture(t, cert), before) {
		t.Error("a start changed the uploaded certificate")
	}
}

func TestAnUploadInAnyOrderServesTheChainLeafFirst(t *testing.T) {
	p := newCompanyPKI(t)
	key := newCompanyKey(t)
	leaf := p.leaf(t, key, []string{"*.corp.example"}, time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour))
	pair, err := ValidateTLSPair(pemCerts(p.root, p.inter, leaf), pemKey(t, key), companyHost, time.Now())
	if err != nil {
		t.Fatalf("a wildcard chain in reverse order was refused: %v", err)
	}
	if len(pair.chain) != 2 || !bytes.Equal(pair.chain[0], leaf.Raw) || !bytes.Equal(pair.chain[1], p.inter.Raw) {
		t.Error("the chain is not leaf then intermediate")
	}
}

func TestAnInvalidUploadIsRefusedAndChangesNothing(t *testing.T) {
	p := newCompanyPKI(t)
	now := time.Now()
	key := newCompanyKey(t)
	good := p.leaf(t, key, []string{companyHost}, now.Add(-time.Hour), now.Add(24*time.Hour))
	weakRSA, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	weak := p.leaf(t, weakRSA, []string{companyHost}, now.Add(-time.Hour), now.Add(24*time.Hour))
	encrypted := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{1, 2, 3}})
	cases := []struct {
		name        string
		chain, key  []byte
		host        string
		want        TLSPairProblem
		wantMessage string
	}{
		{"key of another certificate", pemCerts(good, p.inter, p.root), pemKey(t, newCompanyKey(t)), companyHost, TLSKeyMismatch, "does not belong"},
		{"expired", pemCerts(p.leaf(t, key, []string{companyHost}, now.Add(-48*time.Hour), now.Add(-time.Hour)), p.inter, p.root), pemKey(t, key), companyHost, TLSCertificateExpired, "expired"},
		{"not yet valid", pemCerts(p.leaf(t, key, []string{companyHost}, now.Add(time.Hour), now.Add(48*time.Hour)), p.inter, p.root), pemKey(t, key), companyHost, TLSCertificateExpired, "valid from"},
		{"another name", pemCerts(p.leaf(t, key, []string{"other.corp.example"}, now.Add(-time.Hour), now.Add(24*time.Hour)), p.inter, p.root), pemKey(t, key), companyHost, TLSNameMismatch, "other.corp.example"},
		{"no intermediate", pemCerts(good, p.root), pemKey(t, key), companyHost, TLSChainIncomplete, "intermediate"},
		{"no root and not public", pemCerts(good, p.inter), pemKey(t, key), companyHost, TLSChainIncomplete, "root"},
		{"weak RSA key", pemCerts(weak, p.inter, p.root), pemKey(t, weakRSA), companyHost, TLSKeyTooWeak, "1024"},
		{"passphrase on the key", pemCerts(good, p.inter, p.root), encrypted, companyHost, TLSKeyUnreadable, "passphrase"},
		{"key in the certificate field", pemKey(t, key), pemKey(t, key), companyHost, TLSCertificateUnreadable, "private key"},
		{"nothing PEM", []byte("MIIB..."), pemKey(t, key), companyHost, TLSCertificateUnreadable, "PEM"},
		{"an authority in the server's place", pemCerts(p.inter, p.root), pemKey(t, p.interKey), companyHost, TLSCertificateInvalid, "authority"},
		{"no server address", pemCerts(good, p.inter, p.root), pemKey(t, key), "", TLSAddressRequired, "address"},
	}
	cert, keyPath, loader := ownPair(t)
	beforeCert, beforeKey := readTLSFixture(t, cert), readTLSFixture(t, keyPath)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateTLSPair(tc.chain, tc.key, tc.host, now)
			var refusal *TLSPairRefusal
			if !errors.As(err, &refusal) || refusal.Problem != tc.want {
				t.Fatalf("ValidateTLSPair = %v, want problem %d", err, tc.want)
			}
			if !strings.Contains(refusal.Message, tc.wantMessage) {
				t.Errorf("message %q does not say %q", refusal.Message, tc.wantMessage)
			}
			if strings.Contains(refusal.Message, "PRIVATE KEY-----") {
				t.Errorf("message carries key material: %q", refusal.Message)
			}
		})
	}
	if !bytes.Equal(readTLSFixture(t, cert), beforeCert) || !bytes.Equal(readTLSFixture(t, keyPath), beforeKey) {
		t.Error("a refused upload changed the served pair")
	}
	if _, _, ok := loader.LocalCA(); !ok {
		t.Error("a refused upload stopped the server's own authority")
	}
}

func TestRevertingServesTheOwnAuthorityAgainWithTheSameKey(t *testing.T) {
	cert, key, loader := ownPair(t)
	ownKey := readTLSFixture(t, key)
	ownCA, _, _ := loader.LocalCA()
	p := newCompanyPKI(t)
	for i := 0; i < 2; i++ { // a second upload sets the first aside and keeps the own pair as it was
		chainPEM, keyPEM, _ := companyUpload(t, p)
		pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := InstallTLSPair(cert, key, pair, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(readTLSFixture(t, key+".local"), ownKey) {
		t.Fatal("a second upload replaced the kept own key")
	}
	if err := RevertToLocalTLS(cert, key, companyHost, time.Now()); err != nil {
		t.Fatal(err)
	}
	ca, _, ok := loader.LocalCA()
	if !ok || !bytes.Equal(ca, ownCA) {
		t.Fatal("after the revert the server does not serve its own authority")
	}
	if !bytes.Equal(readTLSFixture(t, key), ownKey) {
		t.Error("the revert changed the server's own key: a pin on it would break")
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	if _, err := serveAndDial(t, loader, roots, companyHost); err != nil {
		t.Errorf("a device that trusts the server's own authority does not reach it after the revert: %v", err)
	}
	// Nothing uploaded is deleted: both company pairs are set aside, each key 0600.
	asideKeys, _ := filepath.Glob(key + ".operator-*")
	asideCerts, _ := filepath.Glob(cert + ".operator-*")
	if len(asideKeys) != 2 || len(asideCerts) != 2 {
		t.Errorf("set aside %d keys and %d certificates, want 2 and 2", len(asideKeys), len(asideCerts))
	}
	for _, k := range asideKeys {
		if info, err := os.Stat(k); err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", filepath.Base(k), info.Mode().Perm())
		}
	}
	if _, err := os.Stat(key + ".local"); !os.IsNotExist(err) {
		t.Error("the kept own key is still beside the served one after the revert")
	}
	if err := RevertToLocalTLS(cert, key, companyHost, time.Now()); !errors.Is(err, ErrNoUploadedTLSPair) {
		t.Errorf("a second revert = %v, want ErrNoUploadedTLSPair", err)
	}
}

func TestRevertingWithNoKeptPairIssuesFromTheLocalCA(t *testing.T) {
	cert, key, loader := ownPair(t)
	ownCA, _, _ := loader.LocalCA()
	p := newCompanyPKI(t)
	chainPEM, keyPEM, _ := companyUpload(t, p)
	pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallTLSPair(cert, key, pair, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The kept pair is lost (restored from an old backup, say): the local CA issues a new leaf.
	_ = os.Remove(cert + ".local")
	_ = os.Remove(key + ".local")
	if err := RevertToLocalTLS(cert, key, companyHost, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ca, _, ok := loader.LocalCA(); !ok || !bytes.Equal(ca, ownCA) {
		t.Fatal("after the revert the server does not serve a leaf of its own authority")
	}
	if bytes.Equal(readTLSFixture(t, key), keyPEM) {
		t.Error("the company's key became the server's own")
	}
}

func TestAnUploadInterruptedAtAnyBoundaryRecovers(t *testing.T) {
	for _, tc := range []struct {
		step    string
		company bool
	}{{"upload-stage-key", false}, {"upload-stage-cert", true}, {"upload-rename-key", true}} {
		t.Run(tc.step, func(t *testing.T) {
			cert, key, _ := ownPair(t)
			p := newCompanyPKI(t)
			chainPEM, keyPEM, leaf := companyUpload(t, p)
			pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			injectFault(t, tc.step)
			if err := InstallTLSPair(cert, key, pair, time.Now()); !errors.Is(err, errInjected) {
				t.Fatalf("the fault at %s did not reach the upload: %v", tc.step, err)
			}
			tlsPublishFault = nil
			// The next start finds a pair that loads: the upload finished, or the own pair untouched.
			if _, _, err := EnsureTLSCertForHost(cert, key, companyHost, false); err != nil {
				t.Fatalf("the start after the fault: %v", err)
			}
			served := tlsLeaf(t, cert, key)
			if got := bytes.Equal(served.Raw, leaf.Raw); got != tc.company {
				t.Errorf("serves the company certificate = %v, want %v", got, tc.company)
			}
			for _, left := range []string{cert + ".upload", key + ".upload"} {
				if _, err := os.Stat(left); !os.IsNotExist(err) {
					t.Errorf("%s is left behind", filepath.Base(left))
				}
			}
		})
	}
}

// installCompanyPair puts a fresh company pair for companyHost in place at now and returns its leaf.
func installCompanyPair(t *testing.T, cert, key string, p companyPKI, now time.Time) *x509.Certificate {
	t.Helper()
	chainPEM, keyPEM, leaf := companyUpload(t, p)
	pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallTLSPair(cert, key, pair, now); err != nil {
		t.Fatal(err)
	}
	return leaf
}

// A revert with no kept own pair removes the uploaded pair and issues a new leaf. A stop between
// its two removes must never leave the company's key to become the server's own at the next start
// (localTLSKey reads whatever key is there): the key goes first.
func TestARevertInterruptedBetweenItsRemovesNeverAdoptsTheCompanyKey(t *testing.T) {
	cert, key, _ := ownPair(t)
	p := newCompanyPKI(t)
	leaf := installCompanyPair(t, cert, key, p, time.Now())
	_ = os.Remove(cert + ".local")
	_ = os.Remove(key + ".local")
	injectFault(t, "revert-remove")
	if err := RevertToLocalTLS(cert, key, companyHost, time.Now()); !errors.Is(err, errInjected) {
		t.Fatalf("the fault between the removes did not reach the revert: %v", err)
	}
	tlsPublishFault = nil
	if _, _, err := EnsureTLSCertForHost(cert, key, companyHost, false); err != nil {
		t.Fatalf("the start after the stop: %v", err)
	}
	served := tlsLeaf(t, cert, key)
	if ca := localCACertificate(cert + ".ca"); ca == nil || served.CheckSignatureFrom(ca) != nil {
		t.Fatal("after the stop the start does not serve a leaf of the server's own authority")
	}
	if served.PublicKey.(interface{ Equal(crypto.PublicKey) bool }).Equal(leaf.PublicKey) {
		t.Fatal("the server's own leaf certifies the company's private key")
	}
}

// Every replaced or reverted upload is set aside, key and certificate. Only the newest three pairs
// are kept: older private keys of retired certificates are not kept forever.
func TestOnlyTheNewestThreeSetAsidePairsAreKept(t *testing.T) {
	cert, key, _ := ownPair(t)
	p := newCompanyPKI(t)
	base := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	var leaves []*x509.Certificate
	for i := 0; i < 5; i++ { // the first sets the own pair beside (.local); each later one sets the previous upload aside
		leaves = append(leaves, installCompanyPair(t, cert, key, p, base.Add(time.Duration(i)*time.Minute)))
	}
	if err := RevertToLocalTLS(cert, key, companyHost, base.Add(5*time.Minute)); err != nil { // sets the fifth aside
		t.Fatal(err)
	}
	keys, _ := filepath.Glob(key + ".operator-*")
	certs, _ := filepath.Glob(cert + ".operator-*")
	if len(keys) != 3 || len(certs) != 3 {
		t.Fatalf("kept %d keys and %d certificates set aside, want the newest 3 of each", len(keys), len(certs))
	}
	for i, want := range []time.Time{base.Add(3 * time.Minute), base.Add(4 * time.Minute), base.Add(5 * time.Minute)} {
		suffix := ".operator-" + want.Format("20060102T150405Z")
		if !fileExists(key+suffix) || !fileExists(cert+suffix) {
			t.Errorf("the pair set aside at %s is gone", want.Format(time.RFC3339))
			continue
		}
		block, _ := pem.Decode(readTLSFixture(t, cert+suffix))
		if block == nil || !bytes.Equal(block.Bytes, leaves[i+2].Raw) {
			t.Errorf("the pair set aside at %s is not upload %d", want.Format(time.RFC3339), i+3)
		}
	}
}

// Replacing the server's own authority and an upload write the same files: one waits for the other,
// and a replacement that comes after an upload finds no authority of the server's own to retire.
func TestACAReplacementWaitsForAnUploadInProgress(t *testing.T) {
	cert, key, _ := ownPair(t)
	p := newCompanyPKI(t)
	chainPEM, keyPEM, leaf := companyUpload(t, p)
	pair, err := ValidateTLSPair(chainPEM, keyPEM, companyHost, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writing, release := make(chan struct{}), make(chan struct{})
	tlsPublishFault = func(step string) error {
		if step == "upload-stage-key" {
			close(writing)
			<-release
		}
		return nil
	}
	t.Cleanup(func() { tlsPublishFault = nil })
	uploaded := make(chan error, 1)
	go func() { uploaded <- InstallTLSPair(cert, key, pair, time.Now()) }()
	<-writing
	retired := make(chan error, 1)
	go func() { retired <- RetireLocalCA(cert, key) }()
	select {
	case err := <-retired:
		close(release)
		<-uploaded
		t.Fatalf("the CA replacement ran while the upload was writing the same files (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-uploaded; err != nil {
		t.Fatal(err)
	}
	if err := <-retired; !errors.Is(err, ErrNoLocalTLSPair) {
		t.Errorf("a replacement after the upload = %v, want ErrNoLocalTLSPair", err)
	}
	if !bytes.Equal(tlsLeaf(t, cert, key).Raw, leaf.Raw) || !fileExists(cert+".ca") || !fileExists(key+".ca") {
		t.Error("the replacement removed the uploaded certificate or the server's own authority")
	}
}
