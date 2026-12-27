// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"testing"
)

func TestEnabledFromAndParseAllowCIDRs(t *testing.T) {
	env := func(val string) func(string) string {
		return func(k string) string {
			if k == EnvAirgap {
				return val
			}
			return ""
		}
	}
	if !EnabledFrom(env("1")) || !EnabledFrom(env("true")) || !EnabledFrom(env("TRUE")) {
		t.Fatal("expected truthy values to enable air-gap mode")
	}
	if EnabledFrom(env("0")) || EnabledFrom(env("false")) || EnabledFrom(env("")) || EnabledFrom(env("invalid")) {
		t.Fatal("expected non-truthy values to keep air-gap mode disabled")
	}

	pfxs, err := ParseAllowCIDRs("10.99.0.0/24, 192.168.1.50")
	if err != nil {
		t.Fatalf("ParseAllowCIDRs: %v", err)
	}
	if len(pfxs) != 2 {
		t.Fatalf("len(pfxs) = %d, want 2", len(pfxs))
	}
	if _, err := ParseAllowCIDRs("not-a-cidr"); err == nil {
		t.Fatal("expected error for invalid CIDR")
	}
}

func TestDialGuardBlocksPublicAndAllowsLoopbackAndAllowlist(t *testing.T) {
	allow, err := ParseAllowCIDRs("10.99.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	var dialed []string
	var blockedEvents []BlockedEvent

	guard := NewDialGuard(DialGuardConfig{
		Subsystem:  "test",
		AllowCIDRs: allow,
		BaseDialer: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
		LookupIP: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			switch host {
			case "ollama.local":
				return []netip.Addr{netip.MustParseAddr("10.99.0.10")}, nil
			case "api.example.com":
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			default:
				return nil, errors.New("dns disabled")
			}
		},
		OnBlocked: func(ev BlockedEvent) {
			blockedEvents = append(blockedEvents, ev)
		},
	})

	// 1. Loopback IPv4 allowed
	c, err := guard.DialContext(context.Background(), "tcp", "127.0.0.1:8443")
	if err != nil {
		t.Fatalf("loopback dial failed: %v", err)
	}
	_ = c.Close()

	// 2. Loopback IPv6 allowed
	c, err = guard.DialContext(context.Background(), "tcp", "[::1]:8443")
	if err != nil {
		t.Fatalf("ipv6 loopback dial failed: %v", err)
	}
	_ = c.Close()

	// 3. Allowed LAN hostname pinned to verified IP
	c, err = guard.DialContext(context.Background(), "tcp", "ollama.local:11434")
	if err != nil {
		t.Fatalf("allowed LAN host dial failed: %v", err)
	}
	_ = c.Close()
	if got := dialed[len(dialed)-1]; got != "10.99.0.10:11434" {
		t.Fatalf("expected pinned IP 10.99.0.10:11434, got %s", got)
	}

	// 4. Public IP blocked
	if _, err := guard.DialContext(context.Background(), "tcp", "1.1.1.1:443"); !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("public IP dial err = %v, want ErrAirgapEgressBlocked", err)
	}

	// 5. Non-allowlisted RFC1918 IP blocked
	if _, err := guard.DialContext(context.Background(), "tcp", "10.100.0.1:443"); !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("unlisted private IP dial err = %v, want ErrAirgapEgressBlocked", err)
	}

	// 6. Public hostname blocked
	if _, err := guard.DialContext(context.Background(), "tcp", "api.example.com:443"); !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("public host dial err = %v, want ErrAirgapEgressBlocked", err)
	}

	if guard.BlockedCount() != 3 || len(blockedEvents) != 3 {
		t.Fatalf("blocked count = %d, events = %d, want 3", guard.BlockedCount(), len(blockedEvents))
	}
}

func TestWrapTransportBlocksOutboundHTTP(t *testing.T) {
	tr, guard := WrapTransport(&http.Transport{}, DialGuardConfig{
		Subsystem: "http-test",
		LookupIP: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
	})
	client := &http.Client{Transport: tr}
	_, err := client.Get("https://example.com/")
	if !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("HTTP GET err = %v, want ErrAirgapEgressBlocked", err)
	}
	if guard.BlockedCount() != 1 {
		t.Fatalf("guard.BlockedCount() = %d, want 1", guard.BlockedCount())
	}
}

