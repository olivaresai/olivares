// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// startTogether runs start for each of n servers at the same moment.
func startTogether(n int, start func(server int)) {
	at, done := make(chan struct{}), make(chan struct{})
	for server := range n {
		go func() {
			<-at
			start(server)
			done <- struct{}{}
		}()
	}
	close(at)
	for range n {
		<-done
	}
}

// Servers that share a data directory serve one certificate of one authority, also when they start at
// the same moment on an empty one, and each has a name of its own.
func TestServersThatStartTogetherHaveOneCertificateAuthority(t *testing.T) {
	const servers = 6
	for range 25 {
		cert, key := tlsPair(t)
		var created [servers]bool
		var errs [servers]error
		var served [servers]tls.Certificate
		startTogether(servers, func(i int) {
			created[i], _, errs[i] = ensureTLSCert(cert, key, []string{"localhost", fmt.Sprintf("server-%d", i)}, []net.IP{net.IPv4(127, 0, 0, 1)})
			if errs[i] == nil {
				served[i], errs[i] = tls.LoadX509KeyPair(cert, key)
			}
		})
		ca := caOf(t, cert)
		issued := 0
		for i := range servers {
			if errs[i] != nil {
				t.Fatalf("server %d: %v", i, errs[i])
			}
			if created[i] {
				issued++
			}
			if len(served[i].Certificate) != 2 || !bytes.Equal(served[i].Certificate[1], ca.Raw) || served[i].Leaf.CheckSignatureFrom(ca) != nil {
				t.Fatalf("server %d serves a certificate that is not of the authority in the data directory", i)
			}
		}
		if issued != 1 {
			t.Fatalf("%d servers say that they issued the certificate, want 1", issued)
		}
		if info, err := os.Stat(cert); err != nil || info.Mode().Perm() != 0o644 {
			t.Fatalf("the certificate: %v, %v; want mode 0644", info, err)
		}
		if again, _, err := ensureTLSCert(cert, key, []string{"localhost", "server-0"}, []net.IP{net.IPv4(127, 0, 0, 1)}); err != nil || again {
			t.Fatalf("the next start issues another one: %v, %v", again, err)
		}
	}
}

// updatedFrom105 is a data directory that 1.0.5 made for host and that an update finds: its TLS files,
// and the record of a rotation from before. It returns the authority that the devices trust.
func updatedFrom105(t *testing.T, cert, key, host string) *x509.Certificate {
	t.Helper()
	old := serverUpTo105(t, cert, key, []string{"localhost", host}, []net.IP{net.IPv4(127, 0, 0, 1)})
	record := CARotation{At: time.Now().AddDate(0, -3, 0).UTC(), Names: []string{host}, Recorded: true}
	if err := writeCARotation(caRotationPath(cert), record, old); err != nil {
		t.Fatal(err)
	}
	return old
}

