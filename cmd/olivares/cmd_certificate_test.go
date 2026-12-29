// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// `olivares certificate` is the same three calls as Settings › Server address › Certificate: it
// sends the two PEM files the operator names, prints what the server serves, and never the key.
func TestCertificateCLIUploadsShowsAndReverts(t *testing.T) {
	const keyPEM = "-----BEGIN PRIVATE KEY-----\nc2VjcmV0LWtleS1tYXRlcmlhbA==\n-----END PRIVATE KEY-----\n"
	const chainPEM = "-----BEGIN CERTIFICATE-----\nY2hhaW4=\n-----END CERTIFICATE-----\n"
	state := map[string]any{"source": "uploaded", "subject": "CN=ai.corp.example", "issuer": "CN=Corp Issuing CA",
		"dns_names": []string{"ai.corp.example"}, "ip_addresses": []string{}, "not_after": "2027-02-10T00:00:00Z",
		"fingerprint_sha256": "AA:BB", "expires_soon": true, "address": "ai.corp.example", "covers_address": true,
		"uploadable": true, "admin_step_up": "totp"}
	var got map[string]string
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/server/certificate" {
			http.NotFound(w, r)
			return
		}
		methods = append(methods, r.Method)
		if r.Method == http.MethodPut {
			_ = json.NewDecoder(r.Body).Decode(&got)
		}
		_ = json.NewEncoder(w).Encode(state)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "chain.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, []byte(chainPEM), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte(keyPEM), 0o600); err != nil {
		t.Fatal(err)
	}

	out, stderr, err := execRoot(t, "certificate", "upload", "--cert", certFile, "--key", keyFile, "--server", srv.URL, "--token", "session-secret")
	if err != nil {
		t.Fatalf("certificate upload: %v\n%s", err, stderr)
	}
	if got["certificate_pem"] != chainPEM || got["private_key_pem"] != keyPEM {
		t.Errorf("the upload sent %v, want the two files as they are", got)
	}
	for _, want := range []string{"uploaded company certificate", "CN=Corp Issuing CA", "AA:BB", "expires within 30 days"} {
		if !strings.Contains(out, want) {
			t.Errorf("upload output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out+stderr, "c2VjcmV0") {
		t.Error("the CLI printed the private key")
	}

	if out, _, err = execRoot(t, "certificate", "show", "-o", "json", "--server", srv.URL, "--token", "session-secret"); err != nil || !strings.Contains(out, `"fingerprint_sha256"`) {
		t.Errorf("certificate show -o json = %v\n%s", err, out)
	}

	_, _, err = execRoot(t, "certificate", "revert", "--server", srv.URL, "--token", "session-secret")
	if err == nil || exitcode.From(err) != exitcode.Usage {
		t.Errorf("revert without --yes = %v, want a usage refusal", err)
	}
	if _, stderr, err = execRoot(t, "certificate", "revert", "--yes", "--server", srv.URL, "--token", "session-secret"); err != nil {
		t.Fatalf("certificate revert --yes: %v\n%s", err, stderr)
	}
	if strings.Join(methods, ",") != "PUT,GET,DELETE" {
		t.Errorf("calls = %v, want PUT, GET, DELETE (no call without --yes)", methods)
	}
}

// A new authority costs a visit to every device: nothing is sent before the reason and --yes are given.
func TestCertificateCLIReplacesTheAuthorityOnlyWhenConfirmed(t *testing.T) {
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.Path != "/v1/server/ca/replace" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
		}
		sent = append(sent, body)
		_ = json.NewEncoder(w).Encode(map[string]bool{"restarting": true})
	}))
	t.Cleanup(srv.Close)
	run := func(args ...string) (string, error) {
		out, _, err := execRoot(t, append([]string{"certificate", "replace-authority", "--server", srv.URL, "--token", "session-secret"}, args...)...)
		return out, err
	}
	_, err := run("--reason", "the key may have been read")
	if exitcode.From(err) != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "every device must trust the server again") {
		t.Errorf("without --yes = %v, want a usage refusal that says what it costs", err)
	}
	if _, err := run("--yes"); exitcode.From(err) != exitcode.Usage {
		t.Errorf("without --reason = %v, want a usage refusal", err)
	}
	if len(sent) != 0 {
		t.Fatalf("a refused command called the server: %v", sent)
	}
	out, err := run("--reason", "the key may have been read", "--yes")
	if err != nil || !strings.Contains(out, "Every device must trust the server again") {
		t.Fatalf("replace-authority = %v\n%s", err, out)
	}
	if want := []map[string]any{{"new_authority": true, "reason": "the key may have been read"}}; len(sent) != 1 || !maps.Equal(sent[0], want[0]) {
		t.Errorf("the command sent %v, want %v", sent, want)
	}
}

