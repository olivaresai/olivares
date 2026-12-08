// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// declaredName is the server's address after journey 1 step 4: the company's
// certificate names it, and only it (no IP address), as on a server set up as the
// docs say.
const declaredName = "olivares.brezo.internal"

// namedEngine serves handler under a certificate that names only declaredName, and
// records it in a private data directory as `serve` leaves it once the server was given
// that address: the listener on 127.0.0.1, the declared address, the certificate it
// serves (tls.crt holds the served chain, as an uploaded company chain is kept). It
// returns the data directory and the listener's port.
func namedEngine(t *testing.T, handler http.Handler) (dir, port string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7186), Subject: pkix.Name{CommonName: declaredName},
		DNSNames: []string{declaredName}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	listen := strings.TrimPrefix(srv.URL, "https://")
	port = listen[strings.LastIndex(listen, ":")+1:]

	dir = t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(filepath.Join(dir, tlsCertFile), crt, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeConsoleState(dir, consoleState{
		Version: consoleStateVersion, Listen: listen,
		Browse: "https://" + declaredName + ":" + port, Declared: true,
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_DATA_DIR", dir)
	for _, name := range []string{"OLIVARES_SERVER_URL", "OLIVARES_TOKEN", "OLIVARES_TENANT"} {
		t.Setenv(name, "")
	}
	return dir, port
}

// Step 1: after the server was named and its company certificate (which
// names only the server's address) was uploaded, the data directory's owner reached
// its engine at 127.0.0.1 and the CLI refused the certificate ("covers
// olivares.brezo.internal, not 127.0.0.1"). The owner reaches it, still on its own
// listener, and the certificate is checked as the address the server declared.
func TestLocalOperatorReachesItsEngineUnderTheDeclaredAddressCertificate(t *testing.T) {
	h := newHarness(t)
	dir, _ := namedEngine(t, h.h)
	if err := ensureLocalOperatorToken(context.Background(), h.authr, h.st, dir); err != nil {
		t.Fatal(err)
	}
	if out, errOut, err := execRoot(t, "auth", "totp-policy", "get"); err != nil {
		t.Fatalf("the data directory's owner did not reach its engine: %v\n%s%s", err, out, errOut)
	}
	// The certificate is still checked: a name it does not carry is refused.
	if err := writeConsoleState(dir, consoleState{
		Version: consoleStateVersion, Listen: "127.0.0.1:" + mustPort(t, dir),
		Browse: "https://elsewhere.test:" + mustPort(t, dir), Declared: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := execRoot(t, "auth", "totp-policy", "get"); err == nil || exitcode.From(err) != exitcode.Server {
		t.Fatalf("a certificate that does not name the declared address was trusted: %v", err)
	}
}

func mustPort(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, consoleStateFile))
	if err != nil {
		t.Fatal(err)
	}
	var state consoleState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	return state.Listen[strings.LastIndex(state.Listen, ":")+1:]
}

// Step 2: with --server naming the server's own address the CLI sent no
// credential ("Not signed in"). Naming this engine, by its declared address or by its
// listener, keeps the local operator; naming any other server sends it nothing.
func TestLocalOperatorKeepsItsEngineWhenServerNamesIt(t *testing.T) {
	h := newHarness(t)
	dir, port := namedEngine(t, h.h)
	if err := ensureLocalOperatorToken(context.Background(), h.authr, h.st, dir); err != nil {
		t.Fatal(err)
	}
	for _, server := range []string{"https://" + declaredName + ":" + port, "https://127.0.0.1:" + port, "https://localhost:" + port} {
		if out, errOut, err := execRoot(t, "auth", "totp-policy", "get", "--server", server); err != nil {
			t.Fatalf("--server %s as the data directory's owner: %v\n%s%s", server, err, out, errOut)
		}
	}
	var leaked bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = leaked || r.Header.Get("Authorization") != ""
		http.Error(w, `{"error":{"code":"unauthenticated","message":"no"}}`, http.StatusUnauthorized)
	}))
	defer other.Close()
	if _, _, err := execRoot(t, "auth", "totp-policy", "get", "--server", other.URL, "--insecure"); err == nil {
		t.Fatal("another server answered as if signed in")
	}
	if leaked {
		t.Fatal("the local operator's credential was sent to a server that is not this engine")
	}
	resolved, err := resolveCLIConfig(cliResolutionOptions{Server: "https://" + declaredName + ":" + port, ServerExplicit: true, SkipLocalOperator: true})
	if err != nil || resolved.Token != "" {
		t.Fatalf("a sign-in (SkipLocalOperator) took the local operator's credential: %+v %v", resolved, err)
	}
}

