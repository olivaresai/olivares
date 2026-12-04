// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `olivares port set` from a CLI signed in to the server moves that saved sign-in to the new
// port, so the CLI's own default target follows (the Community source row 3). A saved
// sign-in to another server is left as it is.
func TestPortSetMovesTheSavedSignIn(t *testing.T) {
	const newPort = 9443
	var got map[string]int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/v1/server/port" || r.Header.Get("Authorization") != "Bearer saved-token" {
			http.Error(w, "unexpected", http.StatusTeapot)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, port, _ := net.SplitHostPort(r.Host)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"public_url":"","saved_public_url":"","set_by_deployment":false,"admin_step_up":"none","restarting":true,"ca_replaceable":false,"port":%s,"saved_port":%d,"default_port":8443,"port_set_by_deployment":false}`, port, newPort)
	}))
	defer srv.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	t.Setenv("OLIVARES_CLI_CONFIG", path)
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_TOKEN", "")
	_, oldPort, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	other := "https://other.example.test:" + oldPort
	if err := writeCLIConfig(path, cliConfig{CurrentContext: "lab", Contexts: []cliContext{
		{Name: "lab", Server: srv.URL, Token: "saved-token", CACert: ca},
		{Name: "other", Server: other, Token: "other-token"},
	}}); err != nil {
		t.Fatal(err)
	}

	cmd := newPortCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetContext(context.Background())
	cmd.SetArgs([]string{"set", fmt.Sprint(newPort)})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("port set = %v\n%s%s", err, out.String(), errOut.String())
	}
	if got["port"] != newPort {
		t.Fatalf("PUT body = %v, want port %d", got, newPort)
	}
	cfg, err := readCLIConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("https://127.0.0.1:%d", newPort)
	lab, _ := cfg.context("lab")
	if lab.Server != want {
		t.Errorf("the saved sign-in names %q after the change, want %q", lab.Server, want)
	}
	if o, _ := cfg.context("other"); o.Server != other {
		t.Errorf("another server's sign-in moved to %q", o.Server)
	}
	if !strings.Contains(errOut.String(), "The saved sign-in now names "+want) {
		t.Errorf("stderr = %q, want it to say where the saved sign-in points now", errOut.String())
	}
}
