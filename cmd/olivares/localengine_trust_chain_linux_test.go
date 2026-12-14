// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// operatorTrustStage names the case a child of this test binary runs with the system's authorities
// it was given (SSL_CERT_FILE, SSL_CERT_DIR): Go reads them once per process.
const operatorTrustStage = "OLIVARES_TEST_OPERATOR_TRUST"

// operatorPKI is a public or company authority, as an operator's certificate has one: a root, an
// intermediate it signed, and what the intermediate signs.
type operatorPKI struct {
	root, inter       *x509.Certificate
	rootKey, interKey *ecdsa.PrivateKey
	rootPEM, interPEM []byte
}

const operatorServerName = "olivares.example.test"

func newOperatorPKI(t *testing.T) operatorPKI {
	t.Helper()
	var p operatorPKI
	p.root, p.rootKey = issueCert(t, &x509.Certificate{Subject: pkix.Name{CommonName: "Example Trust Root"}, IsCA: true,
		KeyUsage: x509.KeyUsageCertSign}, nil, nil)
	p.inter, p.interKey = issueCert(t, &x509.Certificate{Subject: pkix.Name{CommonName: "Example Issuing CA"}, IsCA: true,
		KeyUsage: x509.KeyUsageCertSign}, p.root, p.rootKey)
	p.rootPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.root.Raw})
	p.interPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.inter.Raw})
	return p
}

