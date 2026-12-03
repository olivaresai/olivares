// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/secure"
)

// The journey 1 restore: IT backs the server up and restores it on a second clean machine, moves
// the server's name there, and people open it as before. Real use found the restored server
// serving a certificate from the clean machine's own authority that named only localhost: the
// bundle carried no TLS material, and the clean machine's authority did not permit the restored
// server's name. The restored server serves the certificate the server had.

const drTLSHost = "ai.larkspur.example"

// The TLS files a server keeps in its data directory: the certificate it serves and its key, its
// own authority and that authority's key, and its own pair kept while a company one is served.
var drTLSFiles = []string{"tls.crt", "tls.key", "tls.crt.ca", "tls.key.ca", "tls.crt.local", "tls.key.local"}

func readDRTLSFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, name := range drTLSFiles {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		files[name] = b
	}
	return files
}

// A company's PKI as an administrator uploads it: the company root and a server certificate for
// the server's name, with its key.
func drCompanyPair(t *testing.T, host string) (chainPEM, keyPEM []byte, leaf *x509.Certificate) {
	t.Helper()
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Larkspur Freight Root"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(5 * 365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, rootKey.Public(), rootKey)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, root, leafKey.Public(), rootKey)
	if err != nil {
		t.Fatal(err)
	}
	if leaf, err = x509.ParseCertificate(leafDER); err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	chainPEM = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})...)
	return chainPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), leaf
}

// servedLeaf is the first certificate of the pair the server serves.
func servedLeaf(t *testing.T, dir string) *x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "tls.crt"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("tls.crt holds no certificate")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

// cleanMachine is a second clean machine after the package's first start: a data directory with
// its own authority, limited to that machine's names.
func cleanMachine(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(dst, "tls.crt"), filepath.Join(dst, "tls.key"), "", false); err != nil {
		t.Fatal(err)
	}
	return dst
}

// restoreNoteNames reports whether the restore's note on the server's own certificate lists name
// among the names it answers at.
func restoreNoteNames(out, name string) bool {
	_, rest, found := strings.Cut(out, "it answers at ")
	if !found {
		return false
	}
	listed, _, _ := strings.Cut(rest, ", the names its authority was made for")
	return slices.Contains(strings.Split(listed, ", "), name)
}

