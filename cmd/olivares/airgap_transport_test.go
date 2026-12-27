// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The clients that dial by a rule of their own stay behind the air-gap fence. 192.0.2.10 is an
// address of the documentation range: no test here waits for it when the fence holds.

// keepDefaultTransport puts back the process's default transport and leaves air-gap mode.
func keepDefaultTransport(t *testing.T) {
	t.Helper()
	before := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = before
		airgap.SetActive(false)
	})
}

// A provider record's calls (the connection test here) in air-gap mode: an outside address is
// refused with a sentence that says why, directly and with a proxy set, a model server on this
// server answers, and an address the operator listed is left to the record's own rule. It holds in
// a server, which guards its default transport, and with the setting alone.
func TestAirgapHoldsForAProvidersAddress(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"house-model"}]}`))
	}))
	t.Cleanup(local.Close)
	var proxied atomic.Int32 // the fence allows this proxy's address, on this server
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { proxied.Add(1) }))
	t.Cleanup(proxy.Close)
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	probe := func(baseURL string, reach sessions.ProviderReach) (res sessions.ProviderProbeResult, err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("the connection test panicked: %v", p)
			}
		}()
		return newProviderProbe().Probe(t.Context(), sessions.ProviderProbeRequest{Kind: sessions.ProviderKindOpenAICompatible, BaseURL: baseURL + "/v1", Reach: reach})
	}
	for _, tc := range []struct {
		name  string
		guard func()
	}{
		{"in a server", func() {
			airgap.GuardDefaultTransport(airgap.DialGuardConfig{AllowCIDRs: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")}})
		}},
		{"with the setting alone", func() {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keepDefaultTransport(t)
			t.Setenv(airgap.EnvAirgap, "1")
			t.Setenv(airgap.EnvAirgapAllowCIDRs, "10.1.0.0/16")
			open := http.DefaultTransport.(*http.Transport).Clone()
			open.Proxy = http.ProxyURL(proxyURL)
			http.DefaultTransport = open
			tc.guard()

			var refused *providerDialRefusal
			if _, err := probe("http://192.0.2.10", sessions.ProviderReach{Internal: true}); !errors.As(err, &refused) || !strings.Contains(refused.rule, "air-gap") {
				t.Errorf("an outside provider: %v, want the air-gap rule", err)
			}
			if res, err := probe(local.URL, sessions.ProviderReach{Internal: true}); err != nil || len(res.Models) != 1 {
				t.Errorf("a model server on this server: %+v, %v", res, err)
			}
			if _, err := probe("http://10.1.2.3", sessions.ProviderReach{Owned: true}); !errors.As(err, &refused) || refused.rule != providerDialOwned {
				t.Errorf("a listed address in a person's own record: %v, want the owner rule", err)
			}
			if n := proxied.Load(); n != 0 {
				t.Errorf("%d requests left through the proxy", n)
			}
		})
	}
}

// A managed MCP server in air-gap mode: the networks its administrator admits do not open an
// outside address, and a server admitted by name on this server still answers.
func TestAirgapHoldsForAManagedMCPServer(t *testing.T) {
	keepDefaultTransport(t)
	t.Setenv(airgap.EnvAirgap, "1")
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(local.Close)
	at, err := url.Parse(local.URL)
	if err != nil {
		t.Fatal(err)
	}
	post := func(endpoint string, admitted ...string) error {
		client, err := newManagedMCPClient(auth.MCPGatewayServerInput{URL: endpoint, EgressCIDRs: admitted}, 2*time.Second)
		if err != nil {
			return err
		}
		resp, err := client.Post(endpoint, "application/json", strings.NewReader(`{}`))
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := post("https://192.0.2.10/mcp", "192.0.2.0/24"); !errors.Is(err, airgap.ErrAirgapEgressBlocked) {
		t.Errorf("an outside MCP server: %v, want ErrAirgapEgressBlocked", err)
	}
	if err := post("http://localhost:"+at.Port()+"/mcp", "127.0.0.0/8", "::1/128"); err != nil {
		t.Errorf("an MCP server on this server: %v", err)
	}
}

// A command in air-gap mode is behind the fence from its start, not only a server.
func TestAirgapHoldsForACommand(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// #nosec G204 -- exe is os.Executable() (this test binary); the arguments are fixed.
	upgrade := exec.CommandContext(t.Context(), exe, "upgrade", "--check", "--endpoint", "https://192.0.2.10", "--timeout", "2s",
		"--pubkey", base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize)), "--data-dir", t.TempDir())
	upgrade.Env = append(os.Environ(), "OLIVARES_CLI_TRAMPOLINE=1", "OLIVARES_TEST_EDITION=community", airgap.EnvAirgap+"=1")
	if out, err := upgrade.CombinedOutput(); err == nil || !strings.Contains(string(out), "air-gap mode refused this address") {
		t.Errorf("olivares upgrade: %v\n%s", err, out)
	}
}

// doctor asks the engine at the address it listens on. When that is a network address the fence
// refuses, doctor says to list it and does not say that the service is down.
func TestDoctorSaysTheFenceRefusedTheEnginesAddress(t *testing.T) {
	keepDefaultTransport(t)
	t.Setenv(airgap.EnvAirgap, "1")
	airgap.FenceDefaultTransport()
	deps := doctorDeps{httpGet: doctorHTTPGet}
	o := doctorOptions{server: "http://192.0.2.10:8443", timeout: 2 * time.Second}
	store, _ := doctorStoreCheck(t.Context(), deps, o, "", true)
	for _, c := range []doctorCheck{
		doctorProbe(t.Context(), deps, o, "", "/livez", true),
		store,
		doctorBackgroundJobsCheck(t.Context(), deps, o, ""),
	} {
		if c.Status != "unknown" || !strings.Contains(c.Remediation, airgap.EnvAirgapAllowCIDRs) {
			t.Errorf("%s: %s, %q", c.Name, c.Status, c.Remediation)
		}
	}
}
