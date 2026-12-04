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
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// The company certificate a postgres-prod setup serves with --tls-cert/--tls-key: the
// server's name, its short name and its address on the LAN, and not 127.0.0.1.
var (
	operatorPairDNSNames = []string{"ai.larkspur.example", "ai"}
	operatorPairIP       = net.ParseIP("10.88.65.10")
)

const (
	operatorPairToken  = "olvs_local-operator-7186"
	operatorPairTenant = "t_larkspur"
	// operatorPairSession is the session a password sign-in (olivares login) gets.
	operatorPairSession = "session-larkspur-7186"
)

// operatorPairServer records the bearer of every request that reached the engine.
type operatorPairServer struct {
	mu      sync.Mutex
	bearers []string
}

func (s *operatorPairServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bearers...)
}

// operatorPairEngine is an engine set up as postgres-prod: it serves the operator's
// pair (a company leaf, issued by the company's root, that names operatorPairDNSNames
// and operatorPairIP), publishes the chain it serves at <data>/public/tls.crt as serve
// does, has no tls.crt of its own, declared no address (setup asks for none), and left
// the local operator's credential. It answers `agent workspace add` for that credential
// and for the session of a password sign-in, which it answers too.
// It returns the data directory, the listener's port and what reached the engine.
func operatorPairEngine(t *testing.T) (dir, port string, engine *operatorPairServer) {
	t.Helper()
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Larkspur Freight Root CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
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
	leafDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(7186), Subject: pkix.Name{CommonName: operatorPairDNSNames[0]},
		DNSNames: operatorPairDNSNames, IPAddresses: []net.IP{operatorPairIP},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, root, &leafKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}

	engine = &operatorPairServer{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		engine.mu.Lock()
		engine.bearers = append(engine.bearers, bearer)
		engine.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == authLoginPath:
			_, _ = w.Write([]byte(`{"token":"` + operatorPairSession + `","session_id":"s1","expires_at":"2026-12-01T10:00:00Z"}`))
			return
		case r.URL.Path == "/v1/auth/whoami" && bearer == operatorPairSession:
			_, _ = w.Write([]byte(`{"kind":"user","actor":"emma@larkspur.example","grants":[{"tenant":"` + operatorPairTenant + `","role":"owner"}]}`))
			return
		}
		if (bearer != operatorPairToken && bearer != operatorPairSession) || r.Header.Get("X-Olivares-Tenant") != operatorPairTenant {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"no"}}`))
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/m/sessions/workspaces" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"workspace_ref": "ws-7186", "root_path": body["root_path"], "mount_mode": body["mount_mode"], "dlp_mode": "label",
		})
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER, rootDER}, PrivateKey: leafKey}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	listen := strings.TrimPrefix(srv.URL, "https://")
	port = listen[strings.LastIndex(listen, ":")+1:]

	dir = t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	public := filepath.Join(dir, "public")
	if err := os.Mkdir(public, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(public, 0o755); err != nil {
		t.Fatal(err)
	}
	chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})...)
	if err := os.WriteFile(filepath.Join(public, tlsCertFile), chain, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, localOperatorTokenFile),
		[]byte(operatorPairToken+"\n"+operatorPairTenant+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeConsoleState(dir, consoleState{
		Version: consoleStateVersion, Listen: listen, Browse: "https://127.0.0.1:" + port,
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_DATA_DIR", dir)
	for _, name := range []string{"OLIVARES_SERVER_URL", "OLIVARES_TOKEN", "OLIVARES_TENANT"} {
		t.Setenv(name, "")
	}
	return dir, port, engine
}

// Form (a) of the reopened 7186: on a postgres-prod package install the service
// account's `olivares agent workspace add …` (the install-from-packages form, no
// sign-in) failed: «The engine's certificate covers ai.larkspur.example, ai,
// 10.88.65.10, not 127.0.0.1». The data directory's owner reaches its engine on the
// listener, trusting the chain the engine serves, and registers the folder.
func TestServiceAccountRegistersAFolderUnderTheOperatorsCertificate(t *testing.T) {
	_, _, engine := operatorPairEngine(t)
	out, errOut, err := execRoot(t, "agent", "workspace", "add", "/srv/larkspur/finance", "--name", "finance", "--mode", "rw")
	if err != nil {
		t.Fatalf("the service account's workspace add under the operator's certificate: %v\n%s%s", err, out, errOut)
	}
	if got := engine.seen(); len(got) != 1 || got[0] != operatorPairToken {
		t.Fatalf("requests that reached the engine carried %d bearers, want the local operator's one", len(got))
	}
}

// Form (b): `--server https://ai.larkspur.example:8443` answered «Not signed in» with no
// way forward. A name the served certificate lists is not, by itself, this engine: a
// certificate for several hosts (HA, a shared company certificate) lists the other
// servers too, and a command meant for one of them must not reach this listener with this
// engine's superadmin credential. With no address declared, every such name gets no local
// credential and no contact, and the sentence names the sign-in for that server and the
// form that works on this host (the declared address and the listener stay this engine:
// localengine_declared_test.go).
func TestServerNamedOnlyByTheOperatorsCertificateIsNotThisEngine(t *testing.T) {
	_, port, engine := operatorPairEngine(t)
	before := len(engine.seen())
	for _, server := range []string{
		"https://ai.larkspur.example:" + port, "https://ai:" + port, "https://10.88.65.10:" + port,
		"https://elsewhere.larkspur.example:" + port,
	} {
		_, _, err := execRoot(t, "agent", "workspace", "add", "/srv/larkspur/finance", "--name", "finance",
			"--server", server)
		if err == nil || exitcode.From(err) != exitcode.Usage ||
			!strings.Contains(err.Error(), "olivares login --server "+server) ||
			!strings.Contains(err.Error(), "needs neither --server nor a sign-in") {
			t.Fatalf("--server %s = %v, want exit 2 naming the sign-in for that server and the form on this host",
				server, err)
		}
	}
	if len(engine.seen()) != before {
		t.Fatal("a server the engine did not declare got the local listener and its credential")
	}
}