func TestDRRestoreServesTheCertificateTheServerHad(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	pf := l3Passphrase(t)

	t.Run("the company certificate an administrator uploaded", func(t *testing.T) {
		src := t.TempDir()
		seedDataDir(t, src)
		cert, key := filepath.Join(src, "tls.crt"), filepath.Join(src, "tls.key")
		if _, _, err := secure.EnsureTLSCertForHost(cert, key, drTLSHost, false); err != nil {
			t.Fatal(err)
		}
		chain, keyPEM, company := drCompanyPair(t, drTLSHost)
		pair, err := secure.ValidateTLSPair(chain, keyPEM, drTLSHost, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := secure.InstallTLSPair(cert, key, pair, time.Now()); err != nil {
			t.Fatal(err)
		}
		want := readDRTLSFiles(t, src)
		if len(want) != len(drTLSFiles) {
			t.Fatalf("the source holds %d of the %d TLS files", len(want), len(drTLSFiles))
		}
		bundle := filepath.Join(t.TempDir(), "estate.drbundle")
		if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
			t.Fatalf("backup: %v\n%s", err, out)
		}

		dst := cleanMachine(t)
		if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
			t.Fatalf("restore: %v\n%s", err, out)
		}
		got := readDRTLSFiles(t, dst)
		for _, name := range drTLSFiles {
			if !bytes.Equal(got[name], want[name]) {
				t.Errorf("%s after the restore is not the server's", name)
			}
		}
		// The start serves what the server served: the company certificate, at the server's name.
		if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(dst, "tls.crt"), filepath.Join(dst, "tls.key"), drTLSHost, false); err != nil {
			t.Fatal(err)
		}
		if leaf := servedLeaf(t, dst); !leaf.Equal(company) {
			t.Fatalf("the restored server serves %q issued by %q, want the company certificate", leaf.Subject.CommonName, leaf.Issuer.CommonName)
		}
	})

	t.Run("the server's own authority, every computer told to trust it", func(t *testing.T) {
		src := t.TempDir()
		seedDataDir(t, src)
		if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(src, "tls.crt"), filepath.Join(src, "tls.key"), drTLSHost, false); err != nil {
			t.Fatal(err)
		}
		authority := readDRTLSFiles(t, src)["tls.crt.ca"]
		bundle := filepath.Join(t.TempDir(), "estate.drbundle")
		if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
			t.Fatalf("backup: %v\n%s", err, out)
		}

		dst := cleanMachine(t)
		if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
			t.Fatalf("restore: %v\n%s", err, out)
		}
		if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(dst, "tls.crt"), filepath.Join(dst, "tls.key"), drTLSHost, false); err != nil {
			t.Fatal(err)
		}
		leaf := servedLeaf(t, dst)
		if err := leaf.VerifyHostname(drTLSHost); err != nil {
			t.Fatalf("the restored server's certificate does not name %s (names %v, %v): %v", drTLSHost, leaf.DNSNames, leaf.IPAddresses, err)
		}
		if got := readDRTLSFiles(t, dst)["tls.crt.ca"]; !bytes.Equal(got, authority) {
			t.Fatal("the restored server signs with the clean machine's authority, not the one every computer trusts")
		}
	})

	t.Run("the server's own authority, the second machine declaring no address", func(t *testing.T) {
		// The second machine as the how-to installs it: no address declared, and its own names,
		// which the server's authority does not cover. The restored server still serves the
		// certificate the server had, at the server's name, not one for loopback alone.
		src := t.TempDir()
		seedDataDir(t, src)
		if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(src, "tls.crt"), filepath.Join(src, "tls.key"), drTLSHost, false); err != nil {
			t.Fatal(err)
		}
		want := readDRTLSFiles(t, src)
		bundle := filepath.Join(t.TempDir(), "estate.drbundle")
		if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
			t.Fatalf("backup: %v\n%s", err, out)
		}

		dst := cleanMachine(t)
		out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force")
		if err != nil {
			t.Fatalf("restore: %v\n%s", err, out)
		}
		// IT is told at the restore where the restored certificate answers, so it points those
		// names at this machine rather than finding out from a browser's warning. The authority
		// was made for the server's declared address and, as declaring one adds to them, the
		// server machine's own names: the note lists them all, the declared address among them.
		if !restoreNoteNames(out, drTLSHost) {
			t.Errorf("the restore does not name where the restored certificate answers:\n%s", out)
		}
		if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(dst, "tls.crt"), filepath.Join(dst, "tls.key"), "", false); err != nil {
			t.Fatal(err)
		}
		leaf := servedLeaf(t, dst)
		if err := leaf.VerifyHostname(drTLSHost); err != nil {
			t.Errorf("the restored server's certificate does not name %s (names %v, %v): %v", drTLSHost, leaf.DNSNames, leaf.IPAddresses, err)
		}
		got := readDRTLSFiles(t, dst)
		for _, name := range []string{"tls.crt", "tls.key", "tls.crt.ca", "tls.key.ca"} {
			if !bytes.Equal(got[name], want[name]) {
				t.Errorf("%s after the restored server's first start is not the server's", name)
			}
		}
	})

	t.Run("a bundle that carries no certificate", func(t *testing.T) {
		// A server whose TLS files the deployment owns (--tls-cert and --tls-key elsewhere, or
		// plain HTTP behind a proxy) leaves none in its data directory: the restore keeps the
		// machine's own and says what IT does.
		src := t.TempDir()
		seedDataDir(t, src)
		bundle := filepath.Join(t.TempDir(), "estate.drbundle")
		if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
			t.Fatalf("backup: %v\n%s", err, out)
		}
		dst := cleanMachine(t)
		before := readDRTLSFiles(t, dst)
		out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force")
		if err != nil {
			t.Fatalf("restore: %v\n%s", err, out)
		}
		after := readDRTLSFiles(t, dst)
		for name, b := range before {
			if !bytes.Equal(after[name], b) {
				t.Errorf("%s changed though the bundle carries no certificate", name)
			}
		}
		if !strings.Contains(out, "carries no TLS certificate") {
			t.Fatalf("the restore must say that the bundle carries no certificate and what to do:\n%s", out)
		}
	})
}