// rewriteOf106 leaves what a start of 1.0.6 leaves when it stops while it writes the authority old again:
// the new certificate and its record under the names of the stage, and the marker that says they are whole.
func rewriteOf106(t *testing.T, cert, key string, old *x509.Certificate) {
	t.Helper()
	signer, err := localTLSKey(key + ".ca")
	if err != nil {
		t.Fatal(err)
	}
	again := *old
	if again.SerialNumber, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128)); err != nil {
		t.Fatal(err)
	}
	permitNoOtherNames(&again)
	der, err := x509.CreateCertificate(rand.Reader, &again, &again, signer.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	record, ok := ReadCARotation(cert)
	if !ok {
		t.Fatal("the fixture holds no record")
	}
	if err := errors.Join(
		writeTLSCertificate(cert+".ca.new", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		writeCARotation(caRotationPath(cert)+".new", record, ca),
		writeSecret(cert+".rotate", []byte("rotate\n")),
	); err != nil {
		t.Fatal(err)
	}
}

// assertUpdatedFrom105 checks what the update of a data directory with the authority old leaves: that same
// authority in a certificate that Java reads, its record, a whole pair for host, and no file of the work.
func assertUpdatedFrom105(t *testing.T, cert, key, host string, old *x509.Certificate) {
	t.Helper()
	assertWholePair(t, cert, key, host)
	ca := caOf(t, cert)
	if n := emptyConstraintNames(t, ca); n != 0 {
		t.Fatalf("the authority still holds %d names that Java refuses", n)
	}
	if !sameAuthority(ca, old) {
		t.Fatal("the authority has another name or key: every device would have to trust the server again")
	}
	if err := verifiesWith(t, old, cert, host); err != nil {
		t.Fatalf("a device that trusts the old certificate refuses the server: %v", err)
	}
	if _, ok := ReadCARotation(cert); !ok {
		t.Fatal("the record of the earlier rotation is lost")
	}
	for _, pattern := range []string{".olivares-secret-*", "*.new", "*.rotate"} {
		if left, err := filepath.Glob(filepath.Join(filepath.Dir(cert), pattern)); err != nil || len(left) != 0 {
			t.Fatalf("left behind: %v, %v", left, err)
		}
	}
}

// The first start after the move from 1.0.5 writes the authority's certificate again. Servers that share
// the data directory and do it at the same moment all start, each serves a certificate of the authority
// in the directory, and a device that trusts the certificate of 1.0.5 accepts every one of them. So they
// do when a start of 1.0.6 stopped in the middle of that work, which they finish together.
func TestServersThatStartTogetherAfterAnUpdateKeepOneCertificateAuthority(t *testing.T) {
	const servers, rounds, host = 6, 25, "ai.example.test"
	for _, found := range []struct {
		name    string
		prepare func(t *testing.T, cert, key string, old *x509.Certificate)
	}{
		{"the files of 1.0.5", func(*testing.T, string, string, *x509.Certificate) {}},
		{"a rewrite that 1.0.6 did not finish", rewriteOf106},
	} {
		t.Run(found.name, func(t *testing.T) {
			for range rounds {
				cert, key := tlsPair(t)
				old := updatedFrom105(t, cert, key, host)
				found.prepare(t, cert, key, old)
				names := func(server int) []string {
					if server == 0 { // the server whose name the authority was made for
						return []string{"localhost", host}
					}
					return []string{"localhost", host, fmt.Sprintf("server-%d", server)}
				}
				var errs [servers]error
				var served [servers]tls.Certificate
				startTogether(servers, func(i int) {
					if _, _, errs[i] = ensureTLSCert(cert, key, names(i), []net.IP{net.IPv4(127, 0, 0, 1)}); errs[i] == nil {
						served[i], errs[i] = tls.LoadX509KeyPair(cert, key)
					}
				})
				for i, err := range errs {
					if err != nil {
						t.Fatalf("server %d does not start: %v", i, err)
					}
				}
				assertUpdatedFrom105(t, cert, key, host, old)
				ca := caOf(t, cert)
				trusted := x509.NewCertPool()
				trusted.AddCert(old)
				for i := range servers {
					if len(served[i].Certificate) != 2 || !bytes.Equal(served[i].Certificate[1], ca.Raw) || served[i].Leaf.CheckSignatureFrom(ca) != nil {
						t.Fatalf("server %d serves a certificate that is not of the authority in the data directory", i)
					}
					sent := x509.NewCertPool()
					sent.AddCert(ca)
					if _, err := served[i].Leaf.Verify(x509.VerifyOptions{Roots: trusted, Intermediates: sent, DNSName: host}); err != nil {
						t.Fatalf("a device that trusts the certificate of 1.0.5 refuses server %d: %v", i, err)
					}
				}
				for i := range servers {
					if again, _, err := ensureTLSCert(cert, key, names(i), []net.IP{net.IPv4(127, 0, 0, 1)}); err != nil || again {
						t.Fatalf("the next start of server %d issues another certificate: %v, %v", i, again, err)
					}
				}
			}
		})
	}
}

// Whatever step a start has reached, another server can do the whole work in between: the first one goes
// on, or starts its check again when the file it was about to move is gone, and both agree.
func TestAStartGoesOnWhenAnotherServerDoesItsWorkInBetween(t *testing.T) {
	const host = "ai.example.test"
	start := func(cert, key string) error {
		_, _, err := ensureTLSCert(cert, key, []string{"localhost", host}, []net.IP{net.IPv4(127, 0, 0, 1)})
		return err
	}
	for _, tc := range []struct {
		step    string
		prepare func(t *testing.T, cert, key string, old *x509.Certificate)
	}{
		{"rewrite-record", nil}, {"rewrite-ca", nil}, {"rewritten", nil},
		{"rename-ca", rewriteOf106}, {"rename-record", rewriteOf106}, {"remove-marker", rewriteOf106},
	} {
		t.Run(tc.step, func(t *testing.T) {
			cert, key := tlsPair(t)
			old := updatedFrom105(t, cert, key, host)
			if tc.prepare != nil {
				tc.prepare(t, cert, key, old)
			}
			var between []byte
			tlsPublishFault = func(step string) error {
				if step != tc.step || between != nil {
					return nil
				}
				between = []byte{} // the other server passes this step too
				if err := start(cert, key); err != nil {
					return err
				}
				between = readTLSFixture(t, cert+".ca")
				return nil
			}
			t.Cleanup(func() { tlsPublishFault = nil })
			if err := start(cert, key); err != nil {
				t.Fatalf("the start: %v", err)
			}
			if len(between) == 0 {
				t.Fatalf("no start reached %s", tc.step)
			}
			if !bytes.Equal(between, readTLSFixture(t, cert+".ca")) {
				t.Error("the two servers wrote two certificates of the authority")
			}
			assertUpdatedFrom105(t, cert, key, host, old)
		})
	}
}

// A file that is gone each time is an error after a limited number of tries: a start never tries forever.
func TestAStartGivesUpOnAFileThatStaysMissing(t *testing.T) {
	cert, key := tlsPair(t)
	updatedFrom105(t, cert, key, "ai.example.test")
	tries := 0
	tlsPublishFault = func(step string) error {
		if step != "rewrite-ca" {
			return nil
		}
		if tries++; tries > 1000 {
			return errInjected
		}
		return fs.ErrNotExist
	}
	t.Cleanup(func() { tlsPublishFault = nil })
	if _, _, err := ensureTLSCert(cert, key, []string{"localhost"}, nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the start: %v, want fs.ErrNotExist", err)
	}
	if tries < 2 {
		t.Fatalf("the start tried %d times, want more than one", tries)
	}
}

// Of servers that start together one shows a setup token, and that one is valid.
func TestServersThatStartTogetherShowOneSetupToken(t *testing.T) {
	const servers = 6
	for range 25 {
		path := filepath.Join(t.TempDir(), "setup.token")
		var shown [servers]string
		var errs [servers]error
		startTogether(servers, func(i int) { shown[i], _, errs[i] = NewSetupToken(path).Ensure() })
		tokens := 0
		for i := range servers {
			if errs[i] != nil {
				t.Fatalf("server %d: %v", i, errs[i])
			}
			if shown[i] == "" {
				continue
			}
			if tokens++; !NewSetupToken(path).Verify(shown[i]) {
				t.Fatalf("the token that server %d shows is not valid", i)
			}
		}
		if tokens != 1 {
			t.Fatalf("%d servers show a token, want 1", tokens)
		}
	}
}

// A name that leads nowhere is replaced, as before: a link to a pair that is gone never kept a server from starting.
func TestALinkToAFileThatIsGoneIsReplaced(t *testing.T) {
	cert, key := tlsPair(t)
	for _, path := range []string{cert, key} {
		if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), path); err != nil {
			t.Skip(err)
		}
	}
	if created, _, err := ensureTLSCert(cert, key, []string{"localhost"}, nil); err != nil || !created {
		t.Fatalf("created %v, %v", created, err)
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{cert: 0o644, key: 0o600} {
		if info, err := os.Lstat(path); err != nil || info.Mode() != mode {
			t.Fatalf("%s: %v, %v; want a file of mode %v", filepath.Base(path), info, err, mode)
		}
	}
}