func TestWrapTransportDisablesProxyEvenWhenEnvProxySet(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:8888")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:8888")

	base := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
	}
	tr, guard := WrapTransport(base, DialGuardConfig{
		Subsystem: "proxy-test",
		LookupIP: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
	})
	if tr.Proxy != nil {
		t.Fatal("WrapTransport must set tr.Proxy = nil so HTTPS_PROXY cannot tunnel past the dial guard")
	}
	client := &http.Client{Transport: tr}
	_, err := client.Get("https://example.com/")
	if !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("HTTP GET with HTTPS_PROXY set err = %v, want ErrAirgapEgressBlocked", err)
	}
	if guard.BlockedCount() != 1 {
		t.Fatalf("guard.BlockedCount() = %d, want 1", guard.BlockedCount())
	}
}

func TestGuardTransportBlocksCustomTransportWhenAirgapActive(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:8888")
	prevDefault := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = prevDefault
		SetActive(false)
	})

	// Construct custom transport BEFORE air-gap activates, with ProxyFromEnvironment set.
	custom := GuardTransport(&http.Transport{
		Proxy: http.ProxyFromEnvironment,
	})

	guard := GuardDefaultTransport(DialGuardConfig{
		Subsystem: "custom-transport-test",
		LookupIP: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
	})

	req, err := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if custom.Proxy != nil {
		proxyURL, proxyErr := custom.Proxy(req)
		if proxyErr != nil || proxyURL != nil {
			t.Fatalf("custom.Proxy under air-gap = (%v, %v), want (nil, nil)", proxyURL, proxyErr)
		}
	}
	client := &http.Client{Transport: custom}
	if _, err := client.Do(req); !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("custom transport GET err = %v, want ErrAirgapEgressBlocked", err)
	}
	if guard.BlockedCount() != 1 {
		t.Fatalf("guard.BlockedCount() = %d, want 1", guard.BlockedCount())
	}
}

// A client made before the server installs its guard is behind the fence too: the fence at the
// start of the process holds by itself, and the server's guard decides and reports the dials of
// that client once it is there.
func TestFenceDefaultTransportHoldsBeforeTheServersGuard(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = before
		SetActive(false)
	})
	FenceDefaultTransport()
	if http.DefaultTransport != before {
		t.Fatal("without air-gap mode the default transport stays as it is")
	}

	t.Setenv(EnvAirgap, "1")
	FenceDefaultTransport()
	early := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	if _, err := early.Get("https://192.0.2.10/"); !errors.Is(err, ErrAirgapEgressBlocked) {
		t.Fatalf("a client made before the server's guard: %v, want ErrAirgapEgressBlocked", err)
	}
	var reported []string
	GuardDefaultTransport(DialGuardConfig{OnBlocked: func(ev BlockedEvent) { reported = append(reported, ev.Address) }})
	if _, err := early.Get("https://192.0.2.10/"); !errors.Is(err, ErrAirgapEgressBlocked) || !slices.Equal(reported, []string{"192.0.2.10:443"}) {
		t.Fatalf("the same client once the guard is there: %v, reported %v", err, reported)
	}
}

// A plugin is another process: it gets the two settings, with the list in force here in the one
// form sdk/netbind reads, and nothing outside air-gap mode.
func TestPluginEnvHandsOverTheFenceInForce(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = before
		SetActive(false)
	})
	SetActive(false)
	check := func(when string, want ...string) {
		t.Helper()
		if got := PluginEnv(); !slices.Equal(got, want) {
			t.Errorf("%s: PluginEnv() = %q, want %q", when, got, want)
		}
	}
	t.Setenv(EnvAirgap, "")
	t.Setenv(EnvAirgapAllowCIDRs, "10.99.0.7/24; 192.168.1.50 fd00::1")
	check("outside air-gap mode")
	t.Setenv(EnvAirgap, "true")
	check("before the server's guard", "OLIVARES_AIRGAP=1", "OLIVARES_AIRGAP_ALLOW_CIDRS=10.99.0.0/24,192.168.1.50/32,fd00::1/128")
	t.Setenv(EnvAirgapAllowCIDRs, "10.99.0.0/24,nonsense")
	check("with a list that is not valid", "OLIVARES_AIRGAP=1", "OLIVARES_AIRGAP_ALLOW_CIDRS=")
	GuardDefaultTransport(DialGuardConfig{AllowCIDRs: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}})
	check("once the server's guard is there", "OLIVARES_AIRGAP=1", "OLIVARES_AIRGAP_ALLOW_CIDRS=10.20.0.0/16")
}
