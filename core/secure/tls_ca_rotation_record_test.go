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
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// olderVersionRotation does what an earlier version did on its own when the server's addresses left
// its authority's names: a new CA for dns and ips, the leaf re-issued from it with the same key,
// published as one journaled step (commitTLSRotation). Nothing does it now; an install that went
// through one keeps its record, and a start finishes one that was interrupted.
func olderVersionRotation(t *testing.T, cert, key string, dns []string, ips []net.IP) error {
	t.Helper()
	ca, caKey, caPEM, caKeyPEM, err := buildLocalTLSCA(dns, ips)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := localTLSKey(key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "olivares"})
	if err != nil {
		t.Fatal(err)
	}
	leaf.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	leaf.DNSNames, leaf.IPAddresses = dns, ips
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, leafKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	bundle := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), caPEM...)
	return commitTLSRotation(cert, cert+".ca", key+".ca", &tlsRotation{caKeyPEM: caKeyPEM, caPEM: caPEM}, bundle)
}

// An authority an earlier version replaced on its own leaves a record the engine audits once and the
// console shows; an administrator's later replacement ends it.
func TestAnEarlierAutomaticCARotationKeepsItsRecord(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	first := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1"), net.ParseIP("192.168.1.20")}
	if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, first); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadCARotation(cert); ok {
		t.Fatal("a first start left a rotation record")
	}
	second := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1"), net.ParseIP("192.168.1.99")}
	if err := olderVersionRotation(t, cert, key, []string{"localhost"}, second); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, second); err != nil {
		t.Fatal(err)
	}
	r, ok := ReadCARotation(cert)
	if !ok || r.Recorded || time.Since(r.At) > time.Minute || len(r.Names) == 0 {
		t.Fatalf("rotation record = %+v, %v; want a fresh unrecorded one naming the new address", r, ok)
	}
	if err := MarkCARotationRecorded(cert); err != nil {
		t.Fatal(err)
	}
	if r, ok := ReadCARotation(cert); !ok || !r.Recorded {
		t.Fatalf("after marking: %+v, %v", r, ok)
	}
	// The administrator replaces the authority: the record belongs to the one that is gone.
	if err := RetireLocalCA(cert, key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, second); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadCARotation(cert); ok {
		t.Error("a rotation record outlived the authority it describes")
	}
}

// An earlier version's rotation interrupted at any boundary: once its marker was written a start
// finishes it, record included; before that a start discards what was staged and keeps the
// authority every device trusts, byte for byte, with no record.
func TestAnInterruptedEarlierRotationIsFinishedOrDiscardedByTheNextStart(t *testing.T) {
	committed := map[string]bool{"marker": true, "rename-ca-key": true, "rename-ca": true, "rename-leaf": true, "rename-record": true, "remove-marker": true}
	for _, step := range []string{"stage-ca-key", "stage-ca", "stage-leaf", "stage-record", "marker", "rename-ca-key", "rename-ca", "rename-leaf", "rename-record", "remove-marker"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
			first := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1"), net.ParseIP("192.168.1.20")}
			if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, first); err != nil {
				t.Fatal(err)
			}
			trusted := readTLSFixture(t, cert+".ca")
			second := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1"), net.ParseIP("192.168.1.99")}
			injectFault(t, step)
			if err := olderVersionRotation(t, cert, key, []string{"localhost"}, second); !errors.Is(err, errInjected) {
				t.Fatalf("the fault at %s did not reach the rotation: %v", step, err)
			}
			tlsPublishFault = nil
			if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, second); err != nil {
				t.Fatalf("the start after a fault at %s: %v", step, err)
			}
			r, ok := ReadCARotation(cert)
			if committed[step] {
				if !ok || r.Recorded || len(r.Names) == 0 {
					t.Fatalf("after a fault at %s the record is %+v, %v; want one for the CA served", step, r, ok)
				}
				return
			}
			if ok {
				t.Errorf("a rotation discarded at %s left a record: %+v", step, r)
			}
			if !bytes.Equal(trusted, readTLSFixture(t, cert+".ca")) {
				t.Errorf("a rotation discarded at %s changed the authority", step)
			}
		})
	}
}
