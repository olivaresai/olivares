// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// passwordFile writes a password file for a login test.
func passwordFile(t *testing.T) string {
	t.Helper()
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("correct horse\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return pw
}

// On the server itself, `olivares login --server https://<one of its own addresses>:8443` refused the
// server's own certificate (exit 6), and «Back up and restore» gives exactly that command. Measured on
// Community 1.0.1 on Debian 13 and AlmaLinux 10 with 127.0.0.1, localhost and the host's name. It now
// trusts the certificate of the engine's data directory, as `olivares login` without --server does,
// says so in one line, and keeps that trust in the saved sign-in.
func TestLoginWithAnAddressOfThisMachinesEngineTrustsItsCertificate(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost"} {
		t.Run(host, func(t *testing.T) {
			srv, bodies := loginEngine(t)
			u, _ := url.Parse(srv.URL)
			server := "https://" + net.JoinHostPort(host, u.Port())
			_, stderr, err := execRoot(t, "login", "--server", server, "--email", "ana@example.com", "--password-file", passwordFile(t))
			if err != nil {
				t.Fatalf("login --server %s on the engine's host: exit %d: %v\n%s", server, exitcode.From(err), err, stderr)
			}
			if got := <-bodies; got["email"] != "ana@example.com" {
				t.Fatalf("login body = %v", got)
			}
			if want := server + " is the engine on this machine: trusting its certificate ("; strings.Count(stderr, want) != 1 {
				t.Fatalf("login must say once that it trusts the engine's certificate; stderr = %q", stderr)
			}
			cfg, _, err := loadCLIConfig()
			if err != nil {
				t.Fatal(err)
			}
			ctx, ok := cfg.context(cfg.CurrentContext)
			if !ok || ctx.Server != server || !strings.HasSuffix(ctx.CACert, "tls.crt") {
				t.Fatalf("saved context = %+v, want %s trusted through the engine's tls.crt", ctx, server)
			}
			// The next command uses the saved sign-in and its trust.
			if _, stderr, err = execRoot(t, "auth", "status"); err != nil {
				t.Fatalf("auth status after the sign-in: %v\n%s", err, stderr)
			}
		})
	}
}

// Every command that takes --server shares the rule: it lives in the transport they all use.
func TestEveryCommandWithTheServerOfThisMachinesEngineTrustsItsCertificate(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("olvs_token-for-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{{"auth", "status"}, {"tokens", "ls", "--tenant", "tenant-a"}, {"status"}} {
		srv, _ := loginEngine(t)
		u, _ := url.Parse(srv.URL)
		server := "https://127.0.0.1:" + u.Port()
		args := append(append([]string{}, command...), "--server", server, "--token-file", token)
		if command[0] == "status" {
			args = append(append([]string{}, command...), "--server", server)
		}
		_, stderr, err := execRoot(t, args...)
		if exitcode.From(err) == exitcode.Server || strings.Contains(stderr+errString(err), "does not trust") {
			t.Fatalf("%v: the engine's own certificate was refused: %v\n%s", args, err, stderr)
		}
		if !strings.Contains(stderr, server+" is the engine on this machine: trusting its certificate") {
			t.Fatalf("%v must say which certificate it trusts; stderr = %q (err %v)", args, stderr, err)
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// No trust is widened: whatever else answers on an address of this machine's engine with another
// certificate is still refused, and nothing is saved.
func TestAForeignCertificateOnTheAddressOfThisMachinesEngineIsStillRefused(t *testing.T) {
	_, _ = loginEngine(t)
	foreign := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "olvs_stolen", "kind": "user", "actor": "user:mallory"})
	}))
	foreign.TLS = &tls.Config{Certificates: []tls.Certificate{selfSignedLoopbackCertificate(t)}}
	foreign.StartTLS()
	t.Cleanup(foreign.Close)
	fu, _ := url.Parse(foreign.URL)
	// The data directory records the engine at the address the stranger now answers on.
	dataDir := os.Getenv("OLIVARES_DATA_DIR")
	if err := writeConsoleState(dataDir, consoleState{Version: 1, Listen: fu.Host}); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"127.0.0.1", "localhost"} {
		server := "https://" + net.JoinHostPort(host, fu.Port())
		_, stderr, err := execRoot(t, "login", "--server", server, "--email", "ana@example.com", "--password-file", passwordFile(t))
		if err == nil || exitcode.From(err) != exitcode.Server || !strings.Contains(err.Error(), "does not trust the certificate of "+server) {
			t.Fatalf("login --server %s to a stranger's certificate: err = %v, want exit 6 «does not trust»\n%s", server, err, stderr)
		}
	}
	cfg, _, err := loadCLIConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Contexts) != 0 {
		t.Fatalf("a refused sign-in saved %+v", cfg.Contexts)
	}
}

// selfSignedLoopbackCertificate is a certificate of another authority for 127.0.0.1 and localhost.
func selfSignedLoopbackCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "stranger"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