func TestCertificateCLIValidatesAndSendsProviderFields(t *testing.T) {
	calls := 0
	const canary = "dns-secret-canary"
	want := map[string]string{"GODADDY_API_KEY": "example-key", "GODADDY_API_SECRET": canary}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			Provider string
			Fields   map[string]string
		}
		if r.Method != http.MethodPut || r.URL.Path != "/v1/server/acme" || json.NewDecoder(r.Body).Decode(&body) != nil ||
			body.Provider != "godaddy" || !maps.Equal(body.Fields, want) {
			t.Error("unexpected provider settings request")
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "provider": "godaddy", "token_stored": true})
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "fields.json")
	run := func(provider string, fields map[string]string) (string, error) {
		t.Helper()
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		out, stderr, err := execRoot(t, "certificate", "acme", "set", "--email", "dns@example.test", "--provider", provider, "--fields-file", file, "--server", server.URL, "--token", "session-secret")
		if strings.Contains(out+stderr, canary) || (err != nil && strings.Contains(err.Error(), canary)) {
			t.Fatal("the CLI printed a DNS provider credential")
		}
		return out, err
	}
	if _, err := run("unknown-dns", want); exitcode.From(err) != exitcode.Usage {
		t.Fatal("unknown provider was accepted")
	}
	// A provider of the pinned ACME client the server does not offer says why, with its source line.
	if _, err := run("googledomains", want); exitcode.From(err) != exitcode.Usage || err == nil ||
		!strings.Contains(err.Error(), "shut down") || !strings.Contains(err.Error(), "providers/dns/googledomains/googledomains.go:47") {
		t.Fatalf("an unavailable provider was refused with %v", err)
	}
	if _, err := run("godaddy", map[string]string{"GODADDY_API_KEY": canary}); err == nil || exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "GODADDY_API_SECRET") {
		t.Fatal("incomplete provider credentials did not name the missing field")
	}
	if out, err := run("godaddy", want); err != nil || !strings.Contains(out, "godaddy") || calls != 1 {
		t.Fatal("complete provider fields did not produce one successful request")
	}
}

// The removal's answer and acme show name a remaining deployment-wide DNS token and the command
// that retires it; that command lists the nodes known to read it, refuses without --yes and
// erases it with one DELETE.
func TestCertificateCLINamesAndRetiresTheDeploymentWideDNSToken(t *testing.T) {
	legacy := map[string]any{"name": "server/acme-dns-token", "stored_at": "2026-11-01T00:00:00Z",
		"retire_command": "olivares certificate acme retire-legacy-token",
		"nodes":          []map[string]any{{"directory": "node-b-directory", "address": "b.corp.example", "since": "2026-11-02T00:00:00Z"}}}
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/v1/server/acme/legacy-token" && r.Method == http.MethodDelete:
			_ = json.NewEncoder(w).Encode(legacy)
		case r.URL.Path == "/v1/server/acme":
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false, "providers": []string{"cloudflare"}, "legacy_token": legacy})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	run := func(args ...string) (string, error) {
		t.Helper()
		out, _, err := execRoot(t, append(append([]string{"certificate", "acme"}, args...), "--server", server.URL, "--token", "session-secret")...)
		return out, err
	}
	for _, args := range [][]string{{"show"}, {"remove", "--yes"}} {
		out, err := run(args...)
		if err != nil || !strings.Contains(out, "server/acme-dns-token") || !strings.Contains(out, "2026-11-01") ||
			!strings.Contains(out, "retire-legacy-token") || !strings.Contains(out, "b.corp.example") {
			t.Fatalf("acme %v does not name the remaining token: %v\n%s", args, err, out)
		}
	}
	methods = nil
	out, err := run("retire-legacy-token")
	if exitcode.From(err) != exitcode.Usage || !strings.Contains(out, "b.corp.example") || slices.Contains(methods, "DELETE /v1/server/acme/legacy-token") {
		t.Fatalf("without --yes = %v %v\n%s; want the nodes listed and nothing retired", err, methods, out)
	}
	methods = nil
	out, err = run("retire-legacy-token", "--yes")
	if err != nil || !strings.Contains(out, "b.corp.example") || !strings.Contains(out, "Retired server/acme-dns-token") ||
		!slices.Equal(methods, []string{"GET /v1/server/acme", "DELETE /v1/server/acme/legacy-token"}) {
		t.Fatalf("with --yes = %v %v\n%s", err, methods, out)
	}
}
