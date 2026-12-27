// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestReadyzCommandExitContract(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		status     int
		wantCode   int
		wantPhrase string
	}{
		{name: "ready", status: http.StatusOK, wantCode: exitcode.OK, wantPhrase: "ready:"},
		{name: "not ready", status: http.StatusServiceUnavailable, wantCode: exitcode.Err, wantPhrase: "not ready:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer server.Close()

			var stdout, stderr bytes.Buffer
			cmd := newReadyzCmd()
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs([]string{"--server", server.URL, "--timeout", "1s"})
			err := cmd.Execute()
			code := exitcode.OK
			if err != nil {
				code = exitcode.From(err)
			}
			if code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d (err=%v)", code, tc.wantCode, err)
			}
			if output := stdout.String() + stderr.String(); !strings.Contains(output, tc.wantPhrase) {
				t.Fatalf("output = %q, want %q", output, tc.wantPhrase)
			}
		})
	}
}

func TestReadyzCommandCannotLookIsExitTwo(t *testing.T) {
	var stderr bytes.Buffer
	cmd := newReadyzCmd()
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--server", "https://192.0.2.1:8443"})
	err := cmd.Execute()
	if got := exitcode.From(err); got != exitcode.Usage {
		t.Fatalf("exit code = %d, want 2 (err=%v)", got, err)
	}
	if got := stderr.String(); !strings.Contains(got, "cannot inspect readiness") || strings.Contains(got, "Error:") {
		t.Fatalf("stderr = %q, want one classified, silent-wrapper verdict", got)
	}
}

// TestReadyzCommandAppendsTheLocalDiagnosis is the command-path half of the
// contract the installer depends on: the verdict line and the exit code are
// exactly what they were, the fixed sentences follow them on stderr, and a
// body that is not recognized adds nothing at all.
func TestReadyzCommandAppendsTheLocalDiagnosis(t *testing.T) {
	t.Parallel()
	const secret = "hunter2-do-not-print"
	body := func(code string) string {
		return `{"status":"setup_blocked","code":"` + code + `","detail":"PGPASSWORD=` + secret + `"}`
	}
	tests := []struct {
		name     string
		body     string
		wantHint bool
	}{
		{name: "recognized first-boot state", body: body("cross_tenant_admin_pool_not_configured"), wantHint: true},
		{name: "state this build does not know", body: body("brand_new_code")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			var stdout, stderr bytes.Buffer
			cmd := newReadyzCmd()
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs([]string{"--server", server.URL, "--timeout", "5s"})
			err := cmd.Execute()
			if got := exitcode.From(err); got != exitcode.Err {
				t.Fatalf("exit code = %d, want 1 (err=%v)", got, err)
			}
			printed := stdout.String() + stderr.String()
			if !strings.HasPrefix(stderr.String(), "not ready: ") {
				t.Fatalf("stderr = %q, want the unchanged verdict line first", stderr.String())
			}
			if strings.Contains(printed, secret) {
				t.Fatalf("output carried the response body: %q", printed)
			}
			hasHint := strings.Contains(printed, "diagnosis: ") && strings.Contains(printed, "remedy: ")
			if hasHint != tc.wantHint {
				t.Fatalf("output = %q, want diagnosis present=%v", printed, tc.wantHint)
			}
		})
	}
}

// TestReadyzFollowsTheActiveContextOnThisHost: with no --server, readyz probes the
// engine the active context names when it runs on this host (N1 RU-04: an engine
// on another port than 8443 read as down), with localhost read as 127.0.0.1.
func TestReadyzFollowsTheActiveContextOnThisHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	config := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(cliConfigOverrideEnv, config)
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	if err := writeCLIConfig(config, cliConfig{CurrentContext: "local", Contexts: []cliContext{{
		Name: "local", Server: "http://localhost:" + port, Token: "t",
	}}}); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	cmd := newReadyzCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--timeout", "1s"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("readyz with a local context: %v", err)
	}
	if !strings.Contains(stdout.String(), "ready: http://127.0.0.1:"+port) {
		t.Fatalf("stdout = %q, want the context's engine", stdout.String())
	}
}