// Form (c): `--token-file /var/lib/olivares/operator.token` failed with «token must not
// contain newline characters»: that file holds the token and then the tenant. It is
// still refused, with a sentence that says what the file must hold and how to sign in;
// a token file that ends in a newline, as echo and editors write it, is read.
func TestTokenFileOfTwoLinesSaysWhatToDo(t *testing.T) {
	dir, _, engine := operatorPairEngine(t)
	_, _, err := execRoot(t, "agent", "workspace", "add", "/srv/larkspur/finance", "--name", "finance",
		"--token-file", filepath.Join(dir, localOperatorTokenFile))
	if err == nil || !strings.Contains(err.Error(), "more than one line") ||
		!strings.Contains(err.Error(), "without --token-file") || !strings.Contains(err.Error(), "olivares login") ||
		!strings.Contains(err.Error(), "sudo -u olivares olivares <command>") {
		t.Fatalf("--token-file of the engine's operator.token = %v, want a sentence naming what to do", err)
	}
	if strings.Contains(err.Error(), operatorPairToken) || strings.Contains(err.Error(), operatorPairTenant) {
		t.Fatal("the refusal printed the file's content")
	}
	if got := engine.seen(); len(got) != 0 {
		t.Fatal("the engine was contacted with a refused token file")
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+operatorPairToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"workspace_ref":"ws-7186","root_path":"/srv/larkspur/finance","mount_mode":"rw","dlp_mode":"label"}`))
	}))
	defer srv.Close()
	crt := filepath.Join(t.TempDir(), "engine.crt")
	if err := os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, eol := range []string{"\n", "\r\n"} {
		file := filepath.Join(t.TempDir(), "api.token")
		if err := os.WriteFile(file, []byte(operatorPairToken+eol), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, errOut, err := execRoot(t, "agent", "workspace", "add", "/srv/larkspur/finance", "--name", "finance",
			"--server", srv.URL, "--ca-cert", crt, "--tenant", operatorPairTenant, "--token-file", file); err != nil {
			t.Fatalf("a token file ending in %q: %v\n%s%s", eol, err, out, errOut)
		}
	}
}

// Root and the other administrators are told to sign in once with `olivares login`
// and no flags. On the postgres-prod install it finds the packaged engine, dials its
// listener, trusts the chain that engine serves and checks it as a name that chain
// lists; the saved sign-in then registers the folder.
func TestLoginOnTheServerTrustsTheOperatorsCertificate(t *testing.T) {
	dir, port, engine := operatorPairEngine(t)
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "config.yaml"))
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("larkspur-password-2026\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, err := execRoot(t, "login", "--email", "emma@larkspur.example", "--password-file", pw)
	if err != nil {
		t.Fatalf("olivares login on the server with no --server: %v\n%s", err, errOut)
	}
	if !strings.Contains(errOut, "127.0.0.1:"+port+" ("+operatorPairDNSNames[0]+")") {
		t.Fatalf("login did not say which engine it used: %q", errOut)
	}
	saved, _, err := loadCLIConfig()
	if err != nil {
		t.Fatal(err)
	}
	active, ok := saved.context(saved.CurrentContext)
	if !ok || active.Server != "https://127.0.0.1:"+port || active.TLSServerName != operatorPairDNSNames[0] ||
		active.CACert != filepath.Join(dir, "public", tlsCertFile) {
		t.Fatalf("saved context = server %q checked as %q through %q, want the listener checked as %s through the served chain",
			active.Server, active.TLSServerName, active.CACert, operatorPairDNSNames[0])
	}
	if out, errOut, err := execRoot(t, "agent", "workspace", "add", "/srv/larkspur/finance", "--name", "finance"); err != nil {
		t.Fatalf("the saved sign-in did not register the folder: %v\n%s%s", err, out, errOut)
	}
	if got := engine.seen(); len(got) == 0 || got[len(got)-1] != operatorPairSession {
		t.Fatal("the folder was not registered with the saved sign-in")
	}
}

// The served chain decides where the local operator's credential goes, so it is read
// only as the engine leaves it: a certificate, or a public directory, other accounts
// can change, a public directory that is a link, and a certificate the engine does not
// serve, never get the credential sent.
func TestServedCertificateOtherAccountsCanChangeIsNotTrusted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, public string)
	}{
		{"certificate writable by others", func(t *testing.T, public string) {
			if err := os.Chmod(filepath.Join(public, tlsCertFile), 0o666); err != nil {
				t.Fatal(err)
			}
		}},
		{"public directory writable by others", func(t *testing.T, public string) {
			if err := os.Chmod(public, 0o777); err != nil {
				t.Fatal(err)
			}
		}},
		{"public directory is a link", func(t *testing.T, public string) {
			elsewhere := filepath.Join(t.TempDir(), "public")
			if err := os.Rename(public, elsewhere); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, public); err != nil {
				t.Fatal(err)
			}
		}},
		{"a certificate the engine does not serve", func(t *testing.T, public string) {
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			tmpl := &x509.Certificate{
				SerialNumber: big.NewInt(9), Subject: pkix.Name{CommonName: operatorPairDNSNames[0]},
				DNSNames: operatorPairDNSNames, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
				ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			}
			der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(public, tlsCertFile),
				pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, _, engine := operatorPairEngine(t)
			tc.spoil(t, filepath.Join(dir, "public"))
			if _, _, err := execRoot(t, "agent", "workspace", "add", "/srv/larkspur/finance", "--name", "finance"); err == nil {
				t.Fatal("the folder was registered through a certificate the account cannot vouch for")
			}
			for _, bearer := range engine.seen() {
				if bearer != "" {
					t.Fatal("the local operator's credential reached the engine")
				}
			}
		})
	}
}