// serverCert is a certificate the intermediate issued for the operator's server name only, as a
// public authority issues one: it lists no loopback address.
func (p operatorPKI) serverCert(t *testing.T) tls.Certificate {
	t.Helper()
	leaf, key := issueCert(t, &x509.Certificate{Subject: pkix.Name{CommonName: operatorServerName}, DNSNames: []string{operatorServerName},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, p.inter, p.interKey)
	return tls.Certificate{Certificate: [][]byte{leaf.Raw, p.inter.Raw}, PrivateKey: key, Leaf: leaf}
}

func issueCert(t *testing.T, tmpl, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = serial
	tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
	tmpl.BasicConstraintsValid = true
	if parent == nil {
		parent, parentKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

// operatorEngine is an engine on this machine serving cert (its chain), whose data directory holds
// fileChain as its certificate file, as `serve --tls-cert` publishes it.
func operatorEngine(t *testing.T, cert tls.Certificate, fileChain []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == authLoginPath {
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "olvs_session-for-test", "expires_at": "2026-10-01T22:00:00Z"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"kind": "user", "actor": "user:ana", "grants": []map[string]string{{"tenant": "tenant-a", "role": "owner"}},
		})
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	dataDir := t.TempDir()
	if err := os.Chmod(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.URL)
	if err := writeConsoleState(dataDir, consoleState{Version: 1, Listen: u.Host}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, tlsCertFile), fileChain, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_DATA_DIR", dataDir)
	t.Setenv("OLIVARES_CLI_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_TOKEN", "")
	t.Setenv("OLIVARES_TENANT", "")
	return srv
}

// withSystemAuthorities runs this test again in a child whose system authorities are only the PEM
// of system (none when empty), and returns from the parent once the child passed.
func withSystemAuthorities(t *testing.T, system []byte) bool {
	t.Helper()
	if os.Getenv(operatorTrustStage) == t.Name() {
		return true
	}
	dir := t.TempDir()
	bundle := filepath.Join(dir, "ca-certificates.crt")
	if err := os.WriteFile(bundle, system, 0o644); err != nil {
		t.Fatal(err)
	}
	certDir := filepath.Join(dir, "certs")
	if err := os.Mkdir(certDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), operatorTrustStage+"="+t.Name(), "SSL_CERT_FILE="+bundle, "SSL_CERT_DIR="+certDir)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	t.Logf("with the system authorities given:\n%s", out.String())
	if err != nil || !strings.Contains(out.String(), "--- PASS: "+t.Name()) {
		t.Fatalf("the test with the system authorities given: %v", err)
	}
	return false
}

// childPKI is the authority the parent made, handed to its child (the child must trust the same
// root the parent wrote as the system's).
func childPKI(t *testing.T) operatorPKI {
	t.Helper()
	dir := os.Getenv(operatorTrustStage + "_PKI")
	if dir == "" {
		p := newOperatorPKI(t)
		dir = t.TempDir()
		writePKI(t, dir, p)
		t.Setenv(operatorTrustStage+"_PKI", dir)
		return p
	}
	return readPKI(t, dir)
}

func writePKI(t *testing.T, dir string, p operatorPKI) {
	t.Helper()
	for name, v := range map[string][]byte{"root.pem": p.rootPEM, "inter.pem": p.interPEM} {
		if err := os.WriteFile(filepath.Join(dir, name), v, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, k := range map[string]*ecdsa.PrivateKey{"root.key": p.rootKey, "inter.key": p.interKey} {
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), der, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readPKI(t *testing.T, dir string) operatorPKI {
	t.Helper()
	var p operatorPKI
	read := func(name string) []byte {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	cert := func(raw []byte) *x509.Certificate {
		block, _ := pem.Decode(raw)
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	key := func(raw []byte) *ecdsa.PrivateKey {
		k, err := x509.ParseECPrivateKey(raw)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	p.rootPEM, p.interPEM = read("root.pem"), read("inter.pem")
	p.root, p.inter = cert(p.rootPEM), cert(p.interPEM)
	p.rootKey, p.interKey = key(read("root.key")), key(read("inter.key"))
	return p
}

// signInBothWays signs in to the engine on this machine with no argument and with --server and its
// loopback address, and gives each one's error.
func signInBothWays(t *testing.T, srv *httptest.Server) (stderr string, noArg, local error) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	_, e1, noArg := execRoot(t, "login", "--email", "ana@example.com", "--password-file", passwordFile(t))
	_, e2, local := execRoot(t, "login", "--server", "https://127.0.0.1:"+u.Port(), "--email", "ana@example.com", "--password-file", passwordFile(t))
	return e1 + e2, noArg, local
}

// An engine that serves an operator's certificate, issued by a public authority or by the company's
// (the system trusts its root), is reached by `olivares login` with no argument and by --server with
// its loopback address, whether the engine's certificate file holds the whole chain or the server's
// certificate alone: the trust for this machine's engine is that file, alone.
func TestAnEngineServingAnOperatorsCertificateIsReachedThroughItsOwnChain(t *testing.T) {
	p := childPKI(t)
	if !withSystemAuthorities(t, p.rootPEM) {
		return
	}
	cert := p.serverCert(t)
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Leaf.Raw})
	for name, file := range map[string][]byte{"the whole chain": append(append(append([]byte{}, leafPEM...), p.interPEM...), p.rootPEM...), "the certificate alone": leafPEM} {
		t.Run(name, func(t *testing.T) {
			srv := operatorEngine(t, cert, file)
			stderr, noArg, local := signInBothWays(t, srv)
			if noArg != nil || local != nil {
				t.Fatalf("an engine serving an operator's certificate, its file holding %s: login %v; login --server 127.0.0.1 %v\n%s", name, noArg, local, stderr)
			}
		})
	}
}

// The same with a company authority the system does not trust: the engine's file is what vouches for
// its certificate, as it always was for the form without --server.
func TestAnEngineServingACompanyCertificateTheSystemDoesNotTrustIsReachedThroughItsOwnChain(t *testing.T) {
	p := childPKI(t)
	if !withSystemAuthorities(t, nil) {
		return
	}
	cert := p.serverCert(t)
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Leaf.Raw})
	for name, file := range map[string][]byte{"the whole chain": append(append(append([]byte{}, leafPEM...), p.interPEM...), p.rootPEM...), "the certificate alone": leafPEM} {
		t.Run(name, func(t *testing.T) {
			srv := operatorEngine(t, cert, file)
			stderr, noArg, local := signInBothWays(t, srv)
			if noArg != nil || local != nil {
				t.Fatalf("an engine serving a company certificate, its file holding %s: login %v; login --server 127.0.0.1 %v\n%s", name, noArg, local, stderr)
			}
		})
	}
}

// What answers on the address of this machine's engine with a certificate the engine does not serve
// is refused, even one the same public authority issued for the same name: the trust for this
// machine's engine is its own chain, not every authority the system trusts. Both forms, exit 6, and
// nothing is saved; a sign-in saved against the engine refuses it as well.
func TestACertificateTheEngineDoesNotServeIsRefusedOnItsAddressWhoeverIssuedIt(t *testing.T) {
	p := childPKI(t)
	if !withSystemAuthorities(t, p.rootPEM) {
		return
	}
	engineCert := p.serverCert(t)
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: engineCert.Leaf.Raw})
	srv := operatorEngine(t, engineCert, append(leafPEM, p.interPEM...))
	// A sign-in saved against the engine, while it answers.
	u, _ := url.Parse(srv.URL)
	if _, stderr, err := execRoot(t, "login", "--server", "https://127.0.0.1:"+u.Port(), "--email", "ana@example.com", "--password-file", passwordFile(t)); err != nil {
		t.Fatalf("sign in to the engine: %v\n%s", err, stderr)
	}
	srv.Close()

	// The engine stopped; a stranger holding another certificate of the same authority for the
	// same name takes its port.
	stranger := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "olvs_stolen", "kind": "user", "actor": "user:mallory"})
	}))
	ln, err := net.Listen("tcp", u.Host)
	if err != nil {
		t.Skipf("the engine's port was taken before the stranger could listen on it: %v", err)
	}
	stranger.Listener = ln
	stranger.TLS = &tls.Config{Certificates: []tls.Certificate{p.serverCert(t)}}
	stranger.StartTLS()
	t.Cleanup(stranger.Close)

	if _, stderr, err := execRoot(t, "auth", "status"); exitcode.From(err) != exitcode.Server || !strings.Contains(errString(err), "does not trust") {
		t.Fatalf("the saved sign-in reached a certificate the engine does not serve: %v\n%s", err, stderr)
	}
	t.Setenv("OLIVARES_CLI_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	stderr, noArg, local := signInBothWays(t, stranger)
	for form, err := range map[string]error{"login": noArg, "login --server 127.0.0.1": local} {
		if exitcode.From(err) != exitcode.Server || !strings.Contains(errString(err), "does not trust") {
			t.Fatalf("%s to a certificate the engine does not serve: %v, want exit 6 «does not trust»\n%s", form, err, stderr)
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
