// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
)

// fakeKeystone is OpenStack's identity service: a token whose catalog names a DNS endpoint, or,
// with echo, a refusal that quotes the request, the password included, as an upstream may.
type fakeKeystone struct {
	srv       *httptest.Server
	mu        sync.Mutex
	requests  int
	passwords []string
}

func startFakeKeystone(t *testing.T, echo bool) *fakeKeystone {
	t.Helper()
	k := &fakeKeystone{}
	k.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		k.mu.Lock()
		k.requests++
		if bytes.Contains(body, []byte(`"password"`)) {
			k.passwords = append(k.passwords, string(body))
		}
		k.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/v3/auth/tokens" || echo {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write(body)
			return
		}
		w.Header().Set("X-Subject-Token", "fake-token")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": map[string]any{
			"expires_at": "2099-01-01T00:00:00.000000Z", "methods": []string{"password"},
			"catalog": []any{map[string]any{"type": "dns", "name": "designate", "id": "dns", "endpoints": []any{
				map[string]any{"id": "e1", "interface": "public", "region": "RegionOne", "region_id": "RegionOne", "url": k.srv.URL + "/dns/"},
			}}},
		}})
	}))
	t.Cleanup(k.srv.Close)
	// The DNS-01 helper trusts this server through SSL_CERT_FILE, the one CA variable it is given.
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", bundle)
	return k
}

func designateSettingsFields(k *fakeKeystone, password string) map[string]string {
	return map[string]string{
		"OS_AUTH_URL": k.srv.URL + "/v3", "OS_REGION_NAME": "RegionOne", "OS_PROJECT_ID": "a1b2c3",
		"OS_USERNAME": "acme", "OS_USER_DOMAIN_NAME": "Default", "OS_PASSWORD": password,
	}
}

// A provider built in the DNS-01 helper whose upstream refuses and quotes the credential is
// reported with the same fixed diagnostic as every provider: the secret-shaped canary is in
// neither the server's log nor the status the API answers and the console shows.
func TestServerACMEHelperRefusalLeavesNoCredentialInLogsOrStatus(t *testing.T) {
	const canary = "olvSECRETcanary-server-5018-a9e1"
	ctx := t.Context()
	keystone := startFakeKeystone(t, true)
	a, fake, _, _, _ := acmeEngine(t)
	var logs bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	principal := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	settings := secure.ACMESettings{Provider: "designate", Email: "dns@example.test"}
	if err := a.saveFields(ctx, principal, settings, designateSettingsFields(keystone, canary)); err != nil {
		t.Fatal(err)
	}
	a.attempt(ctx, true)
	if fake.provider != nil || fake.issued != 0 {
		t.Fatal("a provider the helper could not build reached the issuer")
	}
	status, err := a.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.LastError != string(acmeConfigureProvider) {
		t.Fatalf("last error %q, want the fixed %q", status.LastError, acmeConfigureProvider)
	}
	answer, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(answer), canary) {
		t.Fatal("the ACME status (API and console) carries the credential")
	}
	if strings.Contains(logs.String(), canary) || !strings.Contains(logs.String(), string(acmeConfigureProvider)) {
		t.Fatalf("server log: %q", logs.String())
	}
	keystone.mu.Lock()
	defer keystone.mu.Unlock()
	if len(keystone.passwords) == 0 || !strings.Contains(keystone.passwords[0], canary) {
		t.Fatal("the helper never sent the sealed password from its clouds file")
	}
}

// A helper provider reaches the issuer and its helper ends with the attempt: the next attempt
// starts a new one from the sealed record.
func TestServerACMEEndsTheDNS01HelperAfterEachAttempt(t *testing.T) {
	ctx := t.Context()
	keystone := startFakeKeystone(t, false)
	a, fake, _, _, _ := acmeEngine(t)
	principal := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	settings := secure.ACMESettings{Provider: "designate", Email: "dns@example.test"}
	if err := a.saveFields(ctx, principal, settings, designateSettingsFields(keystone, "pw-example-5018")); err != nil {
		t.Fatal(err)
	}
	a.attempt(ctx, true)
	if fake.provider == nil || fake.issued != 1 {
		t.Fatal("the helper provider did not reach the issuer")
	}
	if status, err := a.status(ctx); err != nil || status.LastError != "" {
		t.Fatalf("status %+v, %v", status, err)
	}
	if err := fake.provider.Present("ai.corp.example", "token", "key"); err == nil {
		t.Fatal("the DNS-01 helper outlived the attempt")
	}
	first := fake.provider
	a.attempt(ctx, true)
	if fake.provider == first || fake.issued != 2 {
		t.Fatal("the next attempt did not start its own helper")
	}
}