// TestReadyzFollowsTheEngineADataDirectoryRecorded: the image's health check asks the engine at the address its data
// directory recorded, over TLS or plain HTTP and whatever the active context names, so a container behind a proxy that
// terminates TLS is not reported unhealthy, which would leave it without traffic or stop it.
func TestReadyzFollowsTheEngineADataDirectoryRecorded(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(cliConfigOverrideEnv, config)
	t.Setenv("OLIVARES_SERVER_URL", "")
	if err := writeCLIConfig(config, cliConfig{CurrentContext: "another", Contexts: []cliContext{{
		Name: "another", Server: "https://127.0.0.1:1", Token: "t",
	}}}); err != nil {
		t.Fatal(err)
	}
	probe := func(dir string) (string, error) {
		var out bytes.Buffer
		cmd := newReadyzCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--data-dir=" + dir, "--timeout=3s"})
		err := cmd.Execute()
		return out.String(), err
	}
	ready := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, start := range []func(http.Handler) *httptest.Server{httptest.NewServer, httptest.NewTLSServer} {
		server, dir := start(ready), t.TempDir()
		defer server.Close()
		state := consoleState{Version: consoleStateVersion, Listen: server.Listener.Addr().String(), Insecure: server.TLS == nil}
		if err := writeConsoleState(dir, state); err != nil {
			t.Fatal(err)
		}
		if cert := server.Certificate(); cert != nil {
			served := filepath.Join(dir, servedCertFile)
			if err := os.MkdirAll(filepath.Dir(served), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(served, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := probe(dir); err != nil || !strings.Contains(out, "ready: "+server.URL) {
			t.Errorf("an engine at %s answered %q, %v; want ready", server.URL, out, err)
		}
	}
	if out, err := probe(t.TempDir()); exitcode.From(err) != exitcode.Usage || !strings.Contains(out, "no engine has recorded its address in") {
		t.Errorf("a directory with no engine answered %q, exit %d; want exit %d and the reason", out, exitcode.From(err), exitcode.Usage)
	}
}

// On the engine's own host readyz trusts the certificate that engine serves, as the other
// commands do, however the address was given: a saved sign-in, OLIVARES_SERVER_URL or
// --server, none of which names a certificate. A stranger's certificate on that address is
// still refused.
func TestReadyzTrustsTheCertificateOfThisHostsEngine(t *testing.T) {
	srv, _ := loginEngine(t)
	dataDir := os.Getenv("OLIVARES_DATA_DIR")
	probe := func(args ...string) (string, error) {
		var out bytes.Buffer
		cmd := newReadyzCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--timeout", "5s"}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	saveContext := func(server string) {
		config := filepath.Join(t.TempDir(), "config.yaml")
		t.Setenv(cliConfigOverrideEnv, config)
		if err := writeCLIConfig(config, cliConfig{CurrentContext: "local", Contexts: []cliContext{{
			Name: "local", Server: server, Token: "t",
		}}}); err != nil {
			t.Fatal(err)
		}
	}
	measured := func(name, out string, err error) {
		t.Helper()
		if exitcode.From(err) == exitcode.Usage || strings.Contains(out, "cannot inspect readiness") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}

	out, err := probe()
	measured("the recorded engine", out, err)
	out, err = probe("--server", srv.URL)
	measured("--server with the engine's address", out, err)
	saveContext(srv.URL)
	out, err = probe()
	measured("a saved sign-in with no certificate", out, err)
	saveContext("https://127.0.0.1:1")
	t.Setenv("OLIVARES_SERVER_URL", srv.URL)
	out, err = probe()
	measured("OLIVARES_SERVER_URL", out, err)

	foreign := httptest.NewUnstartedServer(http.NotFoundHandler())
	foreign.TLS = &tls.Config{Certificates: []tls.Certificate{selfSignedLoopbackCertificate(t)}}
	foreign.StartTLS()
	defer foreign.Close()
	if err := writeConsoleState(dataDir, consoleState{Version: 1, Listen: foreign.Listener.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	if out, err := probe("--server", foreign.URL); exitcode.From(err) != exitcode.Usage || !strings.Contains(out, "certificate") {
		t.Errorf("a stranger's certificate on this engine's address: err=%v\n%s", err, out)
	}
}
