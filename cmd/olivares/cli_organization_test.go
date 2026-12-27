// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// noConfiguredOrganization leaves the CLI no organization from the environment or a saved sign-in.
func noConfiguredOrganization(t *testing.T) {
	t.Helper()
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "missing-config.yaml"))
	t.Setenv("OLIVARES_TENANT", "")
}

// organizationCommands are one read of each way the CLI reaches the engine: the clients that
// checked for an organization before they asked, and the ones that let the engine refuse.
var organizationCommands = [][]string{
	{"governance", "killswitch", "ls"},
	{"mcp", "pins", "ls"},
	{"models", "keys", "ls"},
	{"session", "ls"},
}

// With the server and a token and nothing else, a command works in the sign-in's only
// organization. Before, half of them stopped with «no tenant» and the others with the
// engine's «tenant required», on an installation that has one organization.
func TestCommandsWorkInTheOnlyOrganizationOfTheSignIn(t *testing.T) {
	eng, args := mcpSecretEngine(t)
	noConfiguredOrganization(t)
	server, tokenFile := args[1], args[3]
	raw, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	// The other shape: an API token of the whole installation, which belongs to no organization.
	code, issued, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/tokens", string(raw), "", map[string]any{"name": "ops", "superadmin": true})
	estate, _ := issued["token"].(string)
	if code != http.StatusCreated || estate == "" {
		t.Fatalf("superadmin API token = %d %v", code, issued)
	}
	estateFile := filepath.Join(t.TempDir(), "estate-token")
	if err := os.WriteFile(estateFile, []byte(estate), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range organizationCommands {
		if withheldInThisBuild(command) {
			continue
		}
		if command[0] == "mcp" {
			continue // tool pinning requires a Business license; mcpSecretEngine boots unlicensed
		}
		for what, file := range map[string]string{"a person's sign-in": tokenFile, "a superadmin API token": estateFile} {
			t.Run(strings.Join(command, " ")+"/"+what, func(t *testing.T) {
				_, stderr, err := execRoot(t, append(slices.Clone(command), "--server", server, "--token-file", file)...)
				if err != nil {
					t.Fatalf("with one organization the command needs no --tenant, got %v (exit %d)\n%s", err, exitcode.From(err), stderr)
				}
			})
		}
	}
}

// A sign-in of several organizations is asked for one by name, and nothing is read in any.
func TestCommandsNameTheOrganizationsToChooseFrom(t *testing.T) {
	noConfiguredOrganization(t)
	var reads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/auth/whoami" {
			fmt.Fprint(w, `{"kind":"user","user_id":"u","actor":"user:u","superadmin":false,"grants":[{"tenant":"t-north","tenant_name":"North","role":"owner"},{"tenant":"t-south","tenant_name":"South","role":"viewer"}]}`)
			return
		}
		if r.Header.Get("X-Olivares-Tenant") != "" {
			reads = append(reads, r.URL.Path)
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"code":"bad_request","message":"tenant required"}}`)
	}))
	defer srv.Close()
	for _, command := range organizationCommands {
		if withheldInThisBuild(command) {
			continue
		}
		_, _, err := execRoot(t, append(slices.Clone(command), "--server", srv.URL, "--token", "tok")...)
		if err == nil || exitcode.From(err) != exitcode.Usage {
			t.Fatalf("%v = %v (exit %d), want a refusal of the invocation", command, err, exitcode.From(err))
		}
		for _, want := range []string{"North (t-north)", "South (t-south)", "--tenant"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%v: the refusal must name %q: %v", command, want, err)
			}
		}
	}
	if len(reads) != 0 {
		t.Errorf("a command chose an organization by itself: %v", reads)
	}
}

// The engine's «tenant required» comes before it does anything, so the request goes again once,
// whole; any other 400 is the answer and is read as it came.
func TestARefusedRequestGoesAgainOnlyForItsOrganization(t *testing.T) {
	noConfiguredOrganization(t)
	refusal := `{"error":{"code":"bad_request","message":"tenant required"}}`
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/auth/whoami" {
			fmt.Fprint(w, `{"kind":"token","user_id":"","actor":"token:x","superadmin":true,"grants":[],"only_tenant":"t-1"}`)
			return
		}
		body := make([]byte, 64)
		n, _ := r.Body.Read(body)
		seen = append(seen, r.Header.Get("X-Olivares-Tenant")+" "+string(body[:n]))
		if r.Header.Get("X-Olivares-Tenant") == "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, refusal)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	send := func() *http.Response {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/m/x", strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := cliDo(srv.Client(), req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	if resp := send(); resp.StatusCode != http.StatusOK || !slices.Equal(seen, []string{" payload", "t-1 payload"}) {
		t.Fatalf("status %d, requests %q", resp.StatusCode, seen)
	}
	seen, refusal = nil, `{"error":{"code":"bad_request","message":"name is required"}}`
	resp := send()
	body := make([]byte, len(refusal)+1)
	n, _ := resp.Body.Read(body)
	if resp.StatusCode != http.StatusBadRequest || string(body[:n]) != refusal || len(seen) != 1 {
		t.Fatalf("status %d, body %q, requests %q", resp.StatusCode, body[:n], seen)
	}
}
