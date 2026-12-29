// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// A new local CA, its key and the leaf it signs are three files. A restart or an I/O error between
// two of them must never leave a pair that cannot boot: a fault at each publication boundary,
// followed by a normal retry, recovers a CA, key and leaf that match, and keeps the leaf key.

var errInjected = errors.New("injected fault")

func injectFault(t *testing.T, step string) {
	t.Helper()
	tlsPublishFault = func(s string) error {
		if s == step {
			return errInjected
		}
		return nil
	}
	t.Cleanup(func() { tlsPublishFault = nil })
}

// assertWholePair checks that the CA certificate matches its key, the leaf verifies for name under
// that CA, the pair loads, and no staging or journal file is left behind.
func assertWholePair(t *testing.T, cert, key, name string) {
	t.Helper()
	caPEM := readTLSFixture(t, cert+".ca")
	block, _ := pem.Decode(caPEM)
	if block == nil {
		t.Fatal("no CA certificate")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tls.LoadX509KeyPair(cert+".ca", key+".ca"); err != nil {
		t.Fatalf("the CA certificate and key do not match: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		t.Fatalf("the leaf and its key do not load: %v", err)
	}
	leaf, _ := x509.ParseCertificate(pair.Certificate[0])
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
		t.Errorf("the leaf does not verify for %q under the CA: %v", name, err)
	}
	for _, left := range []string{cert + ".new", key + ".ca.new", cert + ".ca.new", cert + ".rotate", cert + ".retire"} {
		if _, err := os.Stat(left); !os.IsNotExist(err) {
			t.Errorf("%s is left behind", filepath.Base(left))
		}
	}
}

// An earlier version's rotation interrupted at any boundary (nothing rotates on its own now, see
// olderVersionRotation): once its marker was written the next start finishes it, else it discards
// what was staged and keeps the authority. Either way the pair is whole and the leaf key stays.
func TestARotationInterruptedAtAnyBoundaryRecoversOnRetry(t *testing.T) {
	committed := map[string]bool{"marker": true, "rename-ca-key": true, "rename-ca": true, "rename-leaf": true, "remove-marker": true}
	for _, step := range []string{"stage-ca-key", "stage-ca", "stage-leaf", "marker", "rename-ca-key", "rename-ca", "rename-leaf", "remove-marker"} {
		t.Run(step, func(t *testing.T) {
			cert, key := tlsPair(t)
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
				t.Fatal(err)
			}
			leafKey, trusted := readTLSFixture(t, key), readTLSFixture(t, cert+".ca")
			injectFault(t, step)
			loopback := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
			if err := olderVersionRotation(t, cert, key, []string{"localhost", "other.example.test"}, loopback); !errors.Is(err, errInjected) {
				t.Fatalf("the fault at %s did not reach the rotation: %v", step, err)
			}
			tlsPublishFault = nil
			if _, _, err := EnsureTLSCertForHost(cert, key, "other.example.test", false); err != nil {
				t.Fatalf("the start after a fault at %s: %v", step, err)
			}
			if committed[step] {
				assertWholePair(t, cert, key, "other.example.test")
			} else {
				if !bytes.Equal(trusted, readTLSFixture(t, cert+".ca")) {
					t.Errorf("a rotation discarded at %s changed the authority", step)
				}
				assertWholePair(t, cert, key, "localhost")
			}
			if !bytes.Equal(leafKey, readTLSFixture(t, key)) {
				t.Error("the leaf key changed")
			}
		})
	}
}

func TestARetirementInterruptedAtAnyBoundaryCompletesOnTheNextStart(t *testing.T) {
	for _, step := range []string{"retire-marker", "retire-leaf", "retire-ca", "retire-ca-key", "retire-remove-marker"} {
		t.Run(step, func(t *testing.T) {
			cert, key := tlsPair(t)
			writeUnlimitedLocalCA(t, cert+".ca", key+".ca")
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
				t.Fatal(err)
			}
			oldCA, leafKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key)
			injectFault(t, step)
			if err := RetireLocalCA(cert, key); !errors.Is(err, errInjected) {
				t.Fatalf("the fault at %s did not reach the retirement: %v", step, err)
			}
			tlsPublishFault = nil
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
				t.Fatalf("the start after a fault at %s: %v", step, err)
			}
			assertWholePair(t, cert, key, publicHostDNS)
			if bytes.Equal(oldCA, readTLSFixture(t, cert+".ca")) {
				t.Error("the retired authority is still served")
			}
			if !bytes.Equal(leafKey, readTLSFixture(t, key)) {
				t.Error("the leaf key changed")
			}
			if _, limited, _ := CAScopeOfFile(cert + ".ca"); !limited {
				t.Error("the replacement is not limited")
			}
		})
	}
}

// An administrator who no longer trusts the keys gets a new authority and a new key of the server,
// from an authority that is limited already, and whatever the moment the work was cut at.
func TestANewAuthorityWithANewServerKeyCompletesFromAnyBoundary(t *testing.T) {
	for _, step := range []string{"", "retire-marker", "retire-leaf", "retire-ca", "retire-ca-key", "retire-server-key", "retire-remove-marker"} {
		t.Run("cut at "+step, func(t *testing.T) {
			cert, key := tlsPair(t)
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
				t.Fatal(err)
			}
			if _, limited, _ := CAScopeOfFile(cert + ".ca"); !limited {
				t.Fatal("the authority to replace is not limited, so this proves nothing")
			}
			oldCA, oldCAKey, oldKey := readTLSFixture(t, cert+".ca"), readTLSFixture(t, key+".ca"), readTLSFixture(t, key)
			if step != "" {
				injectFault(t, step)
			}
			if err := RetireLocalCAAndServerKey(cert, key); (step == "") != (err == nil) || err != nil && !errors.Is(err, errInjected) {
				t.Fatalf("retiring, with a fault at %q: %v", step, err)
			}
			tlsPublishFault = nil
			if _, _, err := EnsureTLSCertForHost(cert, key, publicHostDNS, false); err != nil {
				t.Fatalf("the next start: %v", err)
			}
			assertWholePair(t, cert, key, publicHostDNS)
			if bytes.Equal(oldCA, readTLSFixture(t, cert+".ca")) || bytes.Equal(oldCAKey, readTLSFixture(t, key+".ca")) {
				t.Error("the retired authority is still in use")
			}
			if bytes.Equal(oldKey, readTLSFixture(t, key)) {
				t.Error("the server kept its key")
			}
			if fileExists(cert + ".retire") {
				t.Error("the marker was left there")
			}
		})
	}
}