// totpChallengeEngine is an engine whose account signs in with a second factor: the
// password answers the pending challenge, and only the challenge with code (as a
// 6-digit code) or recovery (as a recovery code) answers a session. It records what
// each challenge carried.
func totpChallengeEngine(t *testing.T, code, recovery string) (srv *httptest.Server, challenges *[]map[string]any) {
	t.Helper()
	var seen []map[string]any
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case authLoginPath:
			_, _ = io.WriteString(w, `{"mfa_required":true,"mfa_token":"pending-7186","enrolment_required":false,"pending_expires_in_s":300}`)
		case authTOTPChallengePath:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen = append(seen, body)
			if body["mfa_token"] != "pending-7186" || (body["code"] != code && body["recovery_code"] != recovery) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"code":"unauthenticated","message":"The code is not valid."}}`)
				return
			}
			_, _ = io.WriteString(w, `{"token":"session-7186","session_id":"s1","expires_at":"2026-11-20T10:00:00Z"}`)
		case "/v1/auth/whoami":
			if r.Header.Get("Authorization") != "Bearer session-7186" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"kind":"user","actor":"marta@brezo.test","grants":[{"tenant":"t1","role":"owner"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// Step 3: `olivares login` for an account with a second factor said "the
// engine accepted the password but returned no session". It completes the sign-in:
// with --totp-code-file in a script (a recovery code works there too), with the
// code asked for at a terminal, and without either it says what to pass.
func TestLoginCompletesTheAccountsSecondFactor(t *testing.T) {
	for _, name := range []string{"OLIVARES_DATA_DIR", "OLIVARES_SERVER_URL", "OLIVARES_TOKEN", "OLIVARES_TENANT"} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", t.TempDir())
	srv, challenges := totpChallengeEngine(t, "123456", "ABCDEF-GHIJKL-MNOPQR-STUVWX")
	crt := filepath.Join(t.TempDir(), "engine.crt")
	if err := os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("marta-password-2026\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	login := func(extra ...string) (string, string, error) {
		return execRoot(t, append([]string{"login", "--server", srv.URL, "--ca-cert", crt,
			"--email", "marta@brezo.test", "--password-file", pw}, extra...)...)
	}

	// A script with neither a terminal nor a code is told what to pass.
	prevTTY, prevHidden := interactiveStdin, readHiddenInput
	t.Cleanup(func() { interactiveStdin, readHiddenInput = prevTTY, prevHidden })
	interactiveStdin = func(io.Reader) bool { return false }
	if _, _, err := login(); exitcode.From(err) != exitcode.Auth || !strings.Contains(err.Error(), "--totp-code-file") {
		t.Fatalf("a second factor with no code = %v, want exit 3 naming --totp-code-file", err)
	}

	// A script passes the code in a file; a recovery code works the same way.
	code := filepath.Join(t.TempDir(), "code")
	for _, value := range []string{"123 456", "ABCDEF-GHIJKL-MNOPQR-STUVWX"} {
		if err := os.WriteFile(code, []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, errOut, err := login("--totp-code-file", code); err != nil {
			t.Fatalf("--totp-code-file %q: %v\n%s%s", value, err, out, errOut)
		}
	}
	got := *challenges
	if len(got) != 2 || got[0]["code"] != "123456" || got[0]["recovery_code"] != nil || got[1]["recovery_code"] != "ABCDEF-GHIJKL-MNOPQR-STUVWX" || got[1]["code"] != nil {
		t.Fatalf("challenges sent = %v, want the 6-digit code as code and the recovery code as recovery_code", got)
	}
	if out, errOut, err := login("--totp-code", "123456"); err != nil {
		t.Fatalf("--totp-code: %v\n%s%s", err, out, errOut)
	}
	if _, _, err := login("--totp-code", "654321"); exitcode.From(err) != exitcode.Auth || !strings.Contains(err.Error(), "The code is not valid.") {
		t.Fatalf("a wrong code = %v, want the engine's refusal", err)
	}

	// At a terminal the code is asked for, without echo.
	interactiveStdin = func(io.Reader) bool { return true }
	asked := 0
	readHiddenInput = func(_ io.Reader, r *bufio.Reader) (string, error) {
		asked++
		line, err := r.ReadString('\n')
		return strings.TrimSuffix(line, "\n"), err
	}
	root := newRootCmd()
	var prompt strings.Builder
	root.SetOut(io.Discard)
	root.SetErr(&prompt)
	root.SetIn(strings.NewReader("123456\n"))
	root.SetArgs([]string{"login", "--server", srv.URL, "--ca-cert", crt, "--email", "marta@brezo.test", "--password-file", pw})
	if err := root.Execute(); err != nil {
		t.Fatalf("the code at a terminal: %v\n%s", err, prompt.String())
	}
	if asked != 1 || !strings.Contains(prompt.String(), "Authenticator code") {
		t.Fatalf("the terminal was not asked for the code: asked %d, %q", asked, prompt.String())
	}
	if strings.Contains(prompt.String(), "123456") || strings.Contains(prompt.String(), "pending-7186") {
		t.Fatal("the code or the pending challenge was written out")
	}
}

// `olivares login` on the server with no flags, as root, found no engine: the packaged
// service keeps its data in /var/lib/olivares, not in root's home. It finds the
// engine there, dials its listener and saves the declared address as the name the
// certificate is checked against, so the next commands use the saved sign-in.
func TestLoginOnTheServerFindsThePackagedEngineAndItsDeclaredAddress(t *testing.T) {
	h := newHarness(t)
	dir, port := namedEngine(t, h.h)
	t.Setenv("OLIVARES_DATA_DIR", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	prev := packagedDataDir
	packagedDataDir = dir
	t.Cleanup(func() { packagedDataDir = prev })
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(cliConfigOverrideEnv, cfg)

	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("supersecret-e2e\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, err := execRoot(t, "login", "--email", "admin@e2e.test", "--password-file", pw)
	if err != nil {
		t.Fatalf("login on the server with no --server: %v\n%s", err, errOut)
	}
	if !strings.Contains(errOut, fmt.Sprintf("127.0.0.1:%s (%s)", port, declaredName)) {
		t.Fatalf("login did not say which engine it used: %q", errOut)
	}
	saved, _, err := loadCLIConfig()
	if err != nil {
		t.Fatal(err)
	}
	active, ok := saved.context(saved.CurrentContext)
	if !ok || active.Name != declaredName || active.TLSServerName != declaredName || active.Server != "https://127.0.0.1:"+port {
		t.Fatalf("saved context = %+v, want it named %s, on the listener, checked as %s", active, declaredName, declaredName)
	}
	if out, errOut, err := execRoot(t, "auth", "totp-policy", "get"); err != nil {
		t.Fatalf("the saved sign-in did not reach the engine: %v\n%s%s", err, out, errOut)
	}
}

// When OLIVARES_PUBLIC_URL is declared after first boot on a host still using its
// name-constrained local CA, the served certificate covers the loopback listener
// (127.0.0.1) and host names, not the newly declared public hostname. Local operator
// CLI commands (including dr backup) dial 127.0.0.1 pinned to the data directory's
// certificate and must verify against the covered listener instead of failing TLS.
func TestLocalOperatorReachesItsEngineWhenLocalCADoesNotCoverDeclaredAddress(t *testing.T) {
	h := newHarness(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: "olivares"},
		DNSNames:              []string{"localhost", "host.local"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h.h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	listen := strings.TrimPrefix(srv.URL, "https://")
	port := listen[strings.LastIndex(listen, ":")+1:]

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(filepath.Join(dir, tlsCertFile), crt, 0o600); err != nil {
		t.Fatal(err)
	}
	const publicHost = "ai.larkspur.example"
	if err := writeConsoleState(dir, consoleState{
		Version:  consoleStateVersion,
		Listen:   listen,
		Browse:   "https://" + publicHost + ":" + port,
		Declared: true,
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_DATA_DIR", dir)
	for _, name := range []string{"OLIVARES_SERVER_URL", "OLIVARES_TOKEN", "OLIVARES_TENANT"} {
		t.Setenv(name, "")
	}
	if err := ensureLocalOperatorToken(context.Background(), h.authr, h.st, dir); err != nil {
		t.Fatal(err)
	}

	eng := servedEngineAt(dir, nil)
	if eng.declared != publicHost {
		t.Fatalf("engine.declared = %q, want %q", eng.declared, publicHost)
	}
	if eng.serverName != "" {
		t.Fatalf("engine.serverName = %q, want empty so loopback listener verifies against covered 127.0.0.1 SAN", eng.serverName)
	}
	if out, errOut, err := execRoot(t, "auth", "totp-policy", "get"); err != nil {
		t.Fatalf("local operator failed when declared public URL is not in local-CA leaf SANs: %v\n%s%s", err, out, errOut)
	}
	if out, errOut, err := execRoot(t, "auth", "totp-policy", "get", "--server", "https://"+publicHost+":"+port); err != nil {
		t.Fatalf("--server naming declared public URL failed on local engine: %v\n%s%s", err, out, errOut)
	}
}
