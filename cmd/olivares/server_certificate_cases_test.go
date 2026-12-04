// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// certCasesDirEnv names the directory the parent test writes the test root into; the child
// runs only when it is set.
const certCasesDirEnv = "OLIVARES_TEST_CERT_CASES_DIR"

// Row 5: the company's certificate in each form an administrator brings, a single name, a
// wildcard and a chain issued like Let's Encrypt's (leaf, then the intermediate, no root), is
// served by the running engine at once, from the console's route and from `olivares certificate`,
// and going back serves the server's own authority again, all in one run of the engine.
//
// A Let's Encrypt chain verifies because its root is one of the system's. The test root plays
// that part: the child process starts with it as its only system root (SSL_CERT_FILE), which
// Go reads once per process, so the cases run in a process of their own.
func TestTheCompanyCertificateCasesAreServedWithoutARestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	rootKey := testCorpKey(t)
	root := testCorpIssue(t, &x509.Certificate{
		Subject:   pkix.Name{Organization: []string{"Lab Security Research Group"}, CommonName: "Lab Root X1"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(3 * 365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}, nil, rootKey.Public(), rootKey)
	writeCasesFile(t, filepath.Join(dir, "root.pem"), certPEM(root))
	writeCasesFile(t, filepath.Join(dir, "root.key"), keyPEM(t, rootKey))
	empty := filepath.Join(dir, "no-more-roots")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCompanyCertificateCasesChild$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), "OLIVARES_CLI_TRAMPOLINE=", certCasesDirEnv+"="+dir,
		"SSL_CERT_FILE="+filepath.Join(dir, "root.pem"), "SSL_CERT_DIR="+empty)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestCompanyCertificateCasesChild") {
		t.Fatalf("the certificate cases (their own process) = %v:\n%s", err, out)
	}
	t.Logf("%s", out)
}

