// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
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