func TestCompanyCertificateCasesChild(t *testing.T) {
	dir := os.Getenv(certCasesDirEnv)
	if dir == "" {
		t.Skip("runs in its own process from TestTheCompanyCertificateCasesAreServedWithoutARestart")
	}
	root, rootKey := readCasesRoot(t, dir)
	if _, err := root.Verify(x509.VerifyOptions{}); err != nil {
		t.Fatalf("the test root is not this process's system root: %v", err)
	}
	now := time.Now()
	interKey := testCorpKey(t)
	inter := testCorpIssue(t, &x509.Certificate{
		Subject:   pkix.Name{Organization: []string{"Lab Encrypt"}, CommonName: "R10"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage:    x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}, root, interKey.Public(), rootKey)
	const domain = "lab.example"
	host := "olivares." + domain
	issue := func(key crypto.Signer, names ...string) *x509.Certificate {
		return testCorpIssue(t, &x509.Certificate{Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour), // as long as Let's Encrypt issues
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment},
			inter, key.Public(), interKey)
	}
	rsaKey := func() crypto.Signer {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	type certCase struct {
		name  string
		leaf  *x509.Certificate
		chain string // what the administrator uploads
		key   string
	}
	var cases []certCase
	for _, c := range []struct {
		name   string
		key    crypto.Signer
		names  []string
		upload func(leaf *x509.Certificate) string
	}{
		// One name, and the company's whole chain with its root: the root is not served.
		{"single name", testCorpKey(t), []string{host}, func(l *x509.Certificate) string { return certPEM(l) + certPEM(inter) + certPEM(root) }},
		// *.lab.example covers olivares.lab.example, the server's address.
		{"wildcard", testCorpKey(t), []string{"*." + domain, domain}, func(l *x509.Certificate) string { return certPEM(l) + certPEM(inter) }},
		// certbot's fullchain.pem: an RSA leaf, then the intermediate, and no root.
		{"Let's Encrypt-style chain", rsaKey(), []string{host}, func(l *x509.Certificate) string { return certPEM(l) + certPEM(inter) }},
	} {
		leaf := issue(c.key, c.names...)
		cases = append(cases, certCase{name: c.name, leaf: leaf, chain: c.upload(leaf), key: keyPEM(t, c.key)})
	}

	prepareCompositionTestBoot(t)
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "config.yaml"))
	opts := serveOptions{dataDir: t.TempDir(), engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	_, port, _ := net.SplitHostPort(opts.listen)
	server := "https://" + host + ":" + port
	t.Setenv(publicURLEnv, server)
	// The CLI dials the server's address; nothing resolves it here, so its dial goes to the
	// engine's listener. The CLI's own transport (cloned from this one) verifies the name.
	orig := http.DefaultTransport
	routed := orig.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	routed.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == host+":"+port {
			addr = opts.listen
		}
		return dialer.DialContext(ctx, network, addr)
	}
	http.DefaultTransport = routed
	t.Cleanup(func() { http.DefaultTransport = orig })

	tokens := make(chan string, 1)
	announce := func(ctx context.Context, _ io.Writer, eng *engine, addr consoleAddress) error {
		var out bytes.Buffer
		err := announceSetup(ctx, &out, eng, addr, false)
		if token := bindAnnounceTokenRE.FindString(out.String()); token != "" {
			tokens <- token
		}
		return err
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // the test reads the API; trust is checked by handshake
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	base := "https://" + opts.listen
	call := func(method, path, bearer string, body any) (int, map[string]any, string) {
		t.Helper()
		var in io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			in = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, base+path, in)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out, string(raw)
	}
	// handshake is a new TLS connection from a machine that trusts only roots: the chain it gets.
	handshake := func(roots *x509.CertPool) ([]*x509.Certificate, error) {
		conn, err := tls.DialWithDialer(dialer, "tcp", opts.listen,
			&tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates, nil
	}
	testRoot := x509.NewCertPool()
	testRoot.AddCert(root)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runEngine(ctx, io.Discard, opts, announce) }()
	for ready := false; !ready; {
		select {
		case err := <-done:
			t.Fatalf("the engine did not start: %v", err)
		case <-time.After(50 * time.Millisecond):
			if resp, err := client.Get(base + "/healthz"); err == nil {
				resp.Body.Close()
				ready = true
			}
		}
	}
	// stillTheSameRun fails the test if the engine stopped (a restart ends this runEngine).
	stillTheSameRun := func(step string) {
		t.Helper()
		select {
		case err := <-done:
			t.Fatalf("%s: the engine stopped (%v); a certificate change asks for no restart", step, err)
		default:
		}
	}

	// The administrator, signed in with an authenticator code past the totp step-up.
	const email, password = "it@lab.example", "a-long-first-admin-passphrase"
	if code, body, _ := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
		t.Fatalf("setup = %d %v", code, body)
	}
	_, login, _ := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
	session, _ := login["token"].(string)
	_, enroll, _ := call("POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // API route, a user contract
	secret, _ := enroll["secret"].(string)
	if code, body, _ := call("POST", "/v1/auth/totp/activate", session, map[string]any{"code": totpNow(t, secret)}); code != http.StatusOK {
		t.Fatalf("activate TOTP = %d %v", code, body)
	}
	for period := time.Now().Unix() / 30; time.Now().Unix()/30 == period; {
		time.Sleep(500 * time.Millisecond)
	}
	_, login, _ = call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
	_, signedIn, _ := call("POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": totpNow(t, secret)})
	session, _ = signedIn["token"].(string)
	if code, body, _ := call("PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
		t.Fatalf("step-up policy = %d %v", code, body)
	}
	tokenFile := filepath.Join(t.TempDir(), "session")
	writeCasesFile(t, tokenFile, session)

	// The server's own authority, as /trust hands it out, and the certificate it serves first.
	resp, err := client.Get(base + "/v1/server/ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	ownPEM, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	ownCAFile := filepath.Join(t.TempDir(), "own-ca.pem")
	writeCasesFile(t, ownCAFile, string(ownPEM))
	own := x509.NewCertPool()
	if !own.AppendCertsFromPEM(ownPEM) {
		t.Fatalf("GET /v1/server/ca.crt is not a certificate: %q", ownPEM)
	}
	first, err := handshake(own)
	if err != nil {
		t.Fatalf("a device trusting the server's own authority does not reach it at first: %v", err)
	}
	ownLeaf := first[0]
	cli := func(args ...string) string {
		t.Helper()
		args = append(args, "--server", server, "--token-file", tokenFile, "--ca-cert", ownCAFile)
		out, stderr, err := execRoot(t, args...)
		if err != nil {
			t.Fatalf("olivares %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr)
		}
		return out
	}

	// served checks what a new connection gets now: leaf then intermediate for an uploaded case
	// (and only the test root trusted), or the server's own first leaf after a revert.
	served := func(step string, want *x509.Certificate) {
		t.Helper()
		stillTheSameRun(step)
		if want == nil {
			chain, err := handshake(own)
			if err != nil {
				t.Fatalf("%s: a device trusting the server's own authority does not reach it: %v", step, err)
			}
			if !bytes.Equal(chain[0].Raw, ownLeaf.Raw) {
				t.Fatalf("%s: the served certificate %q is not the server's own one", step, chain[0].Subject)
			}
			if _, err := handshake(testRoot); err == nil {
				t.Fatalf("%s: a machine trusting only the test root still reaches the server", step)
			}
			if code, state, raw := call("GET", "/v1/server/certificate", session, nil); code != http.StatusOK ||
				state["source"] != "own_authority" || state["fingerprint_sha256"] != fingerprintOf(ownLeaf) {
				t.Fatalf("%s: GET /v1/server/certificate = %d %s", step, code, raw)
			}
			return
		}
		chain, err := handshake(testRoot)
		if err != nil {
			t.Fatalf("%s: a machine trusting only the test root does not reach the server: %v", step, err)
		}
		if len(chain) != 2 || !bytes.Equal(chain[0].Raw, want.Raw) || !bytes.Equal(chain[1].Raw, inter.Raw) {
			names := []string{}
			for _, c := range chain {
				names = append(names, c.Subject.CommonName)
			}
			t.Fatalf("%s: the handshake carries %v, want the uploaded leaf then the intermediate R10", step, names)
		}
		if code, state, raw := call("GET", "/v1/server/certificate", session, nil); code != http.StatusOK ||
			state["source"] != "uploaded" || state["fingerprint_sha256"] != fingerprintOf(want) || state["covers_address"] != true {
			t.Fatalf("%s: GET /v1/server/certificate = %d %s", step, code, raw)
		}
	}

	for _, c := range cases {
		// The console's route: PUT and DELETE /v1/server/certificate with the session.
		code, state, raw := call("PUT", "/v1/server/certificate", session, map[string]any{"certificate_pem": c.chain, "private_key_pem": c.key})
		if code != http.StatusOK || state["source"] != "uploaded" || strings.Contains(raw, "PRIVATE KEY") {
			t.Fatalf("console upload, %s: PUT /v1/server/certificate = %d %s", c.name, code, raw)
		}
		served("console upload, "+c.name, c.leaf)
		if code, state, raw := call("DELETE", "/v1/server/certificate", session, nil); code != http.StatusOK || state["source"] != "own_authority" {
			t.Fatalf("console revert after %s: DELETE /v1/server/certificate = %d %s", c.name, code, raw)
		}
		served("console revert after "+c.name, nil)

		// The CLI: `olivares certificate upload`, `show` and `revert --yes` against the same engine.
		work := t.TempDir()
		chainFile, keyFile := filepath.Join(work, "chain.pem"), filepath.Join(work, "key.pem")
		writeCasesFile(t, chainFile, c.chain)
		writeCasesFile(t, keyFile, c.key)
		if out := cli("certificate", "upload", "--cert", chainFile, "--key", keyFile); !strings.Contains(out, "uploaded company certificate") ||
			!strings.Contains(out, fingerprintOf(c.leaf)) {
			t.Fatalf("CLI upload, %s: the command reports\n%s", c.name, out)
		}
		served("CLI upload, "+c.name, c.leaf)
		if out := cli("certificate", "show"); !strings.Contains(out, fingerprintOf(c.leaf)) || strings.Contains(out, "Warning") {
			t.Fatalf("CLI show after %s:\n%s", c.name, out)
		}
		if out := cli("certificate", "revert", "--yes"); !strings.Contains(out, "the server's own authority") ||
			!strings.Contains(out, fingerprintOf(ownLeaf)) {
			t.Fatalf("CLI revert after %s: the command reports\n%s", c.name, out)
		}
		served("CLI revert after "+c.name, nil)
	}

	// A Let's Encrypt cert.pem alone (no intermediate) is refused and changes nothing.
	leafOnly := cases[len(cases)-1]
	if code, state, raw := call("PUT", "/v1/server/certificate", session, map[string]any{"certificate_pem": certPEM(leafOnly.leaf), "private_key_pem": leafOnly.key}); code != http.StatusBadRequest ||
		state == nil || !strings.Contains(raw, "certificate_chain_incomplete") {
		t.Fatalf("an upload without the intermediate = %d %s, want 400 certificate_chain_incomplete", code, raw)
	}
	served("a refused upload", nil)

	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("the engine ended with %v", err)
	}
}

func certPEM(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}

func keyPEM(t *testing.T, k crypto.Signer) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// fingerprintOf is the SHA-256 fingerprint as the engine reports it (AB:CD:…).
func fingerprintOf(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func writeCasesFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readCasesRoot(t *testing.T, dir string) (*x509.Certificate, crypto.Signer) {
	t.Helper()
	certRaw, err := os.ReadFile(filepath.Join(dir, "root.pem"))
	if err != nil {
		t.Fatal(err)
	}
	keyRaw, err := os.ReadFile(filepath.Join(dir, "root.key"))
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := pem.Decode(certRaw)
	kb, _ := pem.Decode(keyRaw)
	if cb == nil || kb == nil {
		t.Fatal("the test root files are not PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key.(crypto.Signer)
}
